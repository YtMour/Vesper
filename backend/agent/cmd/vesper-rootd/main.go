// Command vesper-rootd is the Vesper root Helper (ADR-0011): a root process
// on a UDS that executes fixed typed ops on behalf of the low-privilege
// agent, checks SO_PEERCRED against a whitelist, and writes the JSONL audit
// trail the agent tailer forwards to central.
//
// The agent binary exposes the same Helper as `vesper-agent root-serve`
// (D11 single-binary, dual-process); this command is the standalone entry.
//
// P1 scope: canary.whoami + audit trail + peer whitelist. Destructive ops,
// lanes (InvokeStream pty) and the installer land with later chunks.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/vesper/vesper/backend/agent/internal/rootd"
)

// Version is set at build time (-ldflags).
var Version = "dev"

func main() {
	var (
		sock     = flag.String("sock", envOr("VESPER_ROOTD_SOCK", "/run/vesper/root.sock"), "UDS path")
		auditDir = flag.String("audit-dir", envOr("VESPER_ROOTD_AUDIT_DIR", "/var/lib/vesper/rootd/audit"), "audit JSONL directory")
		fwDir    = flag.String("firewall-dir", envOr("VESPER_ROOTD_FIREWALL_DIR", ""), "firewall state directory (default: <audit-dir parent>/firewall)")
		fwPanel  = flag.String("firewall-panel-ports", envOr("VESPER_FW_PANEL_PORTS", "30081,30080,38443"), "firewall locked panel ports (comma separated)")
		cronLog  = flag.String("cron-log-dir", envOr("VESPER_CRON_LOG_DIR", "/var/log/vesper/cron"), "cronjob log directory")
		snapDir  = flag.String("snapshot-dir", envOr("VESPER_ROOTD_SNAPSHOT_DIR", ""), "snapshot backup root (default: <audit-dir parent>/backups)")
		allowed  = flag.String("allowed-uids", envOr("VESPER_ROOTD_ALLOWED_UIDS", ""), "comma-separated peer uid:gid whitelist (empty = any)")
		rotation = flag.Int64("rotation-bytes", rootd.DefaultRotationBytes, "JSONL rotation size")
		reserve  = flag.Int64("reserve-bytes", rootd.DefaultReserveBytes, "minimum free bytes before audit_capacity")
		// The root-serve path (vesper-agent root-serve) reads
		// VESPER_ROOTD_ADMISSION_QUOTA from the environment; the standalone
		// entry needs the same knob or a dedicated-instance test (F2 capacity
		// gradient) silently runs on the 512MB default.
		quotaEnv, _ = strconv.ParseInt(envOr("VESPER_ROOTD_ADMISSION_QUOTA", "0"), 10, 64)
		quota       = flag.Int64("admission-quota", quotaEnv, "audit budget bytes for the admission gate (0 = 512MB default)")
		logLevel    = flag.String("log-level", envOr("VESPER_ROOTD_LOG_LEVEL", "info"), "debug|info|warn|error")
		dockerSock  = flag.String("docker-sock", envOr("VESPER_ROOTD_DOCKER_SOCK", ""), "docker engine socket for the docker op family (empty = /var/run/docker.sock; rootd-only, M2.1)")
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

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	err := rootd.Run(ctx, rootd.RunConfig{
		Sock: *sock, AuditDir: *auditDir, AllowedUIDs: splitNonEmpty(*allowed),
		RotationBytes: *rotation, ReserveBytes: *reserve, AdmissionQuota: *quota,
		DockerSocket: *dockerSock, Version: Version,
		FirewallDir: *fwDir, PanelPorts: parsePorts(*fwPanel), CronLogDir: *cronLog,
		SnapshotDir: *snapDir,
	})
	if err != nil {
		slog.Error("rootd", "error", err)
		os.Exit(1)
	}
	slog.Info("vesper-rootd stopped")
}

func parsePorts(s string) []int {
	var out []int
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if n, err := strconv.Atoi(part); err == nil {
			out = append(out, n)
		}
	}
	return out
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
