// Package mps implements OpenMPS, the media processing service of OpenVaaS:
// an independent media processing control plane (templates, jobs, pipelines,
// workflows) and its FFmpeg workers.
package mps

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/httpx"
	"github.com/grootgordon/OpenVaaS/pkg/identity"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/secret"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
	"github.com/grootgordon/OpenVaaS/pkg/webhook"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

//go:embed migrations-mysql/*.sql
var mysqlMigrationFS embed.FS

// Config is the MPS service configuration.
type Config struct {
	Server struct {
		Listen string `yaml:"listen"`
	} `yaml:"server"`
	Database db.Config `yaml:"database"`
	// Identity points at the shared identity database (tenants and access
	// keys). When unset, the service database is used. Point MPS and VOD at
	// the same identity database so one business party gets one set of
	// credentials for both (DESIGN-PLATFORM.md 4.2).
	Identity struct {
		Database db.Config `yaml:"database"`
	} `yaml:"identity"`
	Storage struct {
		Default string                         `yaml:"default"`
		Stores  map[string]storage.StoreConfig `yaml:"stores"`
	} `yaml:"storage"`
	FFmpeg struct {
		Binary      string `yaml:"binary"`
		ProbeBinary string `yaml:"probe_binary"`
		WorkDir     string `yaml:"work_dir"`
	} `yaml:"ffmpeg"`
	Security struct {
		MasterKey           string `yaml:"master_key"`
		RootAccessKeyID     string `yaml:"root_access_key_id"`
		RootAccessKeySecret string `yaml:"root_access_key_secret"`
	} `yaml:"security"`
	Bootstrap struct {
		// Disabled skips the service account and demo tenant bootstrap.
		// Dedicated worker processes set this: they must not bootstrap
		// (DESIGN-PLATFORM.md 4.2).
		Disabled       bool `yaml:"disabled"`
		ServiceAccount struct {
			ID              int64  `yaml:"id"`
			Name            string `yaml:"name"`
			AccessKeyID     string `yaml:"access_key_id"`
			AccessKeySecret string `yaml:"access_key_secret"`
		} `yaml:"service_account"`
		DemoTenant struct {
			Enabled         bool   `yaml:"enabled"`
			ID              int64  `yaml:"id"`
			Name            string `yaml:"name"`
			AccessKeyID     string `yaml:"access_key_id"`
			AccessKeySecret string `yaml:"access_key_secret"`
		} `yaml:"demo_tenant"`
	} `yaml:"bootstrap"`
	Worker struct {
		Enabled       bool          `yaml:"enabled"`
		ID            string        `yaml:"id"`
		Concurrency   int           `yaml:"concurrency"`
		PollInterval  time.Duration `yaml:"poll_interval"`
		LeaseDuration time.Duration `yaml:"lease_duration"`
		MaxAttempts   int           `yaml:"max_attempts"`
	} `yaml:"worker"`
	Callback struct {
		Timeout     time.Duration `yaml:"timeout"`
		MaxAttempts int           `yaml:"max_attempts"`
		Interval    time.Duration `yaml:"interval"`
	} `yaml:"callback"`
}

// DefaultConfig returns a configuration that runs on a single machine with
// the local filesystem store.
func DefaultConfig(dataDir string) Config {
	var c Config
	c.Server.Listen = ":8090"
	c.Database.Path = filepath.Join(dataDir, "mps.db")
	c.Storage.Default = "local"
	c.Storage.Stores = map[string]storage.StoreConfig{
		"local": {Type: "fs", Root: filepath.Join(dataDir, "objects")},
	}
	c.FFmpeg.Binary = "ffmpeg"
	c.FFmpeg.ProbeBinary = "ffprobe"
	c.FFmpeg.WorkDir = filepath.Join(dataDir, "work")
	c.Security.RootAccessKeyID = "openvaas-root"
	c.Security.RootAccessKeySecret = "openvaas-root-secret"
	c.Bootstrap.ServiceAccount.ID = 2
	c.Bootstrap.ServiceAccount.Name = "vod-service"
	c.Bootstrap.ServiceAccount.AccessKeyID = "openmps-service"
	c.Bootstrap.ServiceAccount.AccessKeySecret = "openmps-service-secret"
	c.Bootstrap.DemoTenant.Enabled = true
	c.Bootstrap.DemoTenant.ID = 1001
	c.Bootstrap.DemoTenant.Name = "demo"
	c.Bootstrap.DemoTenant.AccessKeyID = "openvaas-demo"
	c.Bootstrap.DemoTenant.AccessKeySecret = "openvaas-demo-secret"
	c.Worker.Enabled = true
	c.Worker.ID = "worker-1"
	c.Worker.Concurrency = 2
	c.Worker.PollInterval = 500 * time.Millisecond
	c.Worker.LeaseDuration = 30 * time.Second
	c.Worker.MaxAttempts = 3
	c.Callback.Timeout = 10 * time.Second
	c.Callback.MaxAttempts = 5
	c.Callback.Interval = time.Second
	return c
}

func (c *Config) applyDefaults() {
	if c.Server.Listen == "" {
		c.Server.Listen = ":8090"
	}
	if c.FFmpeg.Binary == "" {
		c.FFmpeg.Binary = "ffmpeg"
	}
	if c.FFmpeg.ProbeBinary == "" {
		c.FFmpeg.ProbeBinary = "ffprobe"
	}
	if c.FFmpeg.WorkDir == "" {
		c.FFmpeg.WorkDir = "./data/mps/work"
	}
	if c.Worker.ID == "" {
		host, _ := os.Hostname()
		c.Worker.ID = fmt.Sprintf("worker-%s-%d", host, os.Getpid())
	}
	if c.Worker.Concurrency <= 0 {
		c.Worker.Concurrency = 2
	}
	if c.Worker.PollInterval <= 0 {
		c.Worker.PollInterval = time.Second
	}
	if c.Worker.LeaseDuration <= 0 {
		c.Worker.LeaseDuration = 30 * time.Second
	}
	if c.Worker.MaxAttempts <= 0 {
		c.Worker.MaxAttempts = 3
	}
	if c.Callback.Timeout <= 0 {
		c.Callback.Timeout = 10 * time.Second
	}
	if c.Callback.MaxAttempts <= 0 {
		c.Callback.MaxAttempts = 5
	}
	if c.Callback.Interval <= 0 {
		c.Callback.Interval = time.Second
	}
	if c.Storage.Stores == nil {
		c.Storage.Stores = map[string]storage.StoreConfig{}
	}
	if len(c.Storage.Stores) == 0 {
		c.Storage.Stores["local"] = storage.StoreConfig{Type: "fs", Root: "./data/mps/objects"}
		c.Storage.Default = "local"
	}
	if c.Storage.Default == "" {
		for name := range c.Storage.Stores {
			c.Storage.Default = name
			break
		}
	}
}

// Server is a running MPS instance (API, scheduler, optional worker).
type Server struct {
	cfg      Config
	logger   *slog.Logger
	db       *sql.DB
	identDB  *sql.DB // nil when the identity store shares the service database
	stores   *storage.Registry
	box      *secret.Box
	ident    *identity.Store
	store    *Store
	svc      *Service
	api      *openapi.Server
	metrics  *httpx.Metrics
	worker   *Worker
	notifier *Notifier
	wf       *WorkflowRunner
	http     *http.Server

	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
}

// New builds a server: it opens the database, applies migrations, prepares
// object stores and bootstraps the configured identities.
func New(cfg Config, logger *slog.Logger) (*Server, error) {
	cfg.applyDefaults()
	if logger == nil {
		logger = slog.Default()
	}
	d, err := db.Open(cfg.Database)
	if err != nil {
		return nil, fmt.Errorf("mps: open database: %w", err)
	}
	ctx := context.Background()
	migFS, migDir := migrationFS, "migrations"
	if strings.EqualFold(cfg.Database.Driver, db.DriverMySQL) {
		migFS, migDir = mysqlMigrationFS, "migrations-mysql"
	}
	if err := db.Migrate(ctx, d, migFS, migDir); err != nil {
		d.Close()
		return nil, fmt.Errorf("mps: migrate: %w", err)
	}
	stores, err := storage.BuildRegistry(cfg.Storage.Stores, cfg.Storage.Default)
	if err != nil {
		d.Close()
		return nil, fmt.Errorf("mps: storage: %w", err)
	}
	box, err := secret.NewBox(cfg.Security.MasterKey)
	if err != nil {
		d.Close()
		return nil, fmt.Errorf("mps: security: %w", err)
	}
	if !box.Encrypted() {
		logger.Warn("mps: no master key configured, secrets are stored in plaintext (development only)")
	}
	// The identity store lives in its own database when configured, so MPS
	// and VOD (and their workers) can share one set of tenants and keys.
	identDB := d
	if cfg.Identity.Database.Path != "" || cfg.Identity.Database.DSN != "" {
		identDB, err = db.Open(cfg.Identity.Database)
		if err != nil {
			d.Close()
			return nil, fmt.Errorf("mps: identity database: %w", err)
		}
	}
	ident := identity.NewStore(identDB, box, cfg.Security.RootAccessKeyID, cfg.Security.RootAccessKeySecret)
	if err := ident.Migrate(ctx); err != nil {
		d.Close()
		if identDB != d {
			identDB.Close()
		}
		return nil, fmt.Errorf("mps: identity: %w", err)
	}
	store := NewStore(d)
	svc := NewService(store, stores, box, logger)
	metrics := httpx.NewMetrics()

	api := openapi.NewServer("MPS", APIVersion, ident)
	api.Logger = logger
	api.OnAction = func(action string, status int, dur time.Duration) {
		metrics.Inc("openvaas_api_requests_total", "OpenAPI requests", 1, "service", "mps", "action", action, "status", fmt.Sprint(status))
		metrics.Observe("openvaas_api_request_duration_seconds", "OpenAPI request duration", dur.Seconds(), "service", "mps", "action", action)
	}
	RegisterActions(api, svc)
	identity.RegisterAdminActions(api, ident, nil)

	runner := ffmpeg.NewRunner(cfg.FFmpeg.Binary, cfg.FFmpeg.ProbeBinary, cfg.FFmpeg.WorkDir)
	runner.Logger = logger
	if err := runner.Available(); err != nil {
		logger.Warn("mps: ffmpeg is not available, jobs will fail until it is installed", "error", err)
	}

	s := &Server{
		cfg: cfg, logger: logger, db: d, identDB: identDB, stores: stores, box: box, ident: ident, store: store, svc: svc,
		api: api, metrics: metrics,
		worker: NewWorker(WorkerConfig{
			ID: cfg.Worker.ID, WorkDir: cfg.FFmpeg.WorkDir, Concurrency: cfg.Worker.Concurrency,
			PollInterval: cfg.Worker.PollInterval, LeaseDuration: cfg.Worker.LeaseDuration, MaxAttempts: cfg.Worker.MaxAttempts,
		}, store, svc, stores, runner, logger, metrics),
		notifier: NewNotifier(store, box, webhook.NewSender(cfg.Callback.Timeout), cfg.Callback.Interval, cfg.Callback.MaxAttempts, logger),
		wf:       NewWorkflowRunner(cfg.Worker.ID+"/workflow", store, svc, 500*time.Millisecond, 15*time.Second, logger),
	}
	if err := s.bootstrap(ctx); err != nil {
		d.Close()
		return nil, err
	}

	mux := http.NewServeMux()
	mux.Handle("/metrics", metrics.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := d.PingContext(r.Context()); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"mps"}`))
	})
	mux.HandleFunc("/api/actions", func(w http.ResponseWriter, r *http.Request) {
		type actionInfo struct {
			Name    string `json:"Name"`
			Version string `json:"Version"`
			Auth    string `json:"Auth"`
			Doc     string `json:"Doc"`
		}
		var out []actionInfo
		for _, a := range api.Actions() {
			out = append(out, actionInfo{Name: a.Name, Version: a.Version, Auth: a.Auth.String(), Doc: a.Doc})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"Service": "MPS", "Version": APIVersion, "Actions": out})
	})
	mux.Handle("/", exactRoot(api))
	s.http = &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           httpx.Chain(mux, httpx.RequestID(), httpx.Recover(logger), httpx.HTTPMetrics(metrics, "mps")),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return s, nil
}

// exactRoot restricts the RPC endpoint to "/" so that unknown paths 404.
func exactRoot(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "" {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// bootstrap creates the configured service account and demo tenant. It is
// idempotent and safe to run concurrently from several processes sharing the
// identity database (EnsureTenant and EnsureAccessKey converge instead of
// failing on conflicts). Dedicated workers skip it entirely.
func (s *Server) bootstrap(ctx context.Context) error {
	if s.cfg.Bootstrap.Disabled {
		return nil
	}
	sa := s.cfg.Bootstrap.ServiceAccount
	if sa.AccessKeyID != "" && sa.AccessKeySecret != "" {
		saID := sa.ID
		if saID == 0 {
			saID = 2 // reserved: root is 1, the service account is 2
		}
		t, err := s.ident.EnsureTenant(ctx, sa.Name, identity.RoleService, saID)
		if err != nil {
			return err
		}
		if err := s.ident.EnsureAccessKey(ctx, t.ID, sa.AccessKeyID, sa.AccessKeySecret); err != nil {
			return err
		}
		s.logger.Info("mps: service account ready", "name", t.Name, "user_id", t.ID, "access_key_id", sa.AccessKeyID)
	}
	demo := s.cfg.Bootstrap.DemoTenant
	if demo.Enabled && demo.AccessKeyID != "" && demo.AccessKeySecret != "" {
		t, err := s.ident.EnsureTenant(ctx, demo.Name, identity.RoleUser, demo.ID)
		if err != nil {
			return err
		}
		if err := s.ident.EnsureAccessKey(ctx, t.ID, demo.AccessKeyID, demo.AccessKeySecret); err != nil {
			return err
		}
		bucket := fmt.Sprintf("mps-%d", t.ID)
		if _, err := s.store.GetBucket(ctx, bucket); err != nil {
			var apiErr *openapi.Error
			if !errors.As(err, &apiErr) || apiErr.Code != "InvalidBucket.NotFound" {
				return err
			}
			if _, err := s.svc.CreateBucket(ctx, t.ID, false, bucket, ""); err != nil {
				// Another process may have registered the bucket first.
				if !openapi.IsCode(err, "EntityAlreadyExists.Bucket") {
					return err
				}
			}
		}
		s.logger.Info("mps: demo tenant ready", "name", t.Name, "user_id", t.ID, "access_key_id", demo.AccessKeyID, "bucket", bucket)
	}
	return nil
}

// Handler exposes the HTTP handler (used by tests and the all-in-one binary).
func (s *Server) Handler() http.Handler { return s.http.Handler }

// Store returns the persistence layer.
func (s *Server) Store() *Store { return s.store }

// Service returns the business logic layer.
func (s *Server) Service() *Service { return s.svc }

// StartBackground launches the worker, notifier, workflow runner and lease
// reaper. The returned function stops them and waits for in-flight work.
func (s *Server) StartBackground(ctx context.Context) {
	bgCtx, cancel := context.WithCancel(ctx)
	s.bgCancel = cancel
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		s.notifier.Run(bgCtx)
	}()
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		s.wf.Run(bgCtx)
	}()
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		s.reapLoop(bgCtx)
	}()
	if s.cfg.Worker.Enabled {
		s.bgWG.Add(1)
		go func() {
			defer s.bgWG.Done()
			if err := s.worker.Run(bgCtx); err != nil {
				s.logger.Error("mps: worker stopped", "error", err)
			}
		}()
	}
}

func (s *Server) reapLoop(ctx context.Context) {
	interval := s.cfg.Worker.LeaseDuration
	if interval > 10*time.Second {
		interval = 10 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			requeued, failed, canceled, err := s.store.ReapExpiredLeases(ctx, s.cfg.Worker.MaxAttempts)
			if err != nil {
				if ctx.Err() == nil {
					s.logger.Error("mps: lease reaper failed", "error", err)
				}
				continue
			}
			if requeued+failed+canceled > 0 {
				s.logger.Warn("mps: recovered jobs with expired leases", "requeued", requeued, "failed", failed, "canceled", canceled)
			}
		}
	}
}

// StartWorkerOnly runs just the transcode worker. Dedicated worker
// processes use this so that only one instance runs the control loops
// (notifier, workflow runner, lease reaper).
func (s *Server) StartWorkerOnly(ctx context.Context) {
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		if err := s.worker.Run(ctx); err != nil {
			s.logger.Error("mps: worker stopped", "error", err)
		}
	}()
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
	s.logger.Info("mps: listening", "addr", ln.Addr().String())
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
	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = s.http.Shutdown(shutCtx)
	s.StopBackground()
	if err != nil {
		return err
	}
	return nil
}

// StopBackground stops background loops and waits for them.
func (s *Server) StopBackground() {
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.bgWG.Wait()
}

// Close releases the databases.
func (s *Server) Close() error {
	s.StopBackground()
	if s.identDB != s.db {
		s.identDB.Close()
	}
	return s.db.Close()
}

// Addr returns the configured listen address.
func (s *Server) Addr() string { return strings.TrimSpace(s.cfg.Server.Listen) }
