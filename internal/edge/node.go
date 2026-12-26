package edge

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// Node is one running edge node, whatever its data plane. Both engines
// (openresty manager and the embedded Go data plane) implement it.
type Node interface {
	// Run starts serving and blocks until ctx is done, then shuts down.
	Run(ctx context.Context) error
	// Close stops the node and releases its resources. Idempotent.
	Close() error
	// Addr returns the listen address the node serves.
	Addr() string
	// StartBackground launches the control plane sync and usage loops.
	StartBackground(ctx context.Context)
	// StopBackground stops the background loops.
	StopBackground()
	// SyncOnce pulls the domain configuration and runs pending tasks once.
	SyncOnce(ctx context.Context) error
	// ReportUsageOnce reports the pending usage counters once.
	ReportUsageOnce(ctx context.Context) error
}

// New returns a node for cfg.Engine: "openresty" (the nginx data plane
// supervised by a Go manager) or "embedded" (the previous Go data plane,
// kept for one release as a rollback path). It fails only for
// configuration errors and, for the openresty engine, a missing binary.
func New(cfg Config, logger *slog.Logger) (Node, error) {
	if err := cfg.applyDefaultsAndValidate(); err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Engine)) {
	case EngineOpenresty:
		return newManager(cfg, logger)
	case EngineEmbedded:
		return newEmbeddedServer(cfg, logger)
	default:
		return nil, fmt.Errorf("edge: unknown engine %q (must be openresty or embedded)", cfg.Engine)
	}
}

// applyDefaultsAndValidate applies defaults and validates; the single
// entry point used by Node construction paths.
func (c *Config) applyDefaultsAndValidate() error {
	c.applyDefaults()
	return c.validate()
}
