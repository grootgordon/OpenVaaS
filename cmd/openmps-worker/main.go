// Command openmps-worker runs a dedicated transcode worker. Workers are
// stateless and coordinate through job leases in the MPS database, so any
// number of them can run against the same control plane.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/pkg/config"
)

func main() {
	cfgPath := flag.String("config", "", "path to the MPS configuration file (YAML)")
	id := flag.String("id", "", "worker id (defaults to host-pid)")
	concurrency := flag.Int("concurrency", 0, "number of jobs processed in parallel")
	logLevel := flag.String("log-level", "info", "log level: debug, info, warn, error")
	flag.Parse()

	var level slog.Level
	if err := level.UnmarshalText([]byte(*logLevel)); err != nil {
		level = slog.LevelInfo
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	cfg := mps.DefaultConfig("./data/mps")
	if *cfgPath != "" {
		if err := config.Load(*cfgPath, &cfg); err != nil {
			logger.Error("failed to load configuration", "error", err)
			os.Exit(1)
		}
	}
	if *id != "" {
		cfg.Worker.ID = *id
	}
	if *concurrency > 0 {
		cfg.Worker.Concurrency = *concurrency
	}
	// Workers never bootstrap identities or demo resources: several workers
	// run at once and the control plane owns bootstrapping (G-36).
	cfg.Bootstrap.Disabled = true

	srv, err := mps.New(cfg, logger)
	if err != nil {
		logger.Error("failed to start worker", "error", err)
		os.Exit(1)
	}
	defer srv.Close()

	// The first signal drains the worker: it stops claiming jobs and
	// waits for the ones in flight. A second signal aborts them.
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		logger.Info("MPS worker draining; send the signal again to abort the jobs in flight")
		stop()
		<-signals
		logger.Warn("MPS worker aborting the jobs in flight")
		if w := srv.Worker(); w != nil {
			w.Abort()
		}
	}()
	srv.StartWorkerOnly(ctx)
	logger.Info("MPS worker started", "worker_id", cfg.Worker.ID, "concurrency", cfg.Worker.Concurrency)
	<-ctx.Done()
	srv.StopBackground()
	logger.Info("MPS worker stopped")
}
