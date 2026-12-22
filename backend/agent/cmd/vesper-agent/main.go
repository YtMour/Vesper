// Command vesper-agent runs in two modes from one binary (ADR-0011):
//
//	serve      — low-privilege main process (user vesper-agent, nologin shell)
//	root-serve — privileged Helper ("vesper-rootd"), UDS /run/vesper/root.sock
//	enroll     — one-shot enrollment (ADR-0002)
//
// P1 skeleton: mode dispatch + uid gate + config + three SQLite stores.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"time"

	"github.com/vesper/vesper/backend/agent/internal/config"
	"github.com/vesper/vesper/backend/agent/internal/enrollcli"
	"github.com/vesper/vesper/backend/agent/internal/store"
)

// Version is set at build time via -ldflags "-X main.Version=vX.Y.Z".
var Version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Printf("vesper-agent %s (%s %s/%s)\n", Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return
	}

	mode := "serve"
	if flag.NArg() > 0 {
		mode = flag.Arg(0)
	}

	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "error", err)
		os.Exit(1)
	}
	level := newLevel(cfg.LogLevel)
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})))

	switch mode {
	case "enroll":
		fs := flag.NewFlagSet("enroll", flag.ExitOnError)
		central := fs.String("central", "", "central gRPC address (host:port)")
		token := fs.String("token", "", "one-shot enrollment token")
		caFile := fs.String("ca", "", "pinned central CA file (optional)")
		dataDir := fs.String("data-dir", cfg.DataDir, "agent data dir")
		_ = fs.Parse(flag.Args()[1:])
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := enrollcli.Run(ctx, enrollcli.Options{
			CentralAddr: *central,
			Token:       *token,
			CAFile:      *caFile,
			DataDir:     *dataDir,
			Version:     Version,
		}); err != nil {
			slog.Error("enroll", "error", err)
			os.Exit(1)
		}
	case "serve":
		slog.Info("vesper-agent starting", "mode", mode, "version", Version, "data_dir", cfg.DataDir)
		stores, err := store.Open(cfg.DataDir)
		if err != nil {
			slog.Error("store open", "error", err)
			os.Exit(1)
		}
		defer stores.Close()
		slog.Info("stores ready", "dbs", "vesper/task/metrics")
		// Skeleton: transport/executor/metrics wiring lands with their commits.
		slog.Info("skeleton", "note", "control plane not wired yet")
	case "root-serve":
		if runtime.GOOS != "windows" && os.Geteuid() != 0 {
			slog.Error("root-serve requires uid 0")
			os.Exit(1)
		}
		slog.Info("vesper-rootd starting", "mode", mode, "version", Version, "sock", cfg.RootdSock)
		// Skeleton: UDS + SO_PEERCRED + audit pipeline land with the Helper commit.
		slog.Info("skeleton", "note", "helper not wired yet")
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q (want serve|root-serve|enroll)\n", mode)
		os.Exit(2)
	}
}

func newLevel(s string) slog.Leveler {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
