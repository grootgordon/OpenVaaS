package edge

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// Config is the edge node configuration.
type Config struct {
	AllowPrivateOrigins bool `yaml:"allow_private_origins"`
	Server              struct {
		Listen    string `yaml:"listen"`
		TLSListen string `yaml:"tls_listen"`
		TLSCert   string `yaml:"tls_cert"`
		TLSKey    string `yaml:"tls_key"`
	} `yaml:"server"`
	Cache struct {
		Dir            string `yaml:"dir"`
		MaxBytes       int64  `yaml:"max_bytes"`
		MaxObjectBytes int64  `yaml:"max_object_bytes"`
		DefaultTTL     int64  `yaml:"default_ttl"`
		// FillTimeout bounds one origin fetch that fills the cache. It is
		// independent of the client connection, which may go away.
		FillTimeout time.Duration `yaml:"fill_timeout"`
	} `yaml:"cache"`
	Storage struct {
		Default string                         `yaml:"default"`
		Stores  map[string]storage.StoreConfig `yaml:"stores"`
	} `yaml:"storage"`
	ControlPlane struct {
		Endpoint      string        `yaml:"endpoint"`
		InternalToken string        `yaml:"internal_token"`
		SyncInterval  time.Duration `yaml:"sync_interval"`
		UsageInterval time.Duration `yaml:"usage_interval"`
	} `yaml:"control_plane"`
	Log struct {
		AccessLog string `yaml:"access_log"`
	} `yaml:"log"`
}

// DefaultConfig returns a configuration that runs on a single machine with
// the local filesystem store.
func DefaultConfig(dataDir string) Config {
	var c Config
	c.Server.Listen = ":8082"
	c.Cache.Dir = filepath.Join(dataDir, "edge", "cache")
	c.Cache.MaxBytes = 2 << 30
	c.Cache.MaxObjectBytes = 1 << 30
	c.Cache.DefaultTTL = 86400
	c.Cache.FillTimeout = 30 * time.Minute
	c.Storage.Default = "local"
	c.Storage.Stores = map[string]storage.StoreConfig{
		"local": {Type: "fs", Root: filepath.Join(dataDir, "objects")},
	}
	c.ControlPlane.Endpoint = "http://127.0.0.1:8080"
	c.ControlPlane.InternalToken = "openvaas-internal-token"
	c.ControlPlane.SyncInterval = 10 * time.Second
	c.ControlPlane.UsageInterval = 60 * time.Second
	return c
}

func (c *Config) applyDefaults() {
	if c.Server.Listen == "" {
		c.Server.Listen = ":8082"
	}
	if c.Cache.Dir == "" {
		c.Cache.Dir = "./data/edge/cache"
	}
	if c.Cache.MaxBytes <= 0 {
		c.Cache.MaxBytes = 2 << 30
	}
	if c.Cache.MaxObjectBytes <= 0 {
		c.Cache.MaxObjectBytes = 1 << 30
	}
	if c.Cache.DefaultTTL < 0 {
		c.Cache.DefaultTTL = 0
	}
	if c.Cache.FillTimeout <= 0 {
		c.Cache.FillTimeout = 30 * time.Minute
	}
	if c.Storage.Stores == nil {
		c.Storage.Stores = map[string]storage.StoreConfig{}
	}
	if len(c.Storage.Stores) == 0 {
		c.Storage.Stores["local"] = storage.StoreConfig{Type: "fs", Root: "./data/edge/objects"}
		c.Storage.Default = "local"
	}
	if c.Storage.Default == "" {
		for name := range c.Storage.Stores {
			c.Storage.Default = name
			break
		}
	}
	if c.ControlPlane.Endpoint == "" {
		c.ControlPlane.Endpoint = "http://127.0.0.1:8080"
	}
	if c.ControlPlane.SyncInterval <= 0 {
		c.ControlPlane.SyncInterval = 10 * time.Second
	}
	if c.ControlPlane.UsageInterval <= 0 {
		c.ControlPlane.UsageInterval = 60 * time.Second
	}
}

func (c *Config) validate() error {
	if c.Server.TLSListen != "" && (c.Server.TLSCert == "" || c.Server.TLSKey == "") {
		return fmt.Errorf("edge: tls_listen requires tls_cert and tls_key")
	}
	return nil
}
