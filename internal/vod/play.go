package vod

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// URL auth types (Alibaba Cloud CDN A / B / C schemes).
const (
	AuthTypeA = "a"
	AuthTypeB = "b"
	AuthTypeC = "c"
)

// AuthKey computes an auth_key value: <ts>-<rand>-<uid>-<md5>.
//
//	type a: md5(path + "-" + ts + "-" + rand + "-" + uid + "-" + key)
//	type b: md5(path + ts + rand + uid + key)
//	type c: like a, with ts in hexadecimal
//
// The edge node recomputes the same value from the request path.
func AuthKey(scheme, path, key string, ts int64, rand, uid string) string {
	tsStr := strconv.FormatInt(ts, 10)
	if scheme == AuthTypeC {
		tsStr = strconv.FormatInt(ts, 16)
	}
	var payload string
	if scheme == AuthTypeB {
		payload = path + tsStr + rand + uid + key
	} else {
		payload = path + "-" + tsStr + "-" + rand + "-" + uid + "-" + key
	}
	sum := md5.Sum([]byte(payload))
	return tsStr + "-" + rand + "-" + uid + "-" + hex.EncodeToString(sum[:])
}

type playbackDomain struct {
	*Domain
	scheme string
	auth   edgeURLAuth
}

// Both the URL issuer and edge must use the same nonzero expiration window.
func decodeURLAuth(value, playKey string) (edgeURLAuth, error) {
	var v struct {
		Type string `json:"type"`
		Key  string `json:"key"`
		TTL  int64  `json:"ttl"`
	}
	if err := json.Unmarshal([]byte(value), &v); err != nil || validateFunction(FnURLAuth, value) != nil {
		return edgeURLAuth{}, openapi.InternalError("invalid stored domain authentication configuration")
	}
	if v.TTL == 0 {
		v.TTL = 3600
	}
	if v.Key == "" {
		v.Key = playKey
	}
	if v.Key == "" {
		return edgeURLAuth{}, openapi.InternalError("missing domain signing key")
	}
	return edgeURLAuth{Enabled: true, Type: strings.ToLower(v.Type), Key: v.Key, Timeout: v.TTL}, nil
}

func (s *Service) playDomain(ctx context.Context, tenantID int64, name string) (*playbackDomain, error) {
	d, err := s.resolveDomain(ctx, tenantID, name)
	if err != nil {
		return nil, err
	}
	p := &playbackDomain{Domain: d, scheme: "http"}
	configs, err := s.store.ListDomainConfigs(ctx, tenantID, d.DomainName)
	if err != nil {
		return nil, err
	}
	for _, c := range configs {
		switch c.FunctionName {
		case FnURLAuth:
			st, err := s.store.GetSettings(ctx, tenantID)
			if err != nil {
				return nil, err
			}
			p.auth, err = decodeURLAuth(c.Config, st.PlayKey)
			if err != nil {
				return nil, err
			}
		case FnHTTPS:
			if c.Config == "on" || strings.Contains(strings.ToLower(c.Config), `"on"`) {
				p.scheme = "https"
			}
		}
	}
	return p, nil
}

// resolveDomain resolves the playback domain: the requested one or the first
// enabled domain of the tenant.
func (s *Service) resolveDomain(ctx context.Context, tenantID int64, name string) (*Domain, error) {
	if name != "" {
		return s.store.GetDomain(ctx, tenantID, name)
	}
	domains, _, err := s.store.ListDomains(ctx, tenantID, "", "Enabled", 1, 100)
	if err != nil {
		return nil, err
	}
	if len(domains) == 0 {
		return nil, openapi.NotFound("InvalidDomainName.NotFound", "user %d has no enabled playback domain", tenantID)
	}
	// Prefer the automatically provisioned domain.
	for i := range domains {
		if domains[i].DomainName == s.cfg.CDN.DomainPrefix+strconv.FormatInt(tenantID, 10)+"."+s.cfg.CDN.CNAMESuffix {
			return &domains[i], nil
		}
	}
	return &domains[0], nil
}

// signedURL builds a playback URL for an object key on a domain, adding URL
// authentication when the domain has it enabled.
func (s *Service) signedURL(tenantID int64, d *playbackDomain, key string, ttl int64) string {
	if key == "" || strings.HasPrefix(key, "https://") || strings.HasPrefix(key, "http://") {
		return key
	}
	host := d.DomainName
	if port := s.cfg.CDN.PlaybackPort; port > 0 && d.scheme == "http" {
		host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	u := d.scheme + "://" + host + (&url.URL{Path: "/" + key}).EscapedPath()
	auth := d.auth
	if !auth.Enabled || auth.Key == "" {
		return u
	}
	if ttl <= 0 {
		ttl = int64(s.cfg.Play.DefaultAuthTimeout.Seconds())
	}
	if ttl > 24*3600 {
		ttl = 24 * 3600
	}
	// The edge accepts ts + domain timeout. Encode the requested expiry,
	// without extending the lifetime by a second domain timeout.
	ts := time.Now().Unix() + ttl - auth.Timeout
	rand := idgen.Alnum(8)
	uid := strconv.FormatInt(tenantID, 10)
	return u + "?auth_key=" + url.QueryEscape(AuthKey(auth.Type, "/"+key, auth.Key, ts, rand, uid))
}

// VideoBase is the video summary embedded in play responses.
type VideoBase struct {
	VideoID      string    `json:"VideoId"`
	Title        string    `json:"Title"`
	Duration     string    `json:"Duration"`
	Status       string    `json:"Status"`
	CoverURL     string    `json:"CoverURL"`
	CreationTime time.Time `json:"CreationTime"`
	MediaType    string    `json:"MediaType"`
	CategoryID   int64     `json:"CategoryId"`
	Tags         string    `json:"Tags"`
}

// PlayInfo is one playable rendition.
type PlayInfo struct {
	PlayURL       string    `json:"PlayURL"`
	Format        string    `json:"Format"`
	Definition    string    `json:"Definition"`
	Height        int       `json:"Height"`
	Width         int       `json:"Width"`
	Bitrate       string    `json:"Bitrate"`
	Duration      string    `json:"Duration"`
	Size          int64     `json:"Size"`
	StreamType    string    `json:"StreamType"`
	Encrypt       int       `json:"Encrypt"`
	Fps           string    `json:"Fps"`
	Codec         string    `json:"Codec"`
	MasterPlayURL string    `json:"MasterPlayURL,omitempty"`
	CreationTime  time.Time `json:"CreationTime"`
}

// PlayInfoResult is the response of GetPlayInfo.
type PlayInfoResult struct {
	VideoBase    VideoBase  `json:"VideoBase"`
	PlayInfoList []PlayInfo `json:"PlayInfoList"`
	Total        int        `json:"Total"`
}

func formatFilter(formats []string) map[string]bool {
	if len(formats) == 0 {
		return nil
	}
	m := map[string]bool{}
	for _, f := range formats {
		m[normalizeContainer(f)] = true
	}
	return m
}

var directPlayExts = map[string]bool{"mp4": true, "m4v": true, "mov": true, "webm": true, "flv": true, "m3u8": true, "mkv": true}

// GetPlayInfo returns the playable renditions of a video.
func (s *Service) GetPlayInfo(ctx context.Context, tenantID int64, videoID string, formats []string, definition, playDomain string, authTimeout int64) (*PlayInfoResult, error) {
	v, err := s.store.GetVideo(ctx, tenantID, videoID)
	if err != nil {
		return nil, err
	}
	if v.Status == StatusUploading || v.Status == StatusBlocked || v.SourceKey == "" {
		return nil, openapi.Conflict("InvalidVideo.Status", "video %q has not finished uploading", videoID)
	}
	d, err := s.playDomain(ctx, tenantID, playDomain)
	if err != nil {
		return nil, err
	}
	if d.Status != "Enabled" {
		return nil, openapi.Forbidden("domain %q is disabled", d.DomainName)
	}
	base := VideoBase{
		VideoID: v.VideoID, Title: v.Title, Duration: fmtFloat(v.Duration), Status: v.Status,
		CoverURL: s.signedURL(tenantID, d, v.CoverKey, authTimeout), CreationTime: v.CreatedAt,
		MediaType: "video", CategoryID: v.CategoryID, Tags: strings.Join(v.Tags, ","),
	}
	want := formatFilter(formats)
	var list []PlayInfo
	streams, err := s.store.ListStreams(ctx, tenantID, videoID, true)
	if err != nil {
		return nil, err
	}
	for _, st := range streams {
		if want != nil && !want[st.Format] {
			continue
		}
		if definition != "" && !strings.EqualFold(definition, st.Definition) {
			continue
		}
		pi := PlayInfo{
			PlayURL: s.signedURL(tenantID, d, st.ObjectKey, authTimeout), Format: st.Format, Definition: st.Definition,
			Height: st.Height, Width: st.Width, Bitrate: strconv.FormatFloat(float64(st.Bitrate)/1e6, 'f', 3, 64),
			Duration: fmtFloat(st.Duration), Size: st.Size, StreamType: "video", Encrypt: boolInt(st.Encrypt),
			Fps: fmtFloat(st.FPS), Codec: st.Codec, CreationTime: st.CreatedAt,
		}
		if st.MasterKey != "" {
			pi.MasterPlayURL = s.signedURL(tenantID, d, st.MasterKey, authTimeout)
		}
		list = append(list, pi)
	}
	if len(list) == 0 && len(streams) == 0 {
		// Nothing transcoded yet: offer the source file when it is directly playable.
		ext := extOf(v.SourceKey)
		if directPlayExts[ext] && (want == nil || want[normalizeContainer(ext)]) && (definition == "" || strings.EqualFold(definition, "Source")) {
			list = append(list, PlayInfo{
				PlayURL: s.signedURL(tenantID, d, v.SourceKey, authTimeout), Format: normalizeContainer(ext),
				Definition: "Source", Duration: fmtFloat(v.Duration), Size: v.SourceSize, StreamType: "video",
				CreationTime: v.CreatedAt,
			})
		}
	}
	if list == nil {
		list = []PlayInfo{}
	}
	return &PlayInfoResult{VideoBase: base, PlayInfoList: list, Total: len(list)}, nil
}

// PlayAuthPayload is the content of a PlayAuth token (base64 JSON).
type PlayAuthPayload struct {
	VideoMeta      VideoBase `json:"VideoMeta"`
	AccessKeyID    string    `json:"AccessKeyId"`
	SecurityToken  string    `json:"SecurityToken"`
	AuthInfo       string    `json:"AuthInfo"`
	PlayDomainList []string  `json:"PlayDomainList"`
	PlayKey        string    `json:"PlayKey"`
	VideoID        string    `json:"VideoId"`
}

func playKeySignature(videoID, playKey string, ts int64, rand, uid string) string {
	payload := videoID + "-" + strconv.FormatInt(ts, 10) + "-" + rand + "-" + uid + "-" + playKey
	sum := md5.Sum([]byte(payload))
	return strconv.FormatInt(ts, 10) + "-" + rand + "-" + uid + "-" + hex.EncodeToString(sum[:])
}

// GetPlayAuth issues a short lived token that lets a player fetch play
// information without an access key.
func (s *Service) GetPlayAuth(ctx context.Context, tenantID int64, videoID string, authTimeout int64, playDomain string) (string, error) {
	v, err := s.store.GetVideo(ctx, tenantID, videoID)
	if err != nil {
		return "", err
	}
	if v.Status == StatusUploading || v.Status == StatusBlocked || v.SourceKey == "" {
		return "", openapi.Conflict("InvalidVideo.Status", "video %q has not finished uploading", videoID)
	}
	st, err := s.Settings(ctx, tenantID)
	if err != nil {
		return "", err
	}
	d, err := s.playDomain(ctx, tenantID, playDomain)
	if err != nil {
		return "", err
	}
	if d.Status != "Enabled" {
		return "", openapi.Forbidden("playback domain is disabled")
	}
	if authTimeout <= 0 {
		authTimeout = int64(s.cfg.Play.DefaultAuthTimeout.Seconds())
	}
	if authTimeout > 24*3600 {
		authTimeout = 24 * 3600
	}
	ts := time.Now().Unix() + authTimeout
	payload := PlayAuthPayload{
		VideoMeta: VideoBase{
			VideoID: v.VideoID, Title: v.Title, Duration: fmtFloat(v.Duration), Status: v.Status,
			CoverURL: s.signedURL(tenantID, d, v.CoverKey, authTimeout), CreationTime: v.CreatedAt,
			MediaType: "video", CategoryID: v.CategoryID, Tags: strings.Join(v.Tags, ","),
		},
		PlayDomainList: []string{d.DomainName},
		PlayKey:        playKeySignature(v.VideoID, st.PlayKey, ts, idgen.Alnum(8), strconv.FormatInt(tenantID, 10)),
		VideoID:        v.VideoID,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", openapi.InternalError("failed to encode play auth: %v", err)
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

// PlayInfoFromAuth validates a PlayAuth token and returns play information.
func (s *Service) PlayInfoFromAuth(ctx context.Context, playAuth string) (*PlayInfoResult, error) {
	raw, err := base64.StdEncoding.DecodeString(playAuth)
	if err != nil {
		// Tolerate URL-safe or unpadded encodings.
		raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(playAuth, "="))
		if err != nil {
			return nil, openapi.Forbidden("PlayAuth is not valid base64")
		}
	}
	var payload PlayAuthPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, openapi.Forbidden("PlayAuth is not valid")
	}
	parts := strings.Split(payload.PlayKey, "-")
	if len(parts) != 4 || payload.VideoID == "" {
		return nil, openapi.Forbidden("PlayAuth is not valid")
	}
	ts, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return nil, openapi.Forbidden("PlayAuth is not valid")
	}
	tenantID, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || tenantID <= 0 {
		return nil, openapi.Forbidden("PlayAuth is not valid")
	}
	st, err := s.store.GetSettings(ctx, tenantID)
	if err != nil {
		return nil, openapi.Forbidden("PlayAuth is not valid")
	}
	if err := s.ident.ValidateDelegatedUser(ctx, tenantID); err != nil {
		return nil, openapi.Forbidden("account is unavailable")
	}
	expected := playKeySignature(payload.VideoID, st.PlayKey, ts, parts[1], parts[2])
	if !hmac.Equal([]byte(expected), []byte(payload.PlayKey)) {
		return nil, openapi.Forbidden("PlayAuth signature does not match")
	}
	remaining := ts - time.Now().Unix()
	if remaining <= 0 {
		return nil, openapi.Forbidden("PlayAuth has expired")
	}
	domain := ""
	if len(payload.PlayDomainList) > 0 {
		domain = payload.PlayDomainList[0]
	}
	return s.GetPlayInfo(ctx, tenantID, payload.VideoID, nil, "", domain, remaining)
}

// DescribePlayerAccessKey returns the tenant's play key (used for URL auth).
func (s *Service) DescribePlayerAccessKey(ctx context.Context, tenantID int64) (string, error) {
	st, err := s.Settings(ctx, tenantID)
	if err != nil {
		return "", err
	}
	return st.PlayKey, nil
}

// SetPlayerAccessKey rotates the tenant's play key.
func (s *Service) SetPlayerAccessKey(ctx context.Context, tenantID int64, key string) error {
	if _, err := s.Settings(ctx, tenantID); err != nil {
		return err
	}
	if len(key) < 16 || len(key) > 128 {
		return openapi.InvalidParameter("AccessKey must be 16-128 characters")
	}
	return s.store.setPlayKey(ctx, tenantID, key)
}
