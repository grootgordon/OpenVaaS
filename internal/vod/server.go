// Package vod implements OpenVOD, the video on demand service of OpenVaaS:
// media assets, upload, transcode orchestration on top of OpenMPS, playback,
// CDN domain management and multi-tenancy.
package vod

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/docs/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/audit"
	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/httpx"
	"github.com/grootgordon/OpenVaaS/pkg/identity"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/ratelimit"
	"github.com/grootgordon/OpenVaaS/pkg/redisx"
	"github.com/grootgordon/OpenVaaS/pkg/secret"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
	"github.com/grootgordon/OpenVaaS/web/console"
	"github.com/redis/go-redis/v9"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

//go:embed migrations-mysql/*.sql
var mysqlMigrationFS embed.FS

//go:embed console/play.html
var player []byte

// Server is a running VOD instance.
type Server struct {
	cfg     Config
	logger  *slog.Logger
	db      *sql.DB
	identDB *sql.DB // nil when the identity store shares the service database
	stores  *storage.Registry
	box     *secret.Box
	ident   *identity.Store
	store   *Store
	svc     *Service
	mps     *MPSClient
	api     *openapi.Server
	metrics *httpx.Metrics
	http    *http.Server

	redis    redis.UniversalClient
	auditor  *audit.Logger
	auditDB  *audit.SQLSink
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
}

// New builds a server: it opens the database, applies migrations, prepares
// object stores and bootstraps the configured demo tenant.
func New(cfg Config, logger *slog.Logger) (*Server, error) {
	cfg.applyDefaults()
	if logger == nil {
		logger = slog.Default()
	}
	d, err := db.Open(cfg.Database)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	migFS, migDir := migrationFS, "migrations"
	if strings.EqualFold(cfg.Database.Driver, db.DriverMySQL) {
		migFS, migDir = mysqlMigrationFS, "migrations-mysql"
	}
	if err := db.Migrate(ctx, d, migFS, migDir); err != nil {
		d.Close()
		return nil, err
	}
	stores, err := storage.BuildRegistry(cfg.Storage.Stores, cfg.Storage.Default)
	if err != nil {
		d.Close()
		return nil, err
	}
	box, err := secret.NewBox(cfg.Security.MasterKey)
	if err != nil {
		d.Close()
		return nil, err
	}
	if !box.Encrypted() {
		logger.Warn("vod: no master key configured, secrets are stored in plaintext (development only)")
	}
	// The identity store lives in its own database when configured: MPS and
	// VOD share one set of tenants and access keys (DESIGN-PLATFORM.md 4.2).
	identDB := d
	if cfg.Identity.Database.Path != "" || cfg.Identity.Database.DSN != "" {
		identDB, err = db.Open(cfg.Identity.Database)
		if err != nil {
			d.Close()
			return nil, fmt.Errorf("vod: identity database: %w", err)
		}
	}
	ident := identity.NewStore(identDB, box, cfg.Security.RootAccessKeyID, cfg.Security.RootAccessKeySecret)
	if err := ident.Migrate(ctx); err != nil {
		d.Close()
		if identDB != d {
			identDB.Close()
		}
		return nil, err
	}
	metrics := httpx.NewMetrics()
	store := NewStore(d, box)
	mps := NewMPSClient(cfg.MPS, logger)
	svc := NewService(cfg, store, ident, stores, mps, logger, metrics)

	api := openapi.NewServer("VOD", APIVersion, ident)
	api.Logger = logger
	api.Authorize = func(ctx context.Context, principal openapi.Principal, action string) error {
		if principal.Role != openapi.RoleService || cfg.MPS.AccessKeyID == "" {
			return nil
		}
		if principal.AccessKeyID == cfg.MPS.AccessKeyID {
			return openapi.Forbidden("Action %s is unavailable to the VOD service account", action)
		}
		id, err := ident.AccessKeyOwner(ctx, cfg.MPS.AccessKeyID)
		if openapi.IsCode(err, "InvalidAccessKeyId.NotFound") {
			return openapi.Forbidden("VOD cannot verify service account permissions")
		}
		if err != nil {
			return err
		}
		if principal.TenantID == id {
			return openapi.Forbidden("Action %s is unavailable to the VOD service account", action)
		}
		return nil
	}
	api.OnAction = func(action string, status int, dur time.Duration) {
		metrics.Inc("openvaas_api_requests_total", "OpenAPI requests", 1, "service", "vod", "action", action, "status", itoa(status))
		metrics.Observe("openvaas_api_request_duration_seconds", "OpenAPI request duration", dur.Seconds(), "service", "vod", "action", action)
	}
	RegisterActions(api, svc)
	identity.RegisterAdminActions(api, ident, func(ctx context.Context, t *identity.Tenant) error {
		if t.Role != identity.RoleUser {
			return nil
		}
		_, err := svc.Settings(ctx, t.ID)
		return err
	})

	s := &Server{cfg: cfg, logger: logger, db: d, identDB: identDB, stores: stores, box: box, ident: ident, store: store, svc: svc, mps: mps, api: api, metrics: metrics}
	if !cfg.Security.Redis.IsZero() {
		client, err := redisx.Open(cfg.Security.Redis)
		if err != nil {
			_ = s.Close()
			return nil, fmt.Errorf("vod: security redis: %w", err)
		}
		s.redis = client
		api.Nonces = redisx.NewRequiredNonceStore(client, "")
	}
	if cfg.Audit.Enabled {
		s.auditDB = audit.NewSQLSink(d, "vod_")
		s.auditor = audit.NewLogger(s.auditDB, 4096, cfg.Audit.FlushInterval, 200, logger)
		api.Audit = s.auditor.Record
		audit.RegisterActions(api, s.auditDB)
	}
	if cfg.RateLimit.Enabled {
		var limiter ratelimit.Limiter = ratelimit.NewMemory()
		if s.redis != nil {
			limiter = ratelimit.NewRedis(s.redis, "openvaas:vod:ratelimit:")
		}
		gate := ratelimit.Gate{Limiter: limiter, User: cfg.RateLimit.User, Service: cfg.RateLimit.Service, Actions: cfg.RateLimit.Actions,
			OnError: func(error) {
				metrics.Inc("openvaas_vod_ratelimit_errors_total", "Rate limiter failures (calls were allowed)", 1)
			}}
		api.RateLimit = func(ctx context.Context, r *openapi.Request) (time.Duration, bool) {
			return gate.Allow(ctx, r.TenantID(), r.Principal.AccessKeyID, r.Principal.Role, r.Action)
		}
	}
	if err := s.bootstrap(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}

	mux := http.NewServeMux()
	mux.Handle("/metrics", metrics.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if s.redis != nil && redisx.Ping(r.Context(), s.redis) != nil {
			http.Error(w, "shared request state unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := d.PingContext(r.Context()); err != nil || (identDB != d && identDB.PingContext(r.Context()) != nil) {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"vod"}`))
	})
	mux.HandleFunc("/api/playinfo", s.handlePlayInfo)
	mux.HandleFunc("PUT /upload/{kind}/{id}", s.handleUpload)
	mux.HandleFunc("POST /upload/{kind}/{id}", s.handleUpload)
	mux.HandleFunc("POST /upload/{kind}/{id}/complete", s.handleUpload)
	mux.HandleFunc("/internal/mps/callback", s.handleMPSCallback)
	mux.HandleFunc("/internal/edge/domains", s.handleEdgeDomains)
	mux.HandleFunc("/internal/edge/tasks", s.handleEdgeTasks)
	mux.HandleFunc("/internal/edge/tasks/ack", s.handleEdgeAck)
	mux.HandleFunc("/internal/edge/usage", s.handleEdgeUsage)
	console.Mount(mux, api)
	mux.HandleFunc("GET /play", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self' http: https:; img-src http: https:; media-src blob: http: https:; worker-src blob:; base-uri 'none'; object-src 'none'")
		_, _ = w.Write(player)
	})
	api.Mount(mux, specs.VOD, specs.Identity)
	s.http = &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           httpx.Chain(mux, httpx.RequestID(), httpx.Recover(logger), httpx.CORS("*"), httpx.HTTPMetrics(metrics, "vod")),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       0, // uploads may take a long time
		WriteTimeout:      0,
		IdleTimeout:       120 * time.Second,
	}
	return s, nil
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	return string(b)
}

// bootstrap creates the configured demo tenant and provisions it. It is
// idempotent and safe against MPS (or another VOD process) bootstrapping the
// same shared identity database concurrently. A failure to provision (for
// example because MPS is not up yet) is not fatal: the tenant is provisioned
// lazily on its first request.
func (s *Server) bootstrap(ctx context.Context) error {
	demo := s.cfg.Bootstrap.DemoTenant
	if !demo.Enabled || demo.AccessKeyID == "" || demo.AccessKeySecret == "" {
		return nil
	}
	t, err := s.ident.EnsureTenant(ctx, demo.Name, identity.RoleUser, demo.ID)
	if err != nil {
		return err
	}
	if err := s.ident.EnsureAccessKey(ctx, t.ID, demo.AccessKeyID, demo.AccessKeySecret); err != nil {
		return err
	}
	if _, err := s.svc.Settings(ctx, t.ID); err != nil {
		s.logger.Warn("vod: demo tenant provisioning deferred", "error", err)
		return nil
	}
	s.logger.Info("vod: demo tenant ready", "user_id", t.ID)
	return nil
}

// Handler exposes the HTTP handler (used by tests and the all-in-one binary).
func (s *Server) Handler() http.Handler { return s.http.Handler }

// Service returns the business logic layer.
func (s *Server) Service() *Service { return s.svc }

// Store returns the persistence layer.
func (s *Server) Store() *Store { return s.store }

// Addr returns the configured listen address.
func (s *Server) Addr() string { return strings.TrimSpace(s.cfg.Server.Listen) }

// StartBackground launches the callback sender, MPS reconciliation, usage
// roll-up and URL pull workers.
func (s *Server) StartBackground(ctx context.Context) {
	bgCtx, cancel := context.WithCancel(ctx)
	s.bgCancel = cancel
	loop := func(interval time.Duration, name string, fn func(context.Context) error) {
		s.bgWG.Add(1)
		go func() {
			defer s.bgWG.Done()
			t := time.NewTicker(interval)
			defer t.Stop()
			for {
				select {
				case <-bgCtx.Done():
					return
				case <-t.C:
					if err := fn(bgCtx); err != nil && bgCtx.Err() == nil {
						s.logger.Error("vod: background task failed", "task", name, "error", err)
					}
				}
			}
		}()
	}
	if s.auditor != nil {
		s.auditor.Start(bgCtx)
		loop(time.Hour, "audit retention", func(ctx context.Context) error {
			_, err := s.auditDB.DeleteBefore(ctx, time.Now().Add(-s.cfg.Audit.Retention))
			return err
		})
	}
	loop(time.Minute, "upload part cleanup", s.svc.collectUploadParts)
	loop(s.cfg.Worker.CallbackInterval, "callbacks", s.svc.DeliverCallbacks)
	loop(3*time.Second, "post-upload", func(ctx context.Context) error { return s.svc.dispatchIngest(ctx, "") })
	loop(s.cfg.Worker.ReconcileInterval, "reconcile", s.svc.Reconcile)
	loop(s.cfg.Worker.UsageInterval, "usage", s.svc.RollUpUsage)
	for i := 0; i < s.cfg.Worker.URLUploadConcurrency; i++ {
		loop(2*time.Second, "url-upload", s.svc.ProcessURLUploads)
	}
}

// StopBackground stops background loops and waits for them.
func (s *Server) StopBackground() {
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.bgWG.Wait()
	if s.auditor != nil {
		s.auditor.Wait()
	}
}

// Run starts background processing and serves HTTP until the context is
// canceled.
func (s *Server) Run(ctx context.Context) error {
	s.StartBackground(ctx)
	ln, err := net.Listen("tcp", s.cfg.Server.Listen)
	if err != nil {
		s.StopBackground()
		return err
	}
	s.logger.Info("vod: listening", "addr", ln.Addr().String())
	errCh := make(chan error, 1)
	go func() {
		err := s.http.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()
	select {
	case <-ctx.Done():
	case err = <-errCh:
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = s.http.Shutdown(shutCtx)
	s.StopBackground()
	return err
}

// Close releases the service databases and network clients.
func (s *Server) Close() error {
	s.StopBackground()
	if s.redis != nil {
		_ = s.redis.Close()
	}
	if s.svc != nil {
		s.svc.outbound.CloseIdleConnections()
	}
	if s.identDB != s.db {
		s.identDB.Close()
	}
	return s.db.Close()
}
