// Command openvod runs the Video on Demand control plane: media
// assets, upload gateway, transcode orchestration, playback, CDN domain
// management and the console.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/grootgordon/OpenVaaS/internal/vod"
	"github.com/grootgordon/OpenVaaS/pkg/config"
)

func main() {
	cfgPath := flag.String("config", "", "path to the VOD configuration file (YAML)")
	listen := flag.String("listen", "", "override the HTTP listen address")
	logLevel := flag.String("log-level", "info", "log level: debug, info, warn, error")
	flag.Parse()

	var level slog.Level
	if err := level.UnmarshalText([]byte(*logLevel)); err != nil {
		level = slog.LevelInfo
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	cfg := vod.DefaultConfig("./data/vod")
	if *cfgPath != "" {
		if err := config.Load(*cfgPath, &cfg); err != nil {
			logger.Error("failed to load configuration", "error", err)
			os.Exit(1)
		}
	}
	if *listen != "" {
		cfg.Server.Listen = *listen
	}

	srv, err := vod.New(cfg, logger)
	if err != nil {
		logger.Error("failed to start VOD", "error", err)
		os.Exit(1)
	}
	defer srv.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := srv.Run(ctx); err != nil {
		logger.Error("VOD stopped with an error", "error", err)
		os.Exit(1)
	}
	logger.Info("VOD stopped")
}
