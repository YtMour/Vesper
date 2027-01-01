// Command vesper-central is the Vesper control plane server.
//
// P1 skeleton: config + PostgreSQL open/migrate + PKI bootstrap (CA +
// server leaf) + gRPC enrollment listener + REST health/enrollment routes.
// AgentService (mTLS control plane), task dispatcher and the full REST API
// land with their own commits.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/config"
	"github.com/vesper/vesper/backend/central/internal/controlplane"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/enrollment"
	"github.com/vesper/vesper/backend/central/internal/eventbus"
	"github.com/vesper/vesper/backend/central/internal/grpcsrv"
	"github.com/vesper/vesper/backend/central/internal/metricsingest"
	"github.com/vesper/vesper/backend/central/internal/pki"
	"github.com/vesper/vesper/backend/central/internal/server"
	"github.com/vesper/vesper/backend/central/internal/taskengine"
	"github.com/vesper/vesper/backend/central/internal/terminal"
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

	// Database.
	d, err := db.Open(cfg.PGDSN, level)
	if err != nil {
		return fmt.Errorf("db: %w", err)
	}
	slog.Info("database ready")

	// PKI: CA bootstrap (first boot generates, later boots load) + enrollment.
	ca, created, err := pki.EnsureCA(cfg.PKIDir)
	if err != nil {
		return fmt.Errorf("pki: %w", err)
	}
	if created {
		slog.Info("agent CA generated", "dir", cfg.PKIDir, "fingerprint", pki.Fingerprint(ca.Cert.Raw))
	}
	enrollSvc := enrollment.New(d, ca, cfg.EnrollmentTokenTTL, pki.LeafValidity)

	// Control plane: per-agent stream registry + AgentService.Stream.
	reg := controlplane.NewRegistry()
	cpSvc := controlplane.New(d, reg)
	// Task C: per-RPC peer chain re-verification against the agent CA.
	cpSvc.SetCA(ca)
	// Task F5: re-enrollment supersedes the old cert and kicks its live stream.
	enrollSvc.SetKickAgent(cpSvc.KickAgent)

	// Task engine: creation/dispatch/state machine + journal reconcile.
	taskEng := taskengine.New(d, reg)
	cpSvc.SetTaskHandler(taskEng)

	// Terminal (M2.11, ADR-0005): lease + WS bridge + five-way close.
	termSvc := terminal.New(d, reg)
	cpSvc.SetTerminalHandler(termSvc)

	// Metrics ingest (ADR-0006 P1): batch insert + retention sweep.
	metricsIng := metricsingest.New(d)
	metricsIng.Retention = cfg.MetricsRetention
	cpSvc.SetMetrics(metricsIng)

	// SSE event bus: controlplane + taskengine publish, REST /events serves.
	bus := eventbus.New()
	cpSvc.SetBus(bus)
	taskEng.SetBus(bus)

	// Web auth: builtin roles/permissions + bootstrap admin (SECURITY_DESIGN §4).
	authSvc := authsvc.New(d, cfg.SessionTTL, false)
	if err := authSvc.SeedBuiltin(cfg.AdminName, cfg.AdminPassword); err != nil {
		return fmt.Errorf("auth seed: %w", err)
	}

	// gRPC: enrollment + control plane; AgentService enforces mTLS peer certs.
	// VESPER_GRPC_PUBLIC_SAN adds public IP/DNS SANs to the server leaf so
	// remote agents can verify central (task B); the listen address and the
	// SAN set are independent configuration.
	grpcSrv, err := grpcsrv.New(cfg.PKIDir, ca, enrollSvc, cpSvc, cfg.GrpcPublicSAN)
	if err != nil {
		return fmt.Errorf("grpc server: %w", err)
	}
	rawLis, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("grpc listen: %w", err)
	}
	// Task C: bound the resource cost of unauthenticated connections on the
	// public listener (10 conn/s, burst 32; dropped accepts are logged).
	grpcLis := grpcsrv.NewRateLimitedListener(rawLis, 10, 32)
	grpcErrCh := make(chan error, 1)
	go func() {
		slog.Info("grpc listening", "addr", cfg.GRPCAddr)
		if err := grpcSrv.Serve(grpcLis); err != nil {
			grpcErrCh <- fmt.Errorf("grpc serve: %w", err)
		}
	}()

	// REST: auth + full API surface + SSE.
	srv := server.New(d, enrollSvc, taskEng, authSvc, bus)
	// Task B (M2.1.2-A.1): revoke-cert kicks the live stream (the Hello
	// cert-status gate guards reconnects only).
	srv.SetKickAgent(cpSvc.KickAgent)
	srv.SetTerminal(termSvc)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	taskEng.StartSweeper(ctx)
	termSvc.StartSweeper(ctx)
	go func() {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				_, _ = metricsIng.Sweep(ctx) // best-effort retention sweep
				// Task F4: superseded certs older than the 24h grace flip to
				// revoked (idempotent; flips records, never deletes them).
				if _, err := enrollSvc.SweepSuperseded(ctx, enrollment.SupersedeGrace); err != nil {
					slog.Warn("superseded sweep failed", "error", err)
				}
			}
		}
	}()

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
	case err := <-grpcErrCh:
		return err
	case <-ctx.Done():
		slog.Info("shutting down")
		srv.Shutdown()
		grpcSrv.GracefulStop()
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
