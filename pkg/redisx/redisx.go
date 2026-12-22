// Package redisx opens the Redis connection used by the job queue
// dispatcher and (from M1.5 on) the rate limiter and the nonce store. Two
// modes are supported and differ only in how the client connects
// (DESIGN-PLATFORM.md 7.5): standalone for development and small
// deployments, cluster for production. Callers must keep every operation
// single-key so the same code works in both modes.
package redisx

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/redis/go-redis/v9"
)

// Connection modes.
const (
	ModeStandalone = "standalone"
	ModeCluster    = "cluster"
)

// Config is the YAML form of the connection settings. Secrets are injected
// by the platform: the configuration file only carries the variable name
// (for example addr: "${OPENVAAS_REDIS_ADDR}").
type Config struct {
	Mode     string `yaml:"mode"` // standalone (default) | cluster
	Addr     string `yaml:"addr"` // host:port; cluster: comma separated seed list
	Password string `yaml:"password"`
	DB       int    `yaml:"db"` // standalone only
	TLS      bool   `yaml:"tls"`
}

// IsZero reports whether no server is configured.
func (c Config) IsZero() bool { return strings.TrimSpace(c.Addr) == "" }

// Open creates a client. It does not connect: the first command does, so a
// temporarily unavailable Redis surfaces as a command error (which the
// dispatcher and the workers handle by degrading) rather than a start-up
// failure.
func Open(cfg Config) (redis.UniversalClient, error) {
	addrs := splitAddrs(cfg.Addr)
	if len(addrs) == 0 {
		return nil, errors.New("redisx: addr is required")
	}
	var tlsCfg *tls.Config
	if cfg.TLS {
		tlsCfg = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	opts := &redis.UniversalOptions{
		Addrs:        addrs,
		Password:     cfg.Password,
		DB:           cfg.DB,
		TLSConfig:    tlsCfg,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
		PoolSize:     16,
		// One retry keeps a command responsive when a node fails over; the
		// callers already have their own degraded mode.
		MaxRetries: 1,
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Mode)) {
	case "", ModeStandalone:
		return redis.NewClient(opts.Simple()), nil
	case ModeCluster:
		return redis.NewClusterClient(opts.Cluster()), nil
	default:
		return nil, fmt.Errorf("redisx: unknown mode %q (want %s or %s)", cfg.Mode, ModeStandalone, ModeCluster)
	}
}

// NonceStore is an openapi.NonceStore backed by Redis, so that API replicas
// share one replay window. When Redis cannot be reached it falls back to an
// in-process store: replay protection is then per replica, but the API
// stays available (the same trade-off as the queue's degraded mode).
type NonceStore struct {
	c        redis.UniversalClient
	prefix   string
	fallback *openapi.MemoryNonceStore
}

func NewNonceStore(c redis.UniversalClient, prefix string) *NonceStore {
	if prefix == "" {
		prefix = "openvaas:nonce:"
	}
	return &NonceStore{c: c, prefix: prefix, fallback: openapi.NewMemoryNonceStore()}
}

// NewRequiredNonceStore rejects authenticated calls if shared state is
// unavailable. A per-process fallback cannot enforce a cross-replica window.
func NewRequiredNonceStore(c redis.UniversalClient, prefix string) *NonceStore {
	store := NewNonceStore(c, prefix)
	store.fallback = nil
	return store
}

// CheckAndSet records the nonce and reports whether it was already used.
func (s *NonceStore) CheckAndSet(ctx context.Context, nonce string, ttl time.Duration) (bool, error) {
	set, err := s.c.SetNX(ctx, s.prefix+nonce, 1, ttl).Result()
	if err != nil {
		if s.fallback == nil {
			return false, errors.New("shared nonce store is unavailable")
		}
		return s.fallback.CheckAndSet(ctx, nonce, ttl)
	}
	return !set, nil
}

// Ping checks connectivity with a short deadline.
func Ping(ctx context.Context, c redis.UniversalClient) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return c.Ping(ctx).Err()
}

func splitAddrs(addr string) []string {
	var out []string
	for _, a := range strings.Split(addr, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}
