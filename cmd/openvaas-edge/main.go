// Command openvaas-edge runs the OpenVaaS CDN edge node.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/pkg/config"
)

func main() {
	configPath := flag.String("config", "config/edge.yaml", "path to the edge configuration file")
	listen := flag.String("listen", "", "override server.listen")
	flag.Parse()

	// The application log goes to stderr so that stdout carries only the
	// access log (log.access_log is empty by default).
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg := edge.DefaultConfig("./data")
	if *configPath != "" {
		if err := config.Load(*configPath, &cfg); err != nil {
			logger.Error("openvaas-edge: load configuration", "error", err)
			os.Exit(1)
		}
	}
	if *listen != "" {
		cfg.Server.Listen = *listen
	}
	srv, err := edge.New(cfg, logger)
	if err != nil {
		logger.Error("openvaas-edge: start", "error", err)
		os.Exit(1)
	}
	defer srv.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := srv.Run(ctx); err != nil {
		logger.Error("openvaas-edge: stopped", "error", err)
		os.Exit(1)
	}
	logger.Info("openvaas-edge: stopped")
}
