// Command openvaas runs the whole platform (MPS with an embedded worker, VOD
// and the CDN edge) in a single process on one machine. It is the quickest
// way to get a working video cloud: one binary, one data directory, no
// external dependencies besides FFmpeg.
//
//	openvaas serve --data ./data
//
// Production deployments run the individual services (openmps,
// openmps-worker, openvod, openvaas-edge) instead.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/grootgordon/OpenVaaS/internal/edge"
	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/internal/vod"
	"github.com/grootgordon/OpenVaaS/pkg/config"
	"github.com/grootgordon/OpenVaaS/pkg/storage"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "serve" {
		fmt.Fprintf(os.Stderr, "usage: openvaas serve [--data dir] [--config-dir dir] [--vod-listen addr] [--mps-listen addr] [--edge-listen addr]\n")
		if len(os.Args) >= 2 && os.Args[1] != "help" && os.Args[1] != "-h" && os.Args[1] != "--help" {
			os.Exit(2)
		}
		return
	}
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dataDir := fs.String("data", "./data", "data directory (databases, objects, cache, work files)")
	configDir := fs.String("config-dir", "", "directory with optional mps.yaml, vod.yaml and edge.yaml overrides (default: built-in configuration)")
	vodListen := fs.String("vod-listen", ":8080", "VOD listen address")
	mpsListen := fs.String("mps-listen", ":8090", "MPS listen address")
	edgeListen := fs.String("edge-listen", ":8082", "edge listen address")
	logLevel := fs.String("log-level", "info", "log level: debug, info, warn, error")
	_ = fs.Parse(os.Args[2:])

	var level slog.Level
	if err := level.UnmarshalText([]byte(*logLevel)); err != nil {
		level = slog.LevelInfo
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	if *configDir == "" {
		// Without overrides the built-in configuration is used as is.
		*configDir = filepath.Join(*dataDir, "config")
	}
	objects := filepath.Join(*dataDir, "objects")
	local := storage.StoreConfig{Type: "fs", Root: objects}
	vodEndpoint := endpointOf(*vodListen)
	mpsEndpoint := endpointOf(*mpsListen)

	// MPS (control plane + embedded worker).
	mpsCfg := mps.DefaultConfig(filepath.Join(*dataDir, "mps"))
	mpsCfg.Server.Listen = *mpsListen
	mpsCfg.Storage.Stores["local"] = local
	// One identity database for both services: a tenant holds one set of
	// credentials for MPS and VOD (DESIGN-PLATFORM.md 4.2).
	identityDB := filepath.Join(*dataDir, "identity.db")
	mpsCfg.Identity.Database.Path = identityDB
	if err := loadOptional(filepath.Join(*configDir, "mps.yaml"), &mpsCfg); err != nil {
		logger.Error("failed to load mps.yaml", "error", err)
		os.Exit(1)
	}
	mpsSrv, err := mps.New(mpsCfg, logger.With("service", "mps"))
	if err != nil {
		logger.Error("failed to start MPS", "error", err)
		os.Exit(1)
	}
	defer mpsSrv.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var wg sync.WaitGroup
	errCh := make(chan error, 3)
	run := func(name string, fn func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(ctx); err != nil {
				errCh <- fmt.Errorf("%s: %w", name, err)
			}
		}()
	}

	// MPS goes first: VOD provisions its tenants (bucket, callback
	// pipeline) while it starts, which requires a reachable MPS.
	run("mps", mpsSrv.Run)
	if err := waitHealthy(ctx, mpsEndpoint+"/healthz", 30*time.Second); err != nil {
		logger.Error("MPS did not become healthy", "error", err)
		stop()
		wg.Wait()
		os.Exit(1)
	}

	// VOD.
	vodCfg := vod.DefaultConfig(filepath.Join(*dataDir, "vod"))
	vodCfg.Server.Listen = *vodListen
	vodCfg.Server.PublicEndpoint = vodEndpoint
	vodCfg.MPS.Endpoint = mpsEndpoint
	vodCfg.CDN.PlaybackPort = portOf(*edgeListen)
	vodCfg.Storage.Stores["local"] = local
	vodCfg.Identity.Database.Path = identityDB
	if err := loadOptional(filepath.Join(*configDir, "vod.yaml"), &vodCfg); err != nil {
		logger.Error("failed to load vod.yaml", "error", err)
		os.Exit(1)
	}
	vodSrv, err := vod.New(vodCfg, logger.With("service", "vod"))
	if err != nil {
		logger.Error("failed to start VOD", "error", err)
		os.Exit(1)
	}
	defer vodSrv.Close()

	// Edge.
	edgeCfg := edge.DefaultConfig(filepath.Join(*dataDir, "edge"))
	edgeCfg.Server.Listen = *edgeListen
	edgeCfg.Storage.Stores["local"] = local
	edgeCfg.ControlPlane.Endpoint = vodEndpoint
	if err := loadOptional(filepath.Join(*configDir, "edge.yaml"), &edgeCfg); err != nil {
		logger.Error("failed to load edge.yaml", "error", err)
		os.Exit(1)
	}
	edgeSrv, err := edge.New(edgeCfg, logger.With("service", "edge"))
	if err != nil {
		logger.Error("failed to start edge", "error", err)
		os.Exit(1)
	}
	defer edgeSrv.Close()

	run("vod", vodSrv.Run)
	run("edge", edgeSrv.Run)

	fmt.Printf(`
OpenVaaS is starting.

  VOD OpenAPI   %s/          (console: %s/console/)
  MPS OpenAPI   %s/
  CDN edge      %s/          (routes by Host header)

  Demo tenant   AccessKeyId: %s   AccessKeySecret: %s
  Root          AccessKeyId: %s   AccessKeySecret: %s
  Playback      play URLs use host play-1001.openvod.local:%d
                add "127.0.0.1 play-1001.openvod.local" to /etc/hosts, or use curl --resolve

`, vodEndpoint, vodEndpoint, mpsEndpoint, endpointOf(*edgeListen),
		vodCfg.Bootstrap.DemoTenant.AccessKeyID, vodCfg.Bootstrap.DemoTenant.AccessKeySecret,
		vodCfg.Security.RootAccessKeyID, vodCfg.Security.RootAccessKeySecret, portOf(*edgeListen))

	select {
	case <-ctx.Done():
	case err := <-errCh:
		logger.Error("service stopped with an error", "error", err)
		stop()
	}
	wg.Wait()
	logger.Info("OpenVaaS stopped")
}

// waitHealthy polls a health endpoint until it answers or the timeout hits.
func waitHealthy(ctx context.Context, url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not become healthy within %s", url, timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// portOf returns the port of a listen address, or 0.
func portOf(listen string) int {
	_, port, ok := strings.Cut(listen, ":")
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return 0
	}
	return n
}

// endpointOf turns a listen address into a loopback URL.
func endpointOf(listen string) string {
	host, port, ok := strings.Cut(listen, ":")
	if !ok {
		return "http://" + listen
	}
	if host == "" || host == "0.0.0.0" || host == "[::]" {
		host = "127.0.0.1"
	}
	return "http://" + host + ":" + port
}

// loadOptional loads a YAML file when it exists.
func loadOptional(path string, dst any) error {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	return config.Load(path, dst)
}
