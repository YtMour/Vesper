// Command vesper-agent runs in two modes from one binary (ADR-0011):
//
//	serve      — low-privilege main process (user vesper-agent, nologin shell)
//	root-serve — privileged Helper ("vesper-rootd"), UDS /run/vesper/root.sock
//
// P1 skeleton: mode dispatch + uid gate + structured logging bootstrap.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"runtime"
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

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	switch mode {
	case "serve":
		slog.Info("vesper-agent starting", "mode", mode, "version", Version)
	case "root-serve":
		// Helper requires uid 0 on Linux; skipped on non-unix dev hosts.
		if runtime.GOOS != "windows" && os.Geteuid() != 0 {
			slog.Error("root-serve requires uid 0")
			os.Exit(1)
		}
		slog.Info("vesper-rootd starting", "mode", mode, "version", Version)
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q (want serve|root-serve)\n", mode)
		os.Exit(2)
	}
	// Skeleton: control plane / UDS wiring lands with their own commits.
	slog.Info("skeleton", "note", "not wired yet")
}