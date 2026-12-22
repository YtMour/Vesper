// Command vesper-rootd is the Vesper root Helper (ADR-0011): a root process
// on a UDS that executes fixed typed ops on behalf of the low-privilege
// agent, checks SO_PEERCRED against a whitelist, and writes the JSONL audit
// trail the agent tailer forwards to central.
//
// P1 scope: canary.whoami + audit trail + peer whitelist. Destructive ops,
// lanes (InvokeStream pty) and the installer land with later chunks.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"google.golang.org/grpc"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/rootd"
)

// Version is set at build time (-ldflags).
var Version = "dev"

func main() {
	var (
		sock     = flag.String("sock", envOr("VESPER_ROOTD_SOCK", "/run/vesper/root.sock"), "UDS path")
		auditDir = flag.String("audit-dir", envOr("VESPER_ROOTD_AUDIT_DIR", "/var/lib/vesper/rootd/audit"), "audit JSONL directory")
		allowed  = flag.String("allowed-uids", envOr("VESPER_ROOTD_ALLOWED_UIDS", ""), "comma-separated peer uid:gid whitelist (empty = any)")
		rotation = flag.Int64("rotation-bytes", rootd.DefaultRotationBytes, "JSONL rotation size")
		reserve  = flag.Int64("reserve-bytes", rootd.DefaultReserveBytes, "minimum free bytes before audit_capacity")
		logLevel = flag.String("log-level", envOr("VESPER_ROOTD_LOG_LEVEL", "info"), "debug|info|warn|error")
	)
	flag.Parse()

	level := slog.LevelInfo
	switch strings.ToLower(*logLevel) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	rootd.HelperVersion = Version

	audit, err := rootd.NewAuditWriter(*auditDir, *rotation, *reserve)
	if err != nil {
		slog.Error("audit writer", "error", err)
		os.Exit(1)
	}
	defer audit.Close()

	reg := rootd.NewRootRegistry()
	if err := rootd.RegisterCanary(reg); err != nil {
		slog.Error("canary register", "error", err)
		os.Exit(1)
	}

	allowedUIDs := splitNonEmpty(*allowed)
	srv := rootd.NewServer(reg, audit, allowedUIDs)

	// UDS listener (AF_UNIX; grpc "unix://" target on the client side).
	if err := os.MkdirAll(filepath.Dir(*sock), 0o755); err != nil {
		slog.Error("sock dir", "error", err)
		os.Exit(1)
	}
	os.Remove(*sock) // stale socket from a previous run
	lis, err := net.Listen("unix", *sock)
	if err != nil {
		slog.Error("listen", "error", err)
		os.Exit(1)
	}
	// 0660 root:vesper-agent in production; group chown lands with the
	// installer (P1 dev: agent runs as the same user).
	if err := os.Chmod(*sock, 0o660); err != nil {
		slog.Warn("sock chmod", "error", err)
	}

	grpcSrv := grpc.NewServer()
	vespercv1.RegisterPrivilegedServiceServer(grpcSrv, srv)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		grpcSrv.GracefulStop()
	}()

	gen, seq := audit.Cursor()
	slog.Info("vesper-rootd starting",
		"version", Version, "sock", *sock, "audit_dir", *auditDir,
		"gen", gen, "seq", seq, "ops", reg.Names(), "allowed_uids", allowedUIDs)
	if err := grpcSrv.Serve(lis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		slog.Error("serve", "error", err)
		os.Exit(1)
	}
	slog.Info("vesper-rootd stopped")
}

func splitNonEmpty(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
