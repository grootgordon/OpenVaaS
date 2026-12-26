// Package edge implements the OpenVaaS CDN edge node: an HTTP caching
// reverse proxy in front of the object store, routed by Host header. It
// has no database; domains, purge/preload tasks and usage reporting come
// from the VOD control plane over a small internal HTTP API. When the
// control plane is unreachable the edge keeps serving from its last known
// configuration and its disk cache.
package edge

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/httpx"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// X-Cache values.
const (
	cacheHit         = "HIT"
	cacheMiss        = "MISS"
	cacheExpired     = "EXPIRED"
	cacheRevalidated = "REVALIDATED"
	cacheBypass      = "BYPASS"
)

// maxPlaylistBytes bounds the playlists that are buffered for rewriting.
const maxPlaylistBytes = 64 << 20

// cacheKey identifies a cached representation.
type cacheKey struct {
	domain string
	path   string
	query  string
}

// Names may move between accounts or origins. Keep a separate cache
// namespace even when a previous owner's objects remain on disk.
func (d *domain) cacheKey(urlPath string) cacheKey {
	scope := strings.Join([]string{d.name, strconv.FormatInt(d.TenantId, 10), d.Store, d.Bucket, d.OriginType, d.OriginAddress}, "\x00")
	return cacheKey{domain: scope, path: urlPath}
}

func (k cacheKey) key() string { return hashKey(k.domain, k.path, k.query) }

// Server is a running edge node.
type Server struct {
	cfg     Config
	logger  *slog.Logger
	stores  *storage.Registry
	cache   *Cache
	metrics *httpx.Metrics
	access  *accessLogger
	cp      *controlClient
	usage   *usageTracker
	flight  *flightGroup

	originClient *http.Client
	domains      atomic.Pointer[domainTable]
	lastTaskID   atomic.Int64
	statePath    string
	now          func() time.Time

	httpServer *http.Server
	tlsServer  *http.Server

	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
}

// newEmbeddedServer builds the embedded (Go data plane) edge node:
// object stores, disk cache index, persisted state and the HTTP handler.
// It never fails because the control plane is down.
func newEmbeddedServer(cfg Config, logger *slog.Logger) (*Server, error) {
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	stores, err := storage.BuildRegistry(cfg.Storage.Stores, cfg.Storage.Default)
	if err != nil {
		return nil, fmt.Errorf("edge: storage: %w", err)
	}
	cache, err := newCache(cfg.Cache.Dir, cfg.Cache.MaxBytes, cfg.Cache.MaxObjectBytes)
	if err != nil {
		return nil, err
	}
	access, err := newAccessLogger(cfg.Log.AccessLog)
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg:          cfg,
		logger:       logger,
		stores:       stores,
		cache:        cache,
		metrics:      httpx.NewMetrics(),
		access:       access,
		cp:           newControlClient(cfg.ControlPlane.Endpoint, cfg.ControlPlane.InternalToken),
		usage:        newUsageTracker(cfg.Cache.Dir + "/usage.json"),
		flight:       newFlightGroup(),
		originClient: &http.Client{Transport: httpx.OutboundTransport(cfg.AllowPrivateOrigins), CheckRedirect: httpx.NoRedirect},
		statePath:    cfg.Cache.Dir + "/state.json",
		now:          time.Now,
	}
	s.domains.Store(compileTable(domainsResponse{}))
	s.loadPersistedDomains()
	s.loadState()
	if cfg.Server.TLSListen != "" {
		s.tlsServer = &http.Server{
			Addr:              cfg.Server.TLSListen,
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       120 * time.Second,
			TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
		}
	}
	s.httpServer = &http.Server{
		Addr:              cfg.Server.Listen,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	handler := s.buildHandler()
	s.httpServer.Handler = handler
	if s.tlsServer != nil {
		s.tlsServer.Handler = handler
	}
	return s, nil
}

func (s *Server) buildHandler() http.Handler {
	return httpx.Chain(
		http.HandlerFunc(s.route),
		httpx.RequestID(),
		httpx.Recover(s.logger),
		s.accessLog(),
		httpx.HTTPMetrics(s.metrics, "edge"),
	)
}

// Handler exposes the HTTP handler (used by tests and the all-in-one
// binary).
func (s *Server) Handler() http.Handler { return s.httpServer.Handler }

// Addr returns the configured listen address.
func (s *Server) Addr() string { return strings.TrimSpace(s.cfg.Server.Listen) }

// StartBackground launches the control plane sync and usage loops. The
// first sync runs immediately in the background so a control plane that
// is down at boot does not delay start-up.
func (s *Server) StartBackground(ctx context.Context) {
	bgCtx, cancel := context.WithCancel(ctx)
	s.bgCancel = cancel
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		_ = s.SyncOnce(bgCtx)
		s.syncLoop(bgCtx)
	}()
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		s.usageLoop(bgCtx)
	}()
}

// StopBackground stops the background loops and waits for in-flight work.
func (s *Server) StopBackground() {
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.bgWG.Wait()
}

// Run serves HTTP until the context is canceled, then shuts down
// gracefully.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Server.Listen)
	if err != nil {
		return err
	}
	var tlsLn net.Listener
	if s.tlsServer != nil {
		cert, err := tls.LoadX509KeyPair(s.cfg.Server.TLSCert, s.cfg.Server.TLSKey)
		if err != nil {
			ln.Close()
			return fmt.Errorf("edge: tls certificate: %w", err)
		}
		s.tlsServer.TLSConfig.Certificates = []tls.Certificate{cert}
		if tlsLn, err = tls.Listen("tcp", s.cfg.Server.TLSListen, s.tlsServer.TLSConfig); err != nil {
			ln.Close()
			return err
		}
	}
	s.StartBackground(ctx)
	s.logger.Info("edge: listening", "addr", ln.Addr().String())
	errCh := make(chan error, 2)
	serve := func(srv *http.Server, l net.Listener) {
		err := srv.Serve(l)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}
	go serve(s.httpServer, ln)
	if tlsLn != nil {
		s.logger.Info("edge: listening (tls)", "addr", tlsLn.Addr().String())
		go serve(s.tlsServer, tlsLn)
	}
	select {
	case <-ctx.Done():
	case err = <-errCh:
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = s.httpServer.Shutdown(shutCtx)
	if s.tlsServer != nil {
		_ = s.tlsServer.Shutdown(shutCtx)
	}
	s.StopBackground()
	// Best effort: report and persist what was served before shutting down.
	repCtx, repCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer repCancel()
	_ = s.reportUsage(repCtx)
	if serr := s.usage.save(s.now()); serr != nil {
		s.logger.Warn("edge: persist usage failed", "error", serr)
	}
	return err
}

// Close stops the background loops and releases the access log.
func (s *Server) Close() error {
	s.originClient.CloseIdleConnections()
	s.StopBackground()
	if err := s.usage.save(s.now()); err != nil {
		s.logger.Warn("edge: persist usage failed", "error", err)
	}
	return s.access.close()
}

func (s *Server) lookupDomain(host string) *domain {
	if host == "" {
		return nil
	}
	t := s.domains.Load()
	if t == nil {
		return nil
	}
	return t.byName[host]
}

// route dispatches the health and metrics endpoints and hands everything
// else to the domain handler.
func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Via", "openvaas-edge")
	switch r.URL.Path {
	case "/healthz":
		w.Header().Set("Content-Type", "application/json")
		domains := 0
		if t := s.domains.Load(); t != nil {
			domains = len(t.list)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":      "ok",
			"service":     "edge",
			"domains":     domains,
			"cache_bytes": s.cache.bytes(),
		})
	case "/metrics":
		s.metrics.Set("openvaas_edge_cache_bytes", "Bytes currently stored in the disk cache", float64(s.cache.bytes()))
		s.metrics.Handler().ServeHTTP(w, r)
	default:
		s.handleObject(w, r)
	}
}

func (s *Server) handleObject(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	d := s.lookupDomain(hostOnly(r.Host))
	if d == nil {
		http.Error(w, "domain not found", http.StatusNotFound)
		return
	}
	if !d.enabled() {
		http.Error(w, "domain disabled", http.StatusForbidden)
		return
	}
	if !d.refererAllowed(r.Header.Get("Referer")) {
		http.Error(w, "referer not allowed", http.StatusForbidden)
		return
	}
	h := w.Header()
	if d.Cors {
		setCORS(h)
	}
	if r.Method == http.MethodOptions {
		h.Set("Allow", "GET, HEAD, OPTIONS")
		if d.Cors {
			h.Set("Access-Control-Allow-Headers", "If-None-Match, Range")
			h.Set("Access-Control-Max-Age", "86400")
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	urlPath := r.URL.Path
	query := r.URL.Query()
	authKey := query.Get("auth_key")
	authPath := query.Get("auth_path")
	verified := urlPath
	if d.UrlAuth.Enabled {
		if !d.UrlAuth.verify(urlPath, authKey, authPath, s.now()) {
			http.Error(w, "url auth failed", http.StatusForbidden)
			return
		}
		if authPath != "" {
			verified = authPath
		}
	}
	// Playlists are rewritten on every response; the cache holds the
	// origin bytes.
	var rewrite func([]byte) []byte
	if d.UrlAuth.Enabled && strings.EqualFold(path.Ext(urlPath), ".m3u8") {
		rewrite = func(body []byte) []byte { return rewritePlaylist(body, authKey, verified) }
	}

	ttl := time.Duration(d.ttl(urlPath, s.cfg.Cache.DefaultTTL)) * time.Second
	ck := d.cacheKey(urlPath)
	if !d.IgnoreQueryString {
		ck.query = canonicalQuery(r.URL.RawQuery)
	}
	originQuery := r.URL.RawQuery
	if d.UrlAuth.Enabled {
		query.Del("auth_key")
		query.Del("auth_path")
		originQuery = query.Encode()
	}
	req := originRequest{key: objectKey(urlPath), urlPath: urlPath, rawQuery: originQuery}
	if req.key == "" && !strings.EqualFold(d.OriginType, "self") {
		http.Error(w, "object not found", http.StatusNotFound)
		return
	}

	if ttl <= 0 {
		s.streamOrigin(w, r, d, req, ttl, rewrite)
		return
	}
	f, m, status, err := s.acquire(r.Context(), d, ck, ttl, originQuery)
	switch {
	case err == nil:
		defer f.Close()
		s.serveFile(w, r, d, f, m, status, ttl, rewrite)
	case errors.Is(err, errTooLarge):
		s.streamOrigin(w, r, d, req, ttl, rewrite)
	case errors.Is(err, errNotFound):
		http.Error(w, "object not found", http.StatusNotFound)
	case errors.Is(err, context.Canceled), errors.Is(err, errCacheGone):
		// The client went away or the entry vanished twice; nothing to do.
		if !errors.Is(err, context.Canceled) {
			s.logger.Error("edge: cache entry vanished", "domain", d.name, "path", urlPath)
			http.Error(w, "cache error", http.StatusInternalServerError)
		}
	default:
		s.logger.Error("edge: origin fetch failed", "domain", d.name, "path", urlPath, "error", err)
		http.Error(w, "origin fetch failed", http.StatusBadGateway)
	}
}

func setCORS(h http.Header) {
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	h.Set("Access-Control-Expose-Headers", "ETag, Content-Length, Content-Range, X-Cache, X-Request-Id")
}

// acquire returns an open file with the object for a cache key, fetching
// it from the origin when needed.
func (s *Server) acquire(ctx context.Context, d *domain, ck cacheKey, ttl time.Duration, rawQuery string) (*os.File, cacheMeta, string, error) {
	key := ck.key()
	for attempt := 0; attempt < 2; attempt++ {
		if _, state := s.cache.lookup(key, s.now()); state == cacheFresh {
			if m, f, err := s.cache.open(key); err == nil {
				return f, m, cacheHit, nil
			}
			continue // evicted or purged in between
		}
		res, release, err := s.obtain(ctx, d, ck, ttl, rawQuery)
		if err != nil {
			return nil, cacheMeta{}, "", err
		}
		var (
			f *os.File
			m cacheMeta
		)
		if res.temp != "" {
			m = res.meta
			f, err = os.Open(res.temp)
		} else {
			m, f, err = s.cache.open(key)
		}
		release()
		if err != nil {
			continue
		}
		return f, m, res.status, nil
	}
	return nil, cacheMeta{}, "", errCacheGone
}

// obtain fills the cache for a key, collapsing concurrent callers.
func (s *Server) obtain(ctx context.Context, d *domain, ck cacheKey, ttl time.Duration, rawQuery string) (*loadResult, func(), error) {
	fillCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.Cache.FillTimeout)
	defer cancel()
	return s.flight.do(ctx, ck.key(), func() (*loadResult, error) {
		return s.fill(fillCtx, d, ck, ttl, rawQuery)
	})
}

// fill revalidates a stale entry or fetches the object into the cache.
func (s *Server) fill(ctx context.Context, d *domain, ck cacheKey, ttl time.Duration, rawQuery string) (*loadResult, error) {
	key := ck.key()
	now := s.now()
	epoch := s.cache.epoch(d.name)
	req := originRequest{key: objectKey(ck.path), urlPath: ck.path, rawQuery: rawQuery}
	m, state := s.cache.lookup(key, now)
	if state == cacheStale {
		req.etag = m.ETag
		resp, err := s.openOrigin(ctx, d, req)
		if errors.Is(err, errNotModified) {
			expires := now.Add(ttl)
			s.cache.revalidate(key, expires, now)
			m.ExpiresAt = expires
			return &loadResult{meta: m, status: cacheRevalidated}, nil
		}
		if err != nil {
			if errors.Is(err, errNotFound) {
				s.cache.remove(key)
			}
			return nil, err
		}
		defer resp.body.Close()
		stored, temp, err := s.storeBody(d, ck, resp.body, resp.info, ttl, epoch)
		if err != nil {
			return nil, err
		}
		return &loadResult{meta: stored, status: cacheExpired, temp: temp}, nil
	}
	resp, err := s.openOrigin(ctx, d, req)
	if err != nil {
		return nil, err
	}
	defer resp.body.Close()
	if resp.info.Size > s.cache.maxObjectBytes {
		return nil, errTooLarge
	}
	stored, temp, err := s.storeBody(d, ck, resp.body, resp.info, ttl, epoch)
	if err != nil {
		return nil, err
	}
	return &loadResult{meta: stored, status: cacheMiss, temp: temp}, nil
}

func (s *Server) storeBody(d *domain, ck cacheKey, r io.Reader, info storage.ObjectInfo, ttl time.Duration, epoch uint64) (cacheMeta, string, error) {
	now := s.now()
	m := cacheMeta{
		Key:          ck.key(),
		Domain:       d.name,
		Path:         ck.path,
		Query:        ck.query,
		ExpiresAt:    now.Add(ttl),
		ETag:         normalizeETag(info.ETag),
		ContentType:  info.ContentType,
		LastModified: info.LastModified,
		LastAccess:   now,
	}
	if m.ContentType == "" {
		m.ContentType = storage.ContentTypeFor(ck.path)
	}
	return s.cache.store(m, r, epoch)
}

// serveFile answers from an open cached object.
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, d *domain, f *os.File, m cacheMeta, status string, ttl time.Duration, rewrite func([]byte) []byte) {
	h := w.Header()
	setObjectHeaders(h, d, m.ETag, m.ContentType, m.LastModified, status, ttl)
	if etagMatches(r.Header.Get("If-None-Match"), m.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if rewrite != nil {
		body, err := io.ReadAll(io.LimitReader(f, maxPlaylistBytes))
		if err != nil {
			http.Error(w, "read cached object", http.StatusInternalServerError)
			return
		}
		out := rewrite(body)
		h.Set("Content-Length", strconv.Itoa(len(out)))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(out)
		}
		return
	}
	spec, present := parseRangeHeader(r.Header.Get("Range"))
	if present {
		start, end, ok := spec.resolve(m.Size)
		if !ok {
			h.Set("Content-Range", "bytes */"+strconv.FormatInt(m.Size, 10))
			http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		length := end - start + 1
		h.Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(m.Size, 10))
		h.Set("Content-Length", strconv.FormatInt(length, 10))
		w.WriteHeader(http.StatusPartialContent)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, io.NewSectionReader(f, start, length))
		}
		return
	}
	h.Set("Content-Length", strconv.FormatInt(m.Size, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, f)
	}
}

// streamOrigin passes an object through without caching it (TTL 0 or
// objects larger than cache.max_object_bytes).
func (s *Server) streamOrigin(w http.ResponseWriter, r *http.Request, d *domain, req originRequest, ttl time.Duration, rewrite func([]byte) []byte) {
	h := w.Header()
	head := r.Method == http.MethodHead
	req.head = head
	if !head && rewrite == nil {
		if spec, present := parseRangeHeader(r.Header.Get("Range")); present {
			req.rng = spec.byteRange()
		}
	}
	resp, err := s.openOrigin(r.Context(), d, req)
	if err != nil {
		switch {
		case errors.Is(err, errNotFound):
			http.Error(w, "object not found", http.StatusNotFound)
		case errors.Is(err, errInvalidRange):
			if resp.info.Size >= 0 {
				h.Set("Content-Range", "bytes */"+strconv.FormatInt(resp.info.Size, 10))
			}
			http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
		case errors.Is(err, context.Canceled):
		default:
			s.logger.Error("edge: origin fetch failed", "domain", d.name, "path", req.urlPath, "error", err)
			http.Error(w, "origin fetch failed", http.StatusBadGateway)
		}
		return
	}
	defer resp.body.Close()
	setObjectHeaders(h, d, resp.info.ETag, resp.info.ContentType, resp.info.LastModified, cacheBypass, ttl)
	if etagMatches(r.Header.Get("If-None-Match"), resp.info.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if rewrite != nil {
		body, err := io.ReadAll(io.LimitReader(resp.body, maxPlaylistBytes))
		if err != nil {
			http.Error(w, "read origin object", http.StatusBadGateway)
			return
		}
		out := rewrite(body)
		h.Set("Content-Length", strconv.Itoa(len(out)))
		w.WriteHeader(http.StatusOK)
		if !head {
			_, _ = w.Write(out)
		}
		return
	}
	switch {
	case resp.partial:
		h.Set("Content-Range", resp.contentRange)
		if resp.info.Size >= 0 && strings.HasPrefix(resp.contentRange, "bytes ") {
			if sp, ok := parseContentRange(resp.contentRange); ok {
				h.Set("Content-Length", strconv.FormatInt(sp.end-sp.start+1, 10))
			}
		}
		w.WriteHeader(http.StatusPartialContent)
	case resp.info.Size >= 0:
		h.Set("Content-Length", strconv.FormatInt(resp.info.Size, 10))
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusOK)
	}
	if !head {
		_, _ = io.Copy(w, resp.body)
	}
}

// parseContentRange parses "bytes a-b/total".
func parseContentRange(v string) (rangeSpec, bool) {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "bytes"))
	dash := strings.IndexByte(v, '-')
	slash := strings.IndexByte(v, '/')
	if dash < 0 || slash < dash {
		return rangeSpec{}, false
	}
	start, err1 := strconv.ParseInt(strings.TrimSpace(v[:dash]), 10, 64)
	end, err2 := strconv.ParseInt(strings.TrimSpace(v[dash+1:slash]), 10, 64)
	if err1 != nil || err2 != nil || start < 0 || end < start {
		return rangeSpec{}, false
	}
	return rangeSpec{start: start, end: end}, true
}

func setObjectHeaders(h http.Header, d *domain, etag, contentType string, lastModified time.Time, status string, ttl time.Duration) {
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	if etag != "" {
		h.Set("ETag", `"`+etag+`"`)
	}
	if !lastModified.IsZero() {
		h.Set("Last-Modified", lastModified.UTC().Format(http.TimeFormat))
	}
	h.Set("Accept-Ranges", "bytes")
	h.Set("X-Cache", status)
	h.Set("Cache-Control", "public, max-age="+strconv.FormatInt(int64(ttl/time.Second), 10))
	for k, v := range d.ResponseHeaders {
		switch http.CanonicalHeaderKey(k) {
		case "Content-Length", "Transfer-Encoding", "Connection":
			continue
		}
		h.Set(k, v)
	}
	// Cache origin objects internally. Shared HTTP caches must not
	// continue to serve a signed URL after its permission expires.
	if d.UrlAuth.Enabled || len(d.white) > 0 || len(d.black) > 0 {
		h.Set("Cache-Control", "private, no-store")
	}
	h.Set("X-Content-Type-Options", "nosniff")
}

// rewritePlaylist appends auth_key and auth_path to every relative URI
// of a playlist, preserving any query string already present.
func rewritePlaylist(body []byte, authKey, authPath string) []byte {
	extra := url.Values{"auth_key": {authKey}, "auth_path": {authPath}}.Encode()
	return rewriteURIs(body, extra)
}

// hasScheme reports whether a URI is absolute (scheme or protocol
// relative); such URIs are left alone.
func hasScheme(uri string) bool {
	if strings.HasPrefix(uri, "//") {
		return true
	}
	for i := 0; i < len(uri); i++ {
		c := uri[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9', c == '+', c == '-', c == '.':
			if i == 0 {
				return false
			}
		case c == ':':
			return i > 0
		default:
			return false
		}
	}
	return false
}
