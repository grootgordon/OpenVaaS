package edge

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"text/template"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge/openresty"
)

// restyVersionRE extracts the version from `openresty -V`.
var restyVersionRE = regexp.MustCompile(`openresty/([0-9][0-9a-z.]*)`)

// caBundleCandidates are the CA bundles the manager searches for
// upstream TLS verification; server.ca_file takes precedence.
var caBundleCandidates = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/tls/certs/ca-certificates.crt",
	"/etc/ssl/cert.pem",
}

// defaultResolver reads the name servers of /etc/resolv.conf. The list
// may be empty (no DNS).
func defaultResolver() []string {
	data, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		rest, found := strings.CutPrefix(line, "nameserver ")
		if !found {
			continue
		}
		rest = strings.TrimSpace(rest)
		if rest == "" {
			continue
		}
		if strings.Contains(rest, ":") && !strings.Contains(rest, "]") {
			// bare IPv6 name server: resolvers need addr:port
			rest = "[" + rest + "]:53"
		} else if !strings.Contains(rest, ":") {
			rest = rest + ":53"
		}
		out = append(out, rest)
	}
	return out
}

// lookupCABundle returns the first existing CA bundle, preferring the
// configured one.
func lookupCABundle(configured string) string {
	if configured != "" {
		if st, err := os.Stat(configured); err == nil && !st.IsDir() {
			return configured
		}
	}
	for _, c := range caBundleCandidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// storeTemplate is one rendered origin tier store.
type storeTemplate struct {
	Name, NameRE                                               string
	Kind, Root, Endpoint, Scheme, Region, AccessKey, SecretKey string
	PathStyle                                                  string
}

// limitsTemplate is the optional request and connection protection.
// The zones and the per location directives render only when the
// corresponding limit is on; Rate is the rendered nginx rate value.
type limitsTemplate struct {
	RateOn           bool
	Rate             string
	Burst            int
	ConnOn           bool
	ConnectionsPerIP int
}

// nginxRate renders requests per second as a limit_req rate value.
// nginx counts whole requests per second or per minute, so an integer
// rate stays r/s and a fractional rate becomes an r/m value rounded
// down: the protection never gets looser than configured. Rates below
// one request per minute become exactly that, the finest nginx rate.
func nginxRate(rps float64) string {
	if rps >= 1 && rps == math.Trunc(rps) {
		return fmt.Sprintf("%dr/s", int64(rps))
	}
	perMinute := int64(math.Floor(rps * 60))
	if perMinute < 1 {
		perMinute = 1
	}
	return fmt.Sprintf("%dr/m", perMinute)
}

// limitsTemplateData fills limitsTemplate from the configuration. A
// limit renders when it is set; requests_per_second and burst must be
// set together (the rule of Config.validate).
func limitsTemplateData(cfg Config) limitsTemplate {
	var out limitsTemplate
	l := cfg.Server.Limits
	if l.RequestsPerSecond > 0 && l.Burst > 0 {
		out.RateOn = true
		out.Rate = nginxRate(l.RequestsPerSecond)
		out.Burst = l.Burst
	}
	if l.ConnectionsPerIP > 0 {
		out.ConnOn = true
		out.ConnectionsPerIP = l.ConnectionsPerIP
	}
	return out
}

// nginxTemplate is the data of nginx.conf.tmpl (03a-LUA-CONTRACT.md 6).
type nginxTemplate struct {
	Listen, TLSListen, TLSCert, TLSKey string
	Workers, Connections               string // rendered numbers
	TrustedProxies                     []string
	KeysZone, CacheDir, MaxBytes       string
	MaxObjectBytes                     int64
	DefaultTTL                         int64
	RestyVersion                       string
	Inactive                           string // nginx duration
	ServeStale                         bool
	LuaPath                            string
	PidPath, ErrorLog, AccessLog       string
	AdminSock, OriginSock              string
	TempDir                            string
	ClientMaxBodySize                  string
	Resolver                           string   // nginx resolver directive value
	ResolverList                       []string // Lua side name servers
	AllowPrivateOrigins                bool
	SSLTrustedCert                     string // empty: no bundle, verify stays off for origins
	StoresFile                         string
	Stores                             []storeTemplate
	Limits                             limitsTemplate
}

// luaQuote renders a Go string as a Lua string literal (double quoted,
// backslash escapes).
func luaQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if c < 0x20 || c == 0x7f {
				fmt.Fprintf(&b, `\%03o`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// nginxToken rejects values that could break out of an nginx token:
// quotes, backslashes, newlines, semicolons and comment starts.
func nginxToken(name, value string) error {
	if value == "" {
		return fmt.Errorf("edge: %s must not be empty", name)
	}
	if strings.ContainsAny(value, "\"'\\\n\r;#") {
		return fmt.Errorf("edge: %s %q contains a character nginx cannot render", name, value)
	}
	if strings.TrimSpace(value) != value {
		return fmt.Errorf("edge: %s %q has leading or trailing space", name, value)
	}
	return nil
}

// nginxTokenStrict additionally rejects spaces and slashes (store names
// and shared memory sizes).
func nginxTokenStrict(name, value string) error {
	if err := nginxToken(name, value); err != nil {
		return err
	}
	if strings.ContainsAny(value, " /") {
		return fmt.Errorf("edge: %s %q contains a space or slash", name, value)
	}
	return nil
}

// nginxDuration renders a time.Duration as an nginx time value ("168h").
func nginxDuration(d time.Duration) string {
	if d <= 0 {
		return "0"
	}
	var b strings.Builder
	if h := d / time.Hour; h > 0 {
		fmt.Fprintf(&b, "%dh", h)
		d -= h * time.Hour
	}
	if m := d / time.Minute; m > 0 {
		fmt.Fprintf(&b, "%dm", m)
		d -= m * time.Minute
	}
	if s := d / time.Second; s > 0 {
		fmt.Fprintf(&b, "%ds", s)
		d -= s * time.Second
	}
	if ms := d / time.Millisecond; ms > 0 {
		fmt.Fprintf(&b, "%dms", ms)
	}
	return b.String()
}

// storeTemplates renders the configured stores: fs stores as static
// file locations, s3 stores as signing proxy locations.
func storeTemplates(cfg Config) ([]storeTemplate, error) {
	names := make([]string, 0, len(cfg.Storage.Stores))
	for name := range cfg.Storage.Stores {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]storeTemplate, 0, len(names))
	for _, name := range names {
		sc := cfg.Storage.Stores[name]
		if err := nginxTokenStrict("store name", name); err != nil {
			return nil, err
		}
		kind := strings.ToLower(strings.TrimSpace(sc.Type))
		st := storeTemplate{Name: name, Kind: kind, NameRE: regexp.QuoteMeta(name)}
		switch kind {
		case "fs", "file", "local":
			st.Kind = "fs"
			if err := nginxToken("store root", sc.Root); err != nil {
				return nil, fmt.Errorf("edge: store %q: %w", name, err)
			}
			st.Root = sc.Root
		case "s3", "minio", "oss":
			if strings.TrimSpace(sc.S3Config.Endpoint) == "" {
				return nil, fmt.Errorf("edge: store %q: s3 endpoint is required", name)
			}
			if err := nginxToken("store endpoint", strings.TrimSpace(sc.S3Config.Endpoint)); err != nil {
				return nil, fmt.Errorf("edge: store %q: %w", name, err)
			}
			st.Endpoint = strings.TrimSpace(sc.S3Config.Endpoint)
			st.Scheme = "http"
			if sc.S3Config.UseSSL {
				st.Scheme = "https"
			}
			st.Region = strings.TrimSpace(sc.S3Config.Region)
			if st.Region == "" {
				st.Region = "us-east-1"
			}
			st.AccessKey = sc.S3Config.AccessKey
			st.SecretKey = sc.S3Config.SecretKey
			// Unset path_style means path style (the brief's rule).
			st.PathStyle = "true"
			if sc.S3Config.PathStyle != nil && !*sc.S3Config.PathStyle {
				st.PathStyle = "false"
			}
		default:
			return nil, fmt.Errorf("edge: store %q: unknown type %q", name, sc.Type)
		}
		out = append(out, st)
	}
	return out, nil
}

// renderStoresLua renders run/stores.lua, the Lua table the origin tier
// reads at start. It carries the S3 credentials, so it is written 0600
// and nginx.conf only names its path.
func renderStoresLua(stores []storeTemplate) []byte {
	var b strings.Builder
	b.WriteString("-- Rendered by the openvaas-edge manager. Holds the S3\n")
	b.WriteString("-- credentials of the stores: mode 0600, never logged.\n")
	b.WriteString("return {\n")
	for _, st := range stores {
		b.WriteString("  [" + luaQuote(st.Name) + "] = {\n")
		b.WriteString("    kind = " + luaQuote(st.Kind) + ",\n")
		if st.Kind == "fs" {
			b.WriteString("    root = " + luaQuote(st.Root) + ",\n")
		} else {
			b.WriteString("    endpoint = " + luaQuote(st.Endpoint) + ",\n")
			b.WriteString("    scheme = " + luaQuote(st.Scheme) + ",\n")
			b.WriteString("    region = " + luaQuote(st.Region) + ",\n")
			b.WriteString("    access_key = " + luaQuote(st.AccessKey) + ",\n")
			b.WriteString("    secret_key = " + luaQuote(st.SecretKey) + ",\n")
			b.WriteString("    path_style = " + st.PathStyle + ",\n")
		}
		b.WriteString("  },\n")
	}
	b.WriteString("}\n")
	return []byte(b.String())
}

// renderConfig renders nginx.conf (and the sibling stores.lua) for the
// manager runtime directory.
func renderConfig(cfg Config, runDir, luaPath, restyVersion string) ([]byte, error) {
	for _, v := range []struct{ name, value string }{
		{"server.listen", cfg.Server.Listen},
		{"cache.dir", cfg.Cache.Dir},
		{"cache.keys_zone", cfg.Cache.KeysZone},
		{"log.access_log", cfg.Log.AccessLog},
	} {
		if v.value == "" && v.name == "log.access_log" {
			continue // empty means stdout
		}
		if err := nginxToken(v.name, v.value); err != nil {
			return nil, err
		}
	}
	if err := nginxTokenStrict("cache.keys_zone", cfg.Cache.KeysZone); err != nil {
		return nil, err
	}
	if cfg.Server.TLSListen != "" {
		if err := nginxToken("tls_listen", cfg.Server.TLSListen); err != nil {
			return nil, err
		}
		if err := nginxToken("tls_cert", cfg.Server.TLSCert); err != nil {
			return nil, err
		}
		if err := nginxToken("tls_key", cfg.Server.TLSKey); err != nil {
			return nil, err
		}
	}
	stores, err := storeTemplates(cfg)
	if err != nil {
		return nil, err
	}
	// S3 stores talk TLS to their endpoint: without a CA bundle the
	// signature would pass but the certificate could not be verified.
	httpsStore := false
	for _, st := range stores {
		if st.Kind == "s3" && st.Scheme == "https" {
			httpsStore = true
		}
	}
	caFile := ""
	if httpsStore {
		caFile = lookupCABundle(cfg.Server.CAFile)
		if caFile == "" {
			return nil, fmt.Errorf("edge: an https store needs a CA bundle for upstream verification; set server.ca_file or provide one of %s", strings.Join(caBundleCandidates, ", "))
		}
	} else {
		caFile = lookupCABundle(cfg.Server.CAFile)
	}
	// Name servers: the configuration wins, then /etc/resolv.conf.
	resolvers := []string{}
	if t := strings.TrimSpace(cfg.Server.Resolver); t != "" {
		for _, r := range strings.Fields(t) {
			if err := nginxToken("server.resolver", r); err != nil {
				return nil, err
			}
			resolvers = append(resolvers, r)
		}
	}
	if len(resolvers) == 0 {
		resolvers = defaultResolver()
	}
	accessLog := cfg.Log.AccessLog
	if accessLog == "" {
		accessLog = "/dev/stdout"
	}
	workers := "auto"
	if cfg.Server.Workers > 0 {
		workers = fmt.Sprint(cfg.Server.Workers)
	}
	storesFile := filepath.Join(runDir, "stores.lua")
	data := nginxTemplate{
		Listen:              cfg.Server.Listen,
		TLSListen:           cfg.Server.TLSListen,
		TLSCert:             cfg.Server.TLSCert,
		TLSKey:              cfg.Server.TLSKey,
		Workers:             workers,
		Connections:         fmt.Sprint(cfg.Server.Connections),
		TrustedProxies:      cfg.Server.TrustedProxies,
		KeysZone:            cfg.Cache.KeysZone,
		CacheDir:            cfg.Cache.Dir,
		MaxBytes:            fmt.Sprintf("%d", cfg.Cache.MaxBytes),
		MaxObjectBytes:      cfg.Cache.MaxObjectBytes,
		DefaultTTL:          cfg.Cache.DefaultTTL,
		RestyVersion:        restyVersion,
		Inactive:            nginxDuration(cfg.Cache.Inactive),
		ServeStale:          cfg.Cache.ServeStale != nil && *cfg.Cache.ServeStale,
		LuaPath:             luaPath,
		PidPath:             filepath.Join(runDir, "nginx.pid"),
		ErrorLog:            filepath.Join(runDir, "error.log"),
		AccessLog:           accessLog,
		AdminSock:           filepath.Join(runDir, "admin.sock"),
		OriginSock:          filepath.Join(runDir, "origin.sock"),
		TempDir:             runDir,
		ClientMaxBodySize:   "1m",
		Resolver:            strings.Join(resolvers, " "),
		ResolverList:        resolvers,
		AllowPrivateOrigins: cfg.AllowPrivateOrigins,
		SSLTrustedCert:      caFile,
		StoresFile:          storesFile,
		Stores:              stores,
		Limits:              limitsTemplateData(cfg),
	}
	raw, err := template.ParseFS(openresty.FS, "nginx.conf.tmpl")
	if err != nil {
		return nil, fmt.Errorf("edge: nginx template: %w", err)
	}
	var out strings.Builder
	if err := raw.Execute(&out, data); err != nil {
		return nil, fmt.Errorf("edge: nginx render: %w", err)
	}
	if err := os.WriteFile(storesFile, renderStoresLua(stores), 0o600); err != nil {
		return nil, fmt.Errorf("edge: write stores.lua: %w", err)
	}
	_ = os.Chmod(storesFile, 0o600)
	return []byte(out.String()), nil
}

// lookupOpenResty finds the nginx executable (manager spec 3). The
// error names every path searched.
//
// Candidates that exist but are no OpenResty (nginx with ngx_lua) are
// skipped, so a plain nginx on the PATH never blocks the repository
// build further down the order. The two sources the operator names
// explicitly (server.openresty and OPENVAAS_OPENRESTY) are the
// exception: an unusable binary there fails the start with its
// verification error instead of falling through silently.
func lookupOpenResty(cfg Config) (string, error) {
	var tried []string
	try := func(path string) (string, bool, error) {
		if path == "" {
			return "", false, nil
		}
		tried = append(tried, path)
		st, err := os.Stat(path)
		if err != nil || st.IsDir() {
			return "", false, nil
		}
		if _, verr := verifyBinary(path); verr != nil {
			return "", false, verr
		}
		return path, true, nil
	}
	for _, c := range []struct{ what, path string }{
		{"server.openresty", cfg.Server.Openresty},
		{"OPENVAAS_OPENRESTY", os.Getenv("OPENVAAS_OPENRESTY")},
	} {
		bin, ok, verr := try(c.path)
		if ok {
			return bin, nil
		}
		if verr != nil {
			return "", fmt.Errorf("edge: %s=%q is not usable: %v (searched %s)", c.what, c.path, verr, strings.Join(tried, ", "))
		}
	}
	for _, name := range []string{"openresty", "nginx"} {
		if found, err := exec.LookPath(name); err == nil && found != "" {
			if bin, ok, _ := try(found); ok {
				return bin, nil
			}
			continue
		}
		tried = append(tried, "PATH:"+name)
	}
	candidates := []string{
		"/usr/local/openresty/bin/openresty",
		"/opt/openresty/bin/openresty",
	}
	if repo, err := filepath.Abs(filepath.Join(".", "bin", "openresty", "bin", "openresty")); err == nil {
		candidates = append(candidates, repo)
	}
	for _, c := range candidates {
		if bin, ok, _ := try(c); ok {
			return bin, nil
		}
	}
	return "", fmt.Errorf("edge: no OpenResty executable found (searched %s); build one with `make openresty` or point server.openresty or OPENVAAS_OPENRESTY at it, see docs/ops/DEPLOY.md", strings.Join(tried, ", "))
}

// verifyBinary runs `<bin> -V` once and refuses binaries without the
// Lua module. It returns the OpenResty version when the output shows
// one.
func verifyBinary(bin string) (string, error) {
	cmd := exec.Command(bin, "-V")
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("edge: %s -V failed: %v", bin, err)
	}
	text := out.String()
	if !strings.Contains(strings.ToLower(text), "openresty") && !strings.Contains(text, "ngx_lua") {
		return "", fmt.Errorf("edge: %s is not an OpenResty (nginx with ngx_lua) binary", bin)
	}
	if m := restyVersionRE.FindStringSubmatch(text); m != nil {
		return m[1], nil
	}
	return "unknown", nil
}

// assetsHash hashes the embedded assets; the extraction directory is
// one hash so an upgrade never mixes versions.
func assetsHash() (string, error) {
	h := sha256.New()
	var names []string
	err := fs.WalkDir(openresty.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	for _, name := range names {
		data, err := openresty.FS.ReadFile(name)
		if err != nil {
			return "", err
		}
		io.WriteString(h, name)
		h.Write([]byte{0})
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

// extractAssets writes the embedded Lua modules into runDir/lua/<hash>/
// and returns their package path. Existing extractions are reused;
// older hash directories are left alone (a restart may still need them).
func extractAssets(runDir string) (luaPath string, err error) {
	hash, err := assetsHash()
	if err != nil {
		return "", err
	}
	dst := filepath.Join(runDir, "lua", hash)
	if _, err := os.Stat(filepath.Join(dst, "nginx.conf.tmpl")); err != nil {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return "", fmt.Errorf("edge: create extraction dir: %w", err)
		}
		err := fs.WalkDir(openresty.FS, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := openresty.FS.ReadFile(p)
			if err != nil {
				return err
			}
			target := filepath.Join(dst, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			return os.WriteFile(target, data, 0o644)
		})
		if err != nil {
			return "", fmt.Errorf("edge: extract assets: %w", err)
		}
	}
	return filepath.Join(dst, "lua", "?.lua"), nil
}

// process is one supervised OpenResty child process.
type process struct {
	bin    string
	runDir string
	logger *slog.Logger

	cmd      *exec.Cmd
	exited   chan struct{} // closed once the pipes are drained and Wait returned
	exitErr  error
	exitOnce sync.Once
	mu       sync.Mutex
}

// startProcess starts `openresty -p <runDir> -c nginx.conf -g daemon
// off;` in its own process group. Permissions (review fix J1): the
// runtime directory is tightened to 0700 on every start (an existing
// directory keeps its mode), the rendered files stay 0600 and the unix
// sockets are chmodded to 0600 as soon as nginx creates them, so the
// admin API and the origin tier are usable only by the account that
// runs the manager. Go's syscall.SysProcAttr has no Umask field (also
// not on Linux, checked with Go 1.27) and the manager cannot change its
// own umask, which it shares with every goroutine, so the modes are
// enforced by the explicit chmod calls. Access log destination (review
// fix J2): when the rendered configuration writes the access log to
// /dev/stdout, the child's stdout goes to the manager's stdout
// verbatim (one raw JSON object per line, like the old edge); otherwise
// it joins the manager log, and the child's stderr always does.
func startProcess(bin, runDir string, logger *slog.Logger) (*process, error) {
	_ = os.Chmod(runDir, 0o700)
	_ = os.Chmod(filepath.Join(runDir, "nginx.conf"), 0o600)
	_ = os.Chmod(filepath.Join(runDir, "stores.lua"), 0o600)
	stdoutVerbatim := false
	if conf, err := os.ReadFile(filepath.Join(runDir, "nginx.conf")); err == nil {
		stdoutVerbatim = strings.Contains(string(conf), "access_log /dev/stdout")
	}
	p := &process{bin: bin, runDir: runDir, logger: logger, exited: make(chan struct{})}
	cmd := exec.Command(bin, "-p", runDir, "-c", "nginx.conf", "-g", "daemon off;")
	cmd.Dir = runDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	setPdeathsig(cmd.SysProcAttr)
	var ioDone sync.WaitGroup
	if stdoutVerbatim {
		cmd.Stdout = os.Stdout
	} else {
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		ioDone.Add(1)
		go func() {
			defer ioDone.Done()
			p.drain(stdout)
		}()
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	ioDone.Add(1)
	go func() {
		defer ioDone.Done()
		p.drain(stderr)
	}()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("edge: start %s: %w", bin, err)
	}
	p.cmd = cmd
	go p.chmodSockets()
	go func() {
		// The pipes are closed by Wait; drain them completely first so
		// a child exit during shutdown cannot lose log lines.
		ioDone.Wait()
		err := cmd.Wait()
		p.exitErr = err
		p.exitOnce.Do(func() { close(p.exited) })
	}()
	return p, nil
}

// chmodSockets tightens the listening unix sockets after nginx binds
// them. The manager also removes stale sockets before a restart, so
// this runs on every start.
func (p *process) chmodSockets() {
	deadline := time.Now().Add(30 * time.Second)
	targets := []string{
		filepath.Join(p.runDir, "admin.sock"),
		filepath.Join(p.runDir, "origin.sock"),
	}
	for _, target := range targets {
		for time.Now().Before(deadline) {
			if st, err := os.Stat(target); err == nil && st.Mode()&os.ModeSocket != 0 {
				_ = os.Chmod(target, 0o600)
				break
			}
			select {
			case <-p.exited:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
}

// drain logs one child output line at a time. Access log lines arrive
// here when log.access_log is empty.
func (p *process) drain(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		p.logger.Info("openresty: " + sc.Text())
	}
}

// done reports the exit of the process.
func (p *process) done() <-chan struct{} { return p.exited }

// sig sends a signal to the process group.
func (p *process) sig(s syscall.Signal) {
	if p.cmd == nil || p.cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-p.cmd.Process.Pid, s)
	_ = syscall.Kill(p.cmd.Process.Pid, s)
}

// stop runs the shutdown sequence: SIGTERM (graceful quit), up to 20 s,
// then SIGKILL of the process group.
func (p *process) stop() {
	p.mu.Lock()
	if p.cmd == nil {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	p.sig(syscall.SIGTERM)
	select {
	case <-p.exited:
	case <-time.After(20 * time.Second):
		p.logger.Warn("edge: openresty did not exit on SIGTERM, killing")
		p.sig(syscall.SIGKILL)
		select {
		case <-p.exited:
		case <-time.After(5 * time.Second):
		}
	}
}

// errorTail returns the last bytes of the runtime error log.
func errorTail(runDir string) string {
	data, err := os.ReadFile(filepath.Join(runDir, "error.log"))
	if err != nil {
		return ""
	}
	if len(data) > 2048 {
		data = data[len(data)-2048:]
	}
	return strings.TrimSpace(string(data))
}
