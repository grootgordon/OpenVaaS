package vod

import (
	"path/filepath"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/ratelimit"
	"github.com/grootgordon/OpenVaaS/pkg/redisx"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// Config is the VOD service configuration.
type Config struct {
	Server struct {
		Listen         string `yaml:"listen"`
		PublicEndpoint string `yaml:"public_endpoint"`
	} `yaml:"server"`
	Database db.Config `yaml:"database"`
	// Identity points at the shared identity database (tenants and access
	// keys). When unset, the service database is used. MPS and VOD must
	// point at the same identity database (DESIGN-PLATFORM.md 4.2).
	Identity struct {
		Database db.Config `yaml:"database"`
	} `yaml:"identity"`
	Storage struct {
		Default         string                         `yaml:"default"`
		Stores          map[string]storage.StoreConfig `yaml:"stores"`
		PerTenantBucket bool                           `yaml:"per_tenant_bucket"`
		BucketPrefix    string                         `yaml:"bucket_prefix"`
		SharedBucket    string                         `yaml:"shared_bucket"`
	} `yaml:"storage"`
	Security struct {
		// Set Addr for a shared replay window and distributed rate limits.
		Redis               redisx.Config `yaml:"redis"`
		MasterKey           string        `yaml:"master_key"`
		RootAccessKeyID     string        `yaml:"root_access_key_id"`
		RootAccessKeySecret string        `yaml:"root_access_key_secret"`
		InternalToken       string        `yaml:"internal_token"`
	} `yaml:"security"`
	MPS       MPSConfig `yaml:"mps"`
	Bootstrap struct {
		DemoTenant struct {
			Enabled         bool   `yaml:"enabled"`
			ID              int64  `yaml:"id"`
			Name            string `yaml:"name"`
			AccessKeyID     string `yaml:"access_key_id"`
			AccessKeySecret string `yaml:"access_key_secret"`
		} `yaml:"demo_tenant"`
	} `yaml:"bootstrap"`
	CDN struct {
		CNAMESuffix  string `yaml:"cname_suffix"`
		DomainPrefix string `yaml:"domain_prefix"`
		// PlaybackPort is appended to http play URLs (host:port). It exists
		// for local setups where the edge does not listen on port 80; leave
		// it at 0 in production.
		PlaybackPort int `yaml:"playback_port"`
	} `yaml:"cdn"`
	Upload struct {
		TokenTTL time.Duration `yaml:"token_ttl"`
		MaxSize  int64         `yaml:"max_size"`
		// AllowPrivateURLs permits private pull, callback and custom origin
		// URLs. Enable only for trusted development accounts.
		AllowPrivateURLs bool `yaml:"allow_private_urls"`
	} `yaml:"upload"`
	Quota struct {
		StorageBytes     int64 `yaml:"storage_bytes"`
		TranscodeSeconds int64 `yaml:"transcode_seconds"`
	} `yaml:"quota"`
	Play struct {
		DefaultAuthTimeout time.Duration `yaml:"default_auth_timeout"`
	} `yaml:"play"`
	Callback struct {
		Timeout     time.Duration `yaml:"timeout"`
		MaxAttempts int           `yaml:"max_attempts"`
	} `yaml:"callback"`
	Audit struct {
		Enabled       bool          `yaml:"enabled"`
		Retention     time.Duration `yaml:"retention"`
		FlushInterval time.Duration `yaml:"flush_interval"`
	} `yaml:"audit"`
	RateLimit struct {
		Enabled bool                       `yaml:"enabled"`
		User    ratelimit.Limit            `yaml:"user"`
		Service ratelimit.Limit            `yaml:"service"`
		Actions map[string]ratelimit.Limit `yaml:"actions"`
	} `yaml:"rate_limit"`
	Worker struct {
		URLUploadConcurrency int           `yaml:"url_upload_concurrency"`
		ReconcileInterval    time.Duration `yaml:"reconcile_interval"`
		UsageInterval        time.Duration `yaml:"usage_interval"`
		CallbackInterval     time.Duration `yaml:"callback_interval"`
	} `yaml:"worker"`
}

// DefaultConfig returns a configuration that runs on a single machine with
// the local filesystem store and the default MPS credentials.
func DefaultConfig(dataDir string) Config {
	var c Config
	c.Server.Listen = ":8080"
	c.Server.PublicEndpoint = "http://127.0.0.1:8080"
	c.Database.Path = filepath.Join(dataDir, "vod.db")
	c.Storage.Default = "local"
	c.Storage.Stores = map[string]storage.StoreConfig{
		"local": {Type: "fs", Root: filepath.Join(dataDir, "objects")},
	}
	c.Storage.PerTenantBucket = true
	c.Storage.BucketPrefix = "ovod-"
	c.Storage.SharedBucket = "openvaas"
	c.Security.RootAccessKeyID = "openvaas-root"
	c.Security.RootAccessKeySecret = "openvaas-root-secret"
	c.Security.InternalToken = "openvaas-internal-token"
	c.MPS.Endpoint = "http://127.0.0.1:8090"
	c.MPS.AccessKeyID = "openmps-service"
	c.MPS.AccessKeySecret = "openmps-service-secret"
	c.MPS.CallbackSecret = "openmps-callback-secret"
	c.MPS.Timeout = 30 * time.Second
	c.Bootstrap.DemoTenant.Enabled = true
	c.Bootstrap.DemoTenant.ID = 1001
	c.Bootstrap.DemoTenant.Name = "demo"
	c.Bootstrap.DemoTenant.AccessKeyID = "openvaas-demo"
	c.Bootstrap.DemoTenant.AccessKeySecret = "openvaas-demo-secret"
	c.CDN.CNAMESuffix = "openvod.local"
	c.CDN.DomainPrefix = "play-"
	c.Upload.TokenTTL = 6 * time.Hour
	c.Upload.MaxSize = 5 << 30
	c.Upload.AllowPrivateURLs = true // single machine quickstart; disable in production
	c.Play.DefaultAuthTimeout = time.Hour
	c.Callback.Timeout = 10 * time.Second
	c.Callback.MaxAttempts = 5
	c.Audit.Enabled = true
	c.RateLimit.Enabled = true
	c.Worker.URLUploadConcurrency = 2
	c.Worker.ReconcileInterval = 30 * time.Second
	c.Worker.UsageInterval = 5 * time.Minute
	c.Worker.CallbackInterval = time.Second
	return c
}

func (c *Config) applyDefaults() {
	if c.Server.Listen == "" {
		c.Server.Listen = ":8080"
	}
	if c.Server.PublicEndpoint == "" {
		c.Server.PublicEndpoint = "http://127.0.0.1" + c.Server.Listen
	}
	if c.MPS.CallbackURL == "" {
		c.MPS.CallbackURL = c.Server.PublicEndpoint + "/internal/mps/callback"
	}
	if c.MPS.Timeout <= 0 {
		c.MPS.Timeout = 30 * time.Second
	}
	if c.Storage.Stores == nil {
		c.Storage.Stores = map[string]storage.StoreConfig{}
	}
	if len(c.Storage.Stores) == 0 {
		c.Storage.Stores["local"] = storage.StoreConfig{Type: "fs", Root: "./data/vod/objects"}
		c.Storage.Default = "local"
	}
	if c.Storage.Default == "" {
		for name := range c.Storage.Stores {
			c.Storage.Default = name
			break
		}
	}
	if c.Storage.BucketPrefix == "" {
		c.Storage.BucketPrefix = "ovod-"
	}
	if c.Storage.SharedBucket == "" {
		c.Storage.SharedBucket = "openvaas"
	}
	if c.CDN.CNAMESuffix == "" {
		c.CDN.CNAMESuffix = "openvod.local"
	}
	if c.CDN.DomainPrefix == "" {
		c.CDN.DomainPrefix = "play-"
	}
	if c.Security.InternalToken == "" {
		c.Security.InternalToken = "openvaas-internal-token"
	}
	if c.Upload.TokenTTL <= 0 {
		c.Upload.TokenTTL = 6 * time.Hour
	}
	if c.Audit.Retention <= 0 {
		c.Audit.Retention = 30 * 24 * time.Hour
	}
	if c.RateLimit.User.QPS <= 0 {
		c.RateLimit.User = ratelimit.Limit{QPS: 50, Burst: 100}
	}
	if c.RateLimit.Service.QPS <= 0 {
		c.RateLimit.Service = ratelimit.Limit{QPS: 200, Burst: 400}
	}
	if c.Upload.MaxSize <= 0 {
		c.Upload.MaxSize = 5 << 30
	}
	if c.Play.DefaultAuthTimeout <= 0 {
		c.Play.DefaultAuthTimeout = time.Hour
	}
	if c.Callback.Timeout <= 0 {
		c.Callback.Timeout = 10 * time.Second
	}
	if c.Callback.MaxAttempts <= 0 {
		c.Callback.MaxAttempts = 5
	}
	if c.Worker.URLUploadConcurrency <= 0 {
		c.Worker.URLUploadConcurrency = 2
	}
	if c.Worker.ReconcileInterval <= 0 {
		c.Worker.ReconcileInterval = 30 * time.Second
	}
	if c.Worker.UsageInterval <= 0 {
		c.Worker.UsageInterval = 5 * time.Minute
	}
	if c.Worker.CallbackInterval <= 0 {
		c.Worker.CallbackInterval = time.Second
	}
}
