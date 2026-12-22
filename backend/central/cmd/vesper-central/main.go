// Command vesper-central is the Vesper control plane server.
//
// P1 skeleton: version flag + structured logging bootstrap. The gRPC
// control-plane server (AgentService), enrollment server, REST API and
// PostgreSQL layer land with their own commits.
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
		fmt.Printf("vesper-central %s (%s %s/%s)\n", Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	slog.Info("vesper-central starting",
		"version", Version,
		"go", runtime.Version(),
	)
	// Skeleton: control plane wiring lands with the enrollment/control-plane commits.
	slog.Info("skeleton", "note", "control plane not wired yet")
}