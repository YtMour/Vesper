// Command vesper-agent runs in two modes from one binary (ADR-0011):
//
//	serve      — low-privilege main process (user vesper-agent, nologin shell)
//	root-serve — privileged Helper ("vesper-rootd"), UDS /run/vesper/root.sock
//
// P1 skeleton: mode dispatch + uid gate + config + three SQLite stores.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"runtime"

	"github.com/vesper/vesper/backend/agent/internal/config"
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
		fmt.Fprintf(os.Stderr, "unknown mode %q (want serve|root-serve)\n", mode)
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
