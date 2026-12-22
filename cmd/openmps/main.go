// Command openmps runs the Media Processing Service control plane
// (OpenAPI, scheduler, notifier) together with an optional embedded
// transcode worker.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/pkg/config"
)

func main() {
	cfgPath := flag.String("config", "", "path to the MPS configuration file (YAML)")
	listen := flag.String("listen", "", "override the HTTP listen address")
	noWorker := flag.Bool("no-worker", false, "run the control plane without an embedded worker")
	roles := flag.String("roles", "", "comma separated roles of this process: api, dispatcher, reaper, notifier, workflow (default: all)")
	logLevel := flag.String("log-level", "info", "log level: debug, info, warn, error")
	flag.Parse()

	logger := newLogger(*logLevel)
	cfg := mps.DefaultConfig("./data/mps")
	if *cfgPath != "" {
		if err := config.Load(*cfgPath, &cfg); err != nil {
			logger.Error("failed to load configuration", "error", err)
			os.Exit(1)
		}
	}
	if *listen != "" {
		cfg.Server.Listen = *listen
	}
	if *noWorker {
		cfg.Worker.Enabled = false
	}
	if *roles != "" {
		cfg.Roles = strings.Split(*roles, ",")
	}

	srv, err := mps.New(cfg, logger)
	if err != nil {
		logger.Error("failed to start MPS", "error", err)
		os.Exit(1)
	}
	defer srv.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := srv.Run(ctx); err != nil {
		logger.Error("MPS stopped with an error", "error", err)
		os.Exit(1)
	}
	logger.Info("MPS stopped")
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}
