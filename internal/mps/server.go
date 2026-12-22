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

	"github.com/grootgordon/OpenVaaS/pkg/audit"
	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/ffmpeg"
	"github.com/grootgordon/OpenVaaS/pkg/httpx"
	"github.com/grootgordon/OpenVaaS/pkg/identity"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/ratelimit"
	"github.com/grootgordon/OpenVaaS/pkg/redisx"
	"github.com/grootgordon/OpenVaaS/pkg/secret"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
	"github.com/grootgordon/OpenVaaS/pkg/webhook"
	"github.com/grootgordon/OpenVaaS/web/console"
	"github.com/redis/go-redis/v9"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

//go:embed migrations-mysql/*.sql
var mysqlMigrationFS embed.FS

// Dispatch modes.
const (
	// DispatchModeDB: workers poll the database for the next runnable job.
	// The all-in-one process and single machine development use it so they
	// need no external dependency.
	DispatchModeDB = "db"
	// DispatchModeQueue: the dispatcher puts job ids into per capability
	// class Redis queues and workers claim them by id.
	DispatchModeQueue = "queue"
)

// Roles a process can take. The API role may run in several replicas; every
// other role must run in exactly one process per deployment.
const (
	RoleAPI        = "api"
	RoleDispatcher = "dispatcher"
	RoleReaper     = "reaper"
	RoleNotifier   = "notifier"
	RoleWorkflow   = "workflow"
)

var allRoles = []string{RoleAPI, RoleDispatcher, RoleReaper, RoleNotifier, RoleWorkflow}

// HasRole reports whether the process runs the given role. An empty Roles
// list means every role (the single process default).
func (c *Config) HasRole(role string) bool {
	if len(c.Roles) == 0 {
		return true
	}
	for _, r := range c.Roles {
		if strings.EqualFold(strings.TrimSpace(r), role) {
			return true
		}
	}
	return false
}

// validateRoles rejects unknown role names so a typo cannot silently turn a
// background loop off.
func (c *Config) validateRoles() error {
	for _, r := range c.Roles {
		name := strings.ToLower(strings.TrimSpace(r))
		known := false
		for _, k := range allRoles {
			if name == k {
				known = true
				break
			}
		}
		if !known {
			return fmt.Errorf("mps: unknown role %q (known: %s)", r, strings.Join(allRoles, ", "))
		}
	}
	return nil
}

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
		// EndpointAllowlist lists the S3 compatible endpoints tenants may
		// register their own buckets on, with the addressing settings of
		// each. Empty means no own bucket can be registered.
		EndpointAllowlist []EndpointPolicy `yaml:"endpoint_allowlist"`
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
	// Roles selects what this process does. The API can run in several
	// replicas, while the background loops (dispatcher, lease reaper,
	// notifier, workflow runner) must run in exactly one process
	// (DESIGN-PLATFORM.md 7.4). Empty means every role.
	Roles []string `yaml:"roles"`
	// Dispatch configures how jobs reach workers (section 7.4).
	Dispatch struct {
		// Mode is db (database polling, zero dependency) or queue (Redis).
		Mode string `yaml:"mode"`
		// Redis is the queue backend; required in queue mode. The
		// configuration file only carries environment variable names.
		Redis redisx.Config `yaml:"redis"`
		// QueuePrefix is prepended to the capability class to form the
		// Redis key of a queue.
		QueuePrefix string `yaml:"queue_prefix"`
		// NoncePrefix and RateLimitPrefix are the Redis key prefixes of
		// the replay nonce store and the rate limiter (queue mode).
		NoncePrefix     string `yaml:"nonce_prefix"`
		RateLimitPrefix string `yaml:"ratelimit_prefix"`
		// Interval is the dispatch round length.
		Interval time.Duration `yaml:"interval"`
		// ReconcileInterval is how often stale ids are re-enqueued.
		ReconcileInterval time.Duration `yaml:"reconcile_interval"`
		// ReconcileAfter is how long a waiting job may go without being
		// enqueued before the reconciliation picks it up.
		ReconcileAfter time.Duration `yaml:"reconcile_after"`
		// WorkerStaleAfter is how long a worker may skip a heartbeat
		// before it counts as offline.
		WorkerStaleAfter time.Duration `yaml:"worker_stale_after"`
		// MinQueueLength is the floor of a capability class's queue
		// length; QueueFactor multiplies the healthy workers' total
		// concurrency to get the cap.
		MinQueueLength int `yaml:"min_queue_length"`
		QueueFactor    int `yaml:"queue_factor"`
	} `yaml:"dispatch"`
	Worker struct {
		Enabled       bool          `yaml:"enabled"`
		ID            string        `yaml:"id"`
		Concurrency   int           `yaml:"concurrency"`
		PollInterval  time.Duration `yaml:"poll_interval"`
		LeaseDuration time.Duration `yaml:"lease_duration"`
		MaxAttempts   int           `yaml:"max_attempts"`
		// Capability maps container labels to the worker's capability class.
		Capability CapabilityConfig `yaml:"capability"`
		// FallbackPollInterval is the database polling interval while the
		// queue is unreachable.
		FallbackPollInterval time.Duration `yaml:"fallback_poll_interval"`
		// HeartbeatInterval is how often the worker refreshes its registry
		// row.
		HeartbeatInterval time.Duration `yaml:"heartbeat_interval"`
		// JobTimeout bounds one attempt; a hung job is stopped and fails
		// with JobTimeout. Zero disables the timeout.
		JobTimeout time.Duration `yaml:"job_timeout"`
		// Listen is the address of the worker's own HTTP server (metrics
		// and health). Only dedicated worker processes use it; a control
		// plane with an embedded worker serves them on its own port.
		Listen  string `yaml:"listen"`
		Version string `yaml:"version"`
	} `yaml:"worker"`
	Callback struct {
		Timeout     time.Duration `yaml:"timeout"`
		MaxAttempts int           `yaml:"max_attempts"`
		Interval    time.Duration `yaml:"interval"`
	} `yaml:"callback"`
	// RateLimit limits calls per tenant and action (section 4.2). The
	// limiter is shared through Redis in queue mode and in-process
	// otherwise.
	RateLimit struct {
		Enabled bool                       `yaml:"enabled"`
		User    ratelimit.Limit            `yaml:"user"`    // per tenant and action
		Service ratelimit.Limit            `yaml:"service"` // per service account and action
		Actions map[string]ratelimit.Limit `yaml:"actions"` // per action overrides of the user limit
	} `yaml:"ratelimit"`
	// Audit records every API call (section 4.2).
	Audit struct {
		Enabled       bool          `yaml:"enabled"`
		Retention     time.Duration `yaml:"retention"`
		Buffer        int           `yaml:"buffer"`
		FlushInterval time.Duration `yaml:"flush_interval"`
	} `yaml:"audit"`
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
	c.Worker.JobTimeout = 6 * time.Hour
	c.Worker.Listen = ":8091"
	c.Dispatch.Mode = DispatchModeDB
	c.Callback.Timeout = 10 * time.Second
	c.Callback.MaxAttempts = 5
	c.Callback.Interval = time.Second
	c.RateLimit.Enabled = true
	c.RateLimit.User = ratelimit.Limit{QPS: 50, Burst: 100}
	c.RateLimit.Service = ratelimit.Limit{QPS: 200, Burst: 400}
	c.Audit.Enabled = true
	c.Audit.Retention = 30 * 24 * time.Hour
	c.Audit.Buffer = 4096
	c.Audit.FlushInterval = time.Second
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
	if c.Dispatch.Mode == "" {
		c.Dispatch.Mode = DispatchModeDB
	}
	c.Worker.Capability.applyDefaults()
	if c.RateLimit.User.QPS <= 0 {
		c.RateLimit.User = ratelimit.Limit{QPS: 50, Burst: 100}
	}
	if c.RateLimit.Service.QPS <= 0 {
		c.RateLimit.Service = ratelimit.Limit{QPS: 200, Burst: 400}
	}
	if c.Audit.Retention <= 0 {
		c.Audit.Retention = 30 * 24 * time.Hour
	}
	if c.Audit.Buffer <= 0 {
		c.Audit.Buffer = 4096
	}
	if c.Audit.FlushInterval <= 0 {
		c.Audit.FlushInterval = time.Second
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
	cfg          Config
	logger       *slog.Logger
	db           *sql.DB
	identDB      *sql.DB // nil when the identity store shares the service database
	stores       *storage.Registry
	box          *secret.Box
	ident        *identity.Store
	store        *Store
	svc          *Service
	api          *openapi.Server
	metrics      *httpx.Metrics
	worker       *Worker
	notifier     *Notifier
	wf           *WorkflowRunner
	queue        JobQueue
	dispatch     *Dispatcher
	auditor      *audit.Logger
	auditDB      *audit.SQLSink
	http         *http.Server
	vodServiceID int64

	workerHTTP     *http.Server
	workerHTTPAddr string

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
	if err := cfg.validateRoles(); err != nil {
		return nil, err
	}
	switch strings.ToLower(cfg.Dispatch.Mode) {
	case DispatchModeDB:
	case DispatchModeQueue:
		if cfg.Dispatch.Redis.IsZero() {
			return nil, fmt.Errorf("mps: dispatch.mode=queue needs dispatch.redis.addr")
		}
	default:
		return nil, fmt.Errorf("mps: unknown dispatch.mode %q (want %s or %s)", cfg.Dispatch.Mode, DispatchModeDB, DispatchModeQueue)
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
	svc.EndpointAllowlist = cfg.Storage.EndpointAllowlist
	metrics := httpx.NewMetrics()
	// Long jobs: buckets up to eight hours, so transcode durations do not
	// all land in the overflow bucket.
	longBuckets := []float64{0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600, 1800, 3600, 7200, 14400, 28800}
	metrics.Histogram("openvaas_mps_job_duration_seconds", "MPS job processing duration", longBuckets)
	metrics.Histogram("openvaas_mps_job_phase_seconds", "Duration of one phase of a job", longBuckets)
	metrics.Histogram("openvaas_mps_dispatch_latency_seconds", "Seconds from submission to the queue", longBuckets)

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

	// Queue dispatch: one Redis client per process, shared by the
	// dispatcher (control plane), the workers it may embed, the nonce
	// store and the rate limiter.
	var queue JobQueue
	var redisClient redis.UniversalClient
	if strings.EqualFold(cfg.Dispatch.Mode, DispatchModeQueue) {
		client, err := redisx.Open(cfg.Dispatch.Redis)
		if err != nil {
			d.Close()
			if identDB != d {
				identDB.Close()
			}
			return nil, fmt.Errorf("mps: dispatch: %w", err)
		}
		redisClient = client
		queue = NewRedisJobQueue(client, cfg.Dispatch.QueuePrefix)
		api.Nonces = redisx.NewNonceStore(client, cfg.Dispatch.NoncePrefix)
	}
	if cfg.RateLimit.Enabled {
		var limiter ratelimit.Limiter = ratelimit.NewMemory()
		if redisClient != nil {
			limiter = ratelimit.NewRedis(redisClient, cfg.Dispatch.RateLimitPrefix)
		}
		gate := &ratelimit.Gate{
			Limiter: limiter, User: cfg.RateLimit.User, Service: cfg.RateLimit.Service, Actions: cfg.RateLimit.Actions,
			OnError: func(err error) {
				logger.Warn("mps: rate limiter unavailable, allowing calls", "error", err)
				metrics.Inc("openvaas_mps_ratelimit_errors_total", "Rate limiter failures (calls were allowed)", 1)
			},
		}
		api.RateLimit = func(ctx context.Context, req *openapi.Request) (time.Duration, bool) {
			return gate.Allow(ctx, req.TenantID(), req.Principal.AccessKeyID, req.Principal.Role, req.Action)
		}
	}
	var auditor *audit.Logger
	var auditDB *audit.SQLSink
	if cfg.Audit.Enabled {
		auditDB = audit.NewSQLSink(d, "mps_")
		auditor = audit.NewLogger(auditDB, cfg.Audit.Buffer, cfg.Audit.FlushInterval, 200, logger)
		api.Audit = auditor.Record
		audit.RegisterActions(api, auditDB)
	}

	s := &Server{
		cfg: cfg, logger: logger, db: d, identDB: identDB, stores: stores, box: box, ident: ident, store: store, svc: svc,
		api: api, metrics: metrics, queue: queue, auditor: auditor, auditDB: auditDB,
		worker: NewWorker(WorkerConfig{
			ID: cfg.Worker.ID, WorkDir: cfg.FFmpeg.WorkDir, Concurrency: cfg.Worker.Concurrency,
			PollInterval: cfg.Worker.PollInterval, LeaseDuration: cfg.Worker.LeaseDuration, MaxAttempts: cfg.Worker.MaxAttempts,
			Capability: cfg.Worker.Capability, Queue: queue, FallbackPoll: cfg.Worker.FallbackPollInterval,
			HeartbeatInterval: cfg.Worker.HeartbeatInterval, Version: cfg.Worker.Version, JobTimeout: cfg.Worker.JobTimeout,
		}, store, svc, stores, runner, logger, metrics),
		notifier: NewNotifier(store, box, webhook.NewSender(cfg.Callback.Timeout), cfg.Callback.Interval, cfg.Callback.MaxAttempts, logger),
		wf:       NewWorkflowRunner(cfg.Worker.ID+"/workflow", store, svc, 500*time.Millisecond, 15*time.Second, logger),
	}
	if !ValidCapabilityClass(s.worker.CapabilityClass()) {
		d.Close()
		if identDB != d {
			identDB.Close()
		}
		if queue != nil {
			queue.Close()
		}
		return nil, fmt.Errorf("mps: worker capability class %q is not a valid class name", s.worker.CapabilityClass())
	}
	if queue != nil {
		s.dispatch = NewDispatcher(store, queue, DispatcherConfig{
			Interval:          cfg.Dispatch.Interval,
			ReconcileInterval: cfg.Dispatch.ReconcileInterval,
			ReconcileAfter:    cfg.Dispatch.ReconcileAfter,
			WorkerStaleAfter:  cfg.Dispatch.WorkerStaleAfter,
			MinQueueLength:    cfg.Dispatch.MinQueueLength,
			QueueFactor:       cfg.Dispatch.QueueFactor,
		}, logger, metrics)
	}
	if err := s.bootstrap(ctx); err != nil {
		d.Close()
		if identDB != d {
			identDB.Close()
		}
		if queue != nil {
			queue.Close()
		}
		return nil, err
	}
	api.Authorize = s.authorize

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
	// A process without the api role still serves health and metrics, but
	// not the OpenAPI endpoint.
	if cfg.HasRole(RoleAPI) {
		console.Mount(mux, api)
		mux.HandleFunc("/api/actions", func(w http.ResponseWriter, r *http.Request) {
			type actionInfo struct {
				Name    string `json:"Name"`
				Version string `json:"Version"`
				Auth    string `json:"Auth"`
				Doc     string `json:"Doc"`
			}
			var out []actionInfo
			for _, a := range api.Actions() {
				if a.Auth == openapi.AuthUser {
					out = append(out, actionInfo{Name: a.Name, Version: a.Version, Auth: a.Auth.String(), Doc: a.Doc})
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"Service": "MPS", "Version": APIVersion, "Actions": out})
		})
		mux.Handle("/", exactRoot(api))
	}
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
	sa := s.cfg.Bootstrap.ServiceAccount
	if sa.AccessKeyID != "" {
		s.vodServiceID = sa.ID
		if s.vodServiceID == 0 {
			s.vodServiceID = 2
		}
	}
	if s.cfg.Bootstrap.Disabled {
		if sa.AccessKeyID != "" {
			id, err := s.ident.AccessKeyOwner(ctx, sa.AccessKeyID)
			if err == nil {
				s.vodServiceID = id
			} else if !openapi.IsCode(err, "InvalidAccessKeyId.NotFound") {
				return err
			}
		}
		return nil
	}
	if sa.AccessKeyID != "" && sa.AccessKeySecret != "" {
		ownerID, err := s.ident.AccessKeyOwner(ctx, sa.AccessKeyID)
		var t *identity.Tenant
		switch {
		case err == nil:
			t, err = s.ident.GetTenant(ctx, ownerID)
		case openapi.IsCode(err, "InvalidAccessKeyId.NotFound"):
			t, err = s.ident.EnsureTenant(ctx, sa.Name, identity.RoleService, s.vodServiceID)
		}
		if err != nil {
			return err
		}
		if t.Role != identity.RoleService || (t.ID != s.vodServiceID && t.Name != sa.Name) {
			return fmt.Errorf("mps: configured VOD service access key does not belong to the configured service account")
		}
		if err := s.ident.EnsureAccessKey(ctx, t.ID, sa.AccessKeyID, sa.AccessKeySecret); err != nil {
			return err
		}
		s.vodServiceID = t.ID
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
		if _, err := s.store.GetBucket(ctx, t.ID, bucket); err != nil {
			var apiErr *openapi.Error
			if !errors.As(err, &apiErr) || apiErr.Code != "InvalidBucket.NotFound" {
				return err
			}
			if _, err := s.svc.CreatePlatformBucket(ctx, t.ID, bucket, ""); err != nil {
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

func (s *Server) authorize(_ context.Context, principal openapi.Principal, action string) error {
	if principal.Role != openapi.RoleService || s.vodServiceID == 0 {
		return nil
	}
	if principal.TenantID != s.vodServiceID && principal.AccessKeyID != s.cfg.Bootstrap.ServiceAccount.AccessKeyID {
		return nil
	}
	switch action {
	case "CreateBucket", "AddPipeline", "SearchPipeline", "AddTranscodeTemplate",
		"UpdateTranscodeTemplate", "DeleteTranscodeTemplate", "SubmitJobs",
		"SubmitMediaInfoJob", "SubmitSnapshotJob", "QueryJobList":
		return nil
	default:
		return openapi.Forbidden("Action %s is outside the VOD service account's permissions", action)
	}
}

// Handler exposes the HTTP handler (used by tests and the all-in-one binary).
func (s *Server) Handler() http.Handler { return s.http.Handler }

// Store returns the persistence layer.
func (s *Server) Store() *Store { return s.store }

// Worker returns the transcode worker of this process, so that a caller
// can abort its jobs in flight.
func (s *Server) Worker() *Worker { return s.worker }

// Service returns the business logic layer.
func (s *Server) Service() *Service { return s.svc }

// Stores returns the object store registry.
func (s *Server) Stores() *storage.Registry { return s.stores }

// StartBackground launches the background loops this process has a role
// for: dispatcher, notifier, workflow runner, lease reaper, and the
// embedded worker when it is enabled. StopBackground stops them and waits
// for in-flight work.
func (s *Server) StartBackground(ctx context.Context) {
	bgCtx, cancel := context.WithCancel(ctx)
	s.bgCancel = cancel
	loop := func(name string, fn func(context.Context)) {
		s.bgWG.Add(1)
		go func() {
			defer s.bgWG.Done()
			fn(bgCtx)
		}()
	}
	if s.dispatch != nil && s.cfg.HasRole(RoleDispatcher) {
		loop("dispatcher", s.dispatch.Run)
	}
	if s.cfg.HasRole(RoleNotifier) {
		loop("notifier", s.notifier.Run)
	}
	if s.cfg.HasRole(RoleWorkflow) {
		loop("workflow", s.wf.Run)
	}
	if s.cfg.HasRole(RoleReaper) {
		loop("reaper", s.reapLoop)
	}
	if s.auditor != nil {
		// Every API replica writes its own operation logs.
		loop("audit", s.auditor.Run)
	}
	if s.cfg.Worker.Enabled {
		loop("worker", func(ctx context.Context) {
			if err := s.worker.Run(ctx); err != nil {
				s.logger.Error("mps: worker stopped", "error", err)
			}
		})
	}
}

func (s *Server) reapLoop(ctx context.Context) {
	interval := s.cfg.Worker.LeaseDuration
	if interval > 10*time.Second {
		interval = 10 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	gc := time.NewTicker(time.Hour)
	defer gc.Stop()
	gauges := time.NewTicker(10 * time.Second)
	defer gauges.Stop()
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
				s.metrics.Inc("openvaas_mps_lease_expired_total", "Jobs recovered after their worker's lease expired", float64(requeued), "outcome", "requeued")
				s.metrics.Inc("openvaas_mps_lease_expired_total", "Jobs recovered after their worker's lease expired", float64(failed), "outcome", "failed")
				s.metrics.Inc("openvaas_mps_lease_expired_total", "Jobs recovered after their worker's lease expired", float64(canceled), "outcome", "canceled")
			}
		case <-gauges.C:
			// Queue depth by state: what an autoscaler watches together
			// with the slot utilization.
			if counts, err := s.store.JobStateCounts(ctx); err == nil {
				for state, n := range counts {
					s.metrics.Set("openvaas_mps_jobs", "Jobs by state", float64(n), "state", state)
				}
			}
		case <-gc.C:
			// Registry rows of workers that stopped reporting long ago are
			// only noise for the dispatcher and operators.
			if n, err := s.store.DeleteWorkersBefore(ctx, db.Now()-24*time.Hour.Milliseconds()); err != nil {
				if ctx.Err() == nil {
					s.logger.Warn("mps: worker registry cleanup failed", "error", err)
				}
			} else if n > 0 {
				s.logger.Info("mps: removed stale worker registrations", "count", n)
			}
			// Operation logs older than the retention period.
			if s.auditDB != nil {
				cutoff := time.Now().Add(-s.cfg.Audit.Retention)
				if n, err := s.auditDB.DeleteBefore(ctx, cutoff); err != nil {
					if ctx.Err() == nil {
						s.logger.Warn("mps: operation log cleanup failed", "error", err)
					}
				} else if n > 0 {
					s.logger.Info("mps: removed expired operation logs", "count", n)
				}
			}
		}
	}
}

// StartWorkerOnly runs just the transcode worker, plus the worker's own
// HTTP server (metrics and health) when worker.listen is set. Dedicated
// worker processes use this so that only one instance runs the control
// loops (dispatcher, notifier, workflow runner, lease reaper).
func (s *Server) StartWorkerOnly(ctx context.Context) {
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		if err := s.worker.Run(ctx); err != nil {
			s.logger.Error("mps: worker stopped", "error", err)
		}
	}()
	if s.cfg.Worker.Listen != "" {
		s.startWorkerHTTP()
	}
}

// WorkerAddr is the address the worker's HTTP server listens on (empty
// when it is not running).
func (s *Server) WorkerAddr() string { return s.workerHTTPAddr }

// startWorkerHTTP serves the worker's metrics and health on its own port.
// It stays up while the worker drains and stops with StopBackground.
func (s *Server) startWorkerHTTP() {
	ln, err := net.Listen("tcp", s.cfg.Worker.Listen)
	if err != nil {
		s.logger.Error("mps: worker http server could not listen", "addr", s.cfg.Worker.Listen, "error", err)
		return
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", s.metrics.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.db.PingContext(r.Context()); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"status":"ok","service":"mps-worker","worker_id":%q,"running":%d,"draining":%t}`,
			s.cfg.Worker.ID, s.worker.running.Load(), s.worker.draining.Load())
	})
	s.workerHTTP = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	s.workerHTTPAddr = ln.Addr().String()
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		if err := s.workerHTTP.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Error("mps: worker http server stopped", "error", err)
		}
	}()
	s.logger.Info("mps: worker http listening", "addr", s.workerHTTPAddr)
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
	if s.workerHTTP != nil {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.workerHTTP.Shutdown(shutCtx)
		cancel()
		s.workerHTTP = nil
	}
	s.bgWG.Wait()
}

// Close releases the databases and the queue connection.
func (s *Server) Close() error {
	s.StopBackground()
	if s.queue != nil {
		s.queue.Close()
	}
	if s.identDB != s.db {
		s.identDB.Close()
	}
	return s.db.Close()
}

// Addr returns the configured listen address.
func (s *Server) Addr() string { return strings.TrimSpace(s.cfg.Server.Listen) }
