// Command vesper-central is the Vesper control plane server.
//
// P1 skeleton: config load + PostgreSQL open/migrate + health surface.
// gRPC control plane (AgentService/EnrollmentService), REST API and the
// task dispatcher land with their own commits.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/vesper/vesper/backend/central/internal/config"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/server"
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

	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	level := newLevel(cfg.LogLevel)
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})))

	slog.Info("vesper-central starting",
		"version", Version,
		"go", runtime.Version(),
		"rest_addr", cfg.RESTAddr,
		"grpc_addr", cfg.GRPCAddr,
	)

	d, err := db.Open(cfg.PGDSN, level)
	if err != nil {
		return fmt.Errorf("db: %w", err)
	}
	slog.Info("database ready", "migrated_tables", "22")

	srv := server.New(d)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		slog.Info("http listening", "addr", cfg.RESTAddr)
		if err := srv.Listen(cfg.RESTAddr); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("http: %w", err)
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		slog.Info("shutting down")
		srv.Shutdown()
		return nil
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
