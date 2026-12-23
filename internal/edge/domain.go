package edge

import (
	"crypto/hmac"
	"crypto/md5"
	"encoding/hex"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// URLAuth is the URL signing configuration of a domain.
type URLAuth struct {
	Enabled bool   `json:"Enabled"`
	Type    string `json:"Type"` // a | b | c
	Key     string `json:"Key"`
	Timeout int64  `json:"Timeout"` // seconds, 0 = never expires
}

// RefererRule is the Referer white/black list of a domain. Patterns use
// "*" as a wildcard for any characters.
type RefererRule struct {
	WhiteList  []string `json:"WhiteList"`
	BlackList  []string `json:"BlackList"`
	AllowEmpty bool     `json:"AllowEmpty"`
}

// CacheRule is one TTL rule. Type is "suffix", "path" or "all".
type CacheRule struct {
	Type    string `json:"Type"`
	Content string `json:"Content"`
	TTL     int64  `json:"TTL"`
}

// Domain is one accelerated domain as delivered by the control plane.
type Domain struct {
	DomainName        string            `json:"DomainName"`
	TenantId          int64             `json:"TenantId"`
	Status            string            `json:"Status"`
	Bucket            string            `json:"Bucket"`
	Store             string            `json:"Store"`
	OriginType        string            `json:"OriginType"`
	OriginAddress     string            `json:"OriginAddress"`
	UrlAuth           URLAuth           `json:"UrlAuth"`
	Referer           RefererRule       `json:"Referer"`
	CacheExpired      []CacheRule       `json:"CacheExpired"`
	IgnoreQueryString bool              `json:"IgnoreQueryString"`
	Cors              bool              `json:"Cors"`
	ResponseHeaders   map[string]string `json:"ResponseHeaders"`
}

// domainsResponse is the reply of GET /internal/edge/domains. The same
// shape is persisted locally as the last known good configuration.
type domainsResponse struct {
	Version int64    `json:"Version"`
	Domains []Domain `json:"Domains"`
}

// domain is a compiled Domain.
type domain struct {
	Domain
	name      string // lower-cased domain name
	white     []*regexp.Regexp
	black     []*regexp.Regexp
	originURL *url.URL // self origins
	originBad bool
}

type domainTable struct {
	version int64
	byName  map[string]*domain
	list    []*domain
}

func compileTable(resp domainsResponse) *domainTable {
	t := &domainTable{version: resp.Version, byName: map[string]*domain{}}
	for _, d := range resp.Domains {
		name := strings.ToLower(strings.TrimSpace(d.DomainName))
		if name == "" {
			continue
		}
		cd := &domain{Domain: d, name: name}
		cd.white = compilePatterns(d.Referer.WhiteList)
		cd.black = compilePatterns(d.Referer.BlackList)
		if strings.EqualFold(d.OriginType, "self") {
			cd.originURL, cd.originBad = parseOriginAddress(d.OriginAddress)
		}
		if _, dup := t.byName[name]; dup {
			continue
		}
		t.byName[name] = cd
		t.list = append(t.list, cd)
	}
	return t
}

func parseOriginAddress(addr string) (*url.URL, bool) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil, true
	}
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, true
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return u, false
}

func compilePatterns(list []string) []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, p := range list {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		parts := strings.Split(strings.ToLower(p), "*")
		for i, s := range parts {
			parts[i] = regexp.QuoteMeta(s)
		}
		re, err := regexp.Compile("(?i)^" + strings.Join(parts, ".*") + "$")
		if err != nil {
			continue
		}
		out = append(out, re)
	}
	return out
}

func matchAny(list []*regexp.Regexp, s string) bool {
	for _, re := range list {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func (d *domain) enabled() bool { return strings.EqualFold(d.Status, "Enabled") }

// refererHost extracts the lower-cased host (no port) of a Referer header.
func refererHost(header string) string {
	header = strings.TrimSpace(header)
	if header == "" {
		return ""
	}
	u, err := url.Parse(header)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// refererAllowed applies the white/black list.
func (d *domain) refererAllowed(header string) bool {
	if len(d.white) == 0 && len(d.black) == 0 {
		return true
	}
	host := refererHost(header)
	if host == "" {
		return len(d.white) == 0 || d.Referer.AllowEmpty
	}
	if matchAny(d.black, host) {
		return false
	}
	if len(d.white) > 0 && !matchAny(d.white, host) {
		return false
	}
	return true
}

// ttl returns the cache TTL in seconds for a URL path: the first matching
// rule wins, otherwise the configured default.
func (d *domain) ttl(urlPath string, def int64) int64 {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(urlPath)), ".")
	for _, rule := range d.CacheExpired {
		switch strings.ToLower(strings.TrimSpace(rule.Type)) {
		case "suffix":
			want := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(rule.Content)), ".")
			if want != "" && want == ext {
				return rule.TTL
			}
		case "path":
			if rule.Content != "" && strings.HasPrefix(urlPath, rule.Content) {
				return rule.TTL
			}
		case "all":
			return rule.TTL
		}
	}
	return def
}

func md5hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// withinScope reports whether reqPath is authPath itself or lives under
// the directory of authPath.
func withinScope(reqPath, authPath string) bool {
	if !strings.EqualFold(path.Ext(authPath), ".m3u8") || !strings.HasPrefix(authPath, "/") || authPath != path.Clean(authPath) {
		return false
	}
	clean := path.Clean(reqPath)
	if clean == authPath {
		return true
	}
	// Playlist delegation applies to HLS resources only. In particular,
	// never let it turn a playlist URL into access to an original upload.
	if strings.HasPrefix(strings.ToLower(path.Base(clean)), "source.") {
		return false
	}
	dir := path.Dir(authPath)
	if dir == "/" {
		return strings.HasPrefix(clean, "/")
	}
	return strings.HasPrefix(clean, dir+"/")
}

// verify checks an auth_key for a request path. authPath is the optional
// HLS scope: when set, the request must be inside it and the signature
// is verified over authPath instead of the request path.
func (a URLAuth) verify(reqPath, authKey, authPath string, now time.Time) bool {
	if a.Key == "" || authKey == "" {
		return false
	}
	parts := strings.Split(authKey, "-")
	if len(parts) != 4 {
		return false
	}
	tsRaw, rand, uid, sig := parts[0], parts[1], parts[2], parts[3]
	if tsRaw == "" || sig == "" {
		return false
	}
	typ := strings.ToLower(strings.TrimSpace(a.Type))
	var (
		ts  int64
		err error
	)
	switch typ {
	case "a", "b":
		ts, err = strconv.ParseInt(tsRaw, 10, 64)
	case "c":
		ts, err = strconv.ParseInt(tsRaw, 16, 64)
	default:
		return false
	}
	if err != nil {
		return false
	}
	signed := reqPath
	if authPath != "" {
		if !withinScope(reqPath, authPath) {
			return false
		}
		signed = authPath
	}
	var want string
	switch typ {
	case "a", "c":
		want = md5hex(signed + "-" + tsRaw + "-" + rand + "-" + uid + "-" + a.Key)
	case "b":
		want = md5hex(signed + tsRaw + rand + uid + a.Key)
	}
	if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(want)) {
		return false
	}
	if a.Timeout > 0 && now.Unix() > ts+a.Timeout {
		return false
	}
	return true
}
