package edge

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

// Config is the edge node configuration.
type Config struct {
	// Engine selects the data plane: "openresty" (nginx child process
	// supervised by the manager) or "embedded" (the previous Go data
	// plane, kept for one release as a rollback path).
	Engine string `yaml:"engine"`
	// NodeID identifies this node to the VOD control plane. Empty means
	// the host name.
	NodeID string `yaml:"node_id"`
	// AllowPrivateOrigins lets tenant supplied self origins reach private
	// addresses.
	AllowPrivateOrigins bool `yaml:"allow_private_origins"`
	Server              struct {
		Listen    string `yaml:"listen"`
		TLSListen string `yaml:"tls_listen"`
		TLSCert   string `yaml:"tls_cert"`
		TLSKey    string `yaml:"tls_key"`
		// Openresty is the nginx executable of the openresty engine.
		// Empty means the search order of the manager spec applies.
		Openresty string `yaml:"openresty"`
		// Workers is nginx worker_processes; 0 means auto.
		Workers int `yaml:"workers"`
		// Connections is worker_connections.
		Connections int `yaml:"connections"`
		// TrustedProxies lists the CIDRs whose X-Forwarded-For /
		// X-Real-IP are believed when the client address is logged.
		TrustedProxies []string `yaml:"trusted_proxies"`
		// Resolver lists the DNS name servers (addr or addr:port) used
		// for upstream host names (self origins, S3 endpoints), both by
		// nginx and by the origin address guard. Empty means the name
		// servers of /etc/resolv.conf.
		Resolver string `yaml:"resolver"`
		// CAFile is the CA bundle used to verify TLS connections to
		// upstream stores and origins. Empty means the first existing
		// file of /etc/ssl/certs/ca-certificates.crt,
		// /etc/pki/tls/certs/ca-certificates.crt and /etc/ssl/cert.pem.
		CAFile string `yaml:"ca_file"`
		Limits struct {
			// RequestsPerSecond is the per client IP token bucket rate
			// (0 = off); Burst is its bucket size.
			RequestsPerSecond float64 `yaml:"requests_per_second"`
			Burst             int     `yaml:"burst"`
			// ConnectionsPerIP caps concurrent connections per client IP
			// (0 = off).
			ConnectionsPerIP int `yaml:"connections_per_ip"`
		} `yaml:"limits"`
	} `yaml:"server"`
	Cache struct {
		Dir            string `yaml:"dir"`
		MaxBytes       int64  `yaml:"max_bytes"`
		MaxObjectBytes int64  `yaml:"max_object_bytes"`
		DefaultTTL     int64  `yaml:"default_ttl"`
		// KeysZone is the shared memory size of the proxy cache index.
		KeysZone string `yaml:"keys_zone"`
		// Inactive removes cache entries that were not accessed for this
		// long.
		Inactive time.Duration `yaml:"inactive"`
		// ServeStale answers with the expired copy when the origin fails.
		ServeStale *bool `yaml:"serve_stale"`
		// SizeInterval is how often the manager measures the cache
		// directory and pushes the size to the data plane, which has no
		// file system API of its own. Zero means the default (60s).
		SizeInterval time.Duration `yaml:"size_interval"`
		// FillTimeout bounds one origin fetch that fills the cache. It is
		// independent of the client connection, which may go away. It is
		// only read by engine: embedded.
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
// the local filesystem store. The data plane is OpenResty by default; the
// embedded Go data plane stays selectable as a rollback path for one
// release (ADR 0037).
func DefaultConfig(dataDir string) Config {
	var c Config
	c.Engine = EngineOpenresty
	c.Server.Listen = ":8082"
	c.Server.Connections = 65535
	c.Cache.Dir = filepath.Join(dataDir, "edge", "cache")
	c.Cache.MaxBytes = 2 << 30
	c.Cache.MaxObjectBytes = 1 << 30
	c.Cache.DefaultTTL = 86400
	c.Cache.KeysZone = "32m"
	c.Cache.Inactive = 168 * time.Hour
	c.Cache.ServeStale = boolPtr(true)
	c.Cache.SizeInterval = 60 * time.Second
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

// Engine names, as accepted by Config.Engine.
const (
	EngineOpenresty = "openresty"
	EngineEmbedded  = "embedded"
)

func boolPtr(v bool) *bool { return &v }

func (c *Config) applyDefaults() {
	if c.Engine == "" {
		c.Engine = EngineOpenresty
	}
	if c.NodeID == "" {
		c.NodeID = defaultNodeID()
	}
	if c.Server.Listen == "" {
		c.Server.Listen = ":8082"
	}
	if c.Server.Connections <= 0 {
		c.Server.Connections = 65535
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
	if c.Cache.KeysZone == "" {
		c.Cache.KeysZone = "32m"
	}
	if c.Cache.Inactive <= 0 {
		c.Cache.Inactive = 168 * time.Hour
	}
	if c.Cache.ServeStale == nil {
		c.Cache.ServeStale = boolPtr(true)
	}
	if c.Cache.SizeInterval == 0 {
		c.Cache.SizeInterval = 60 * time.Second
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

// defaultNodeID derives the node identity from the host name. Characters
// outside [A-Za-z0-9._-] are replaced so a host name that the control
// plane would reject never fails the start.
func defaultNodeID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "edge-node"
	}
	host = strings.TrimSpace(host)
	var b []byte
	for i := 0; i < len(host) && len(b) < 64; i++ {
		c := host[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
			b = append(b, c)
		default:
			b = append(b, '-')
		}
	}
	if len(b) == 0 {
		return "edge-node"
	}
	return string(b)
}

func (c *Config) validate() error {
	switch strings.ToLower(strings.TrimSpace(c.Engine)) {
	case EngineOpenresty, EngineEmbedded:
	default:
		return fmt.Errorf("edge: unknown engine %q (must be openresty or embedded)", c.Engine)
	}
	if len(c.NodeID) > 64 {
		return fmt.Errorf("edge: node_id %q is longer than 64 characters", c.NodeID)
	}
	for i := 0; i < len(c.NodeID); i++ {
		ch := c.NodeID[i]
		switch {
		case ch >= 'A' && ch <= 'Z', ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9', ch == '.', ch == '_', ch == '-':
		default:
			return fmt.Errorf("edge: node_id %q must only contain [A-Za-z0-9._-]", c.NodeID)
		}
	}
	if c.Server.TLSListen != "" && (c.Server.TLSCert == "" || c.Server.TLSKey == "") {
		return fmt.Errorf("edge: tls_listen requires tls_cert and tls_key")
	}
	for _, cidr := range c.Server.TrustedProxies {
		if _, _, err := net.ParseCIDR(strings.TrimSpace(cidr)); err != nil {
			return fmt.Errorf("edge: trusted proxy %q is not a valid CIDR", cidr)
		}
	}
	if c.Server.CAFile != "" {
		if st, err := os.Stat(c.Server.CAFile); err != nil || st.IsDir() {
			return fmt.Errorf("edge: server.ca_file %q is not a readable file", c.Server.CAFile)
		}
	}
	l := c.Server.Limits
	if (l.RequestsPerSecond <= 0) != (l.Burst <= 0) {
		return fmt.Errorf("edge: limits.requests_per_second and limits.burst must be set together")
	}
	if l.RequestsPerSecond < 0 || l.Burst < 0 || l.ConnectionsPerIP < 0 {
		return fmt.Errorf("edge: limits must not be negative")
	}
	if c.Cache.SizeInterval < 0 {
		return fmt.Errorf("edge: cache.size_interval must not be negative")
	}
	return nil
}
