package rootd

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"

	"google.golang.org/grpc"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/composeops"
	"github.com/vesper/vesper/backend/agent/internal/cronjobops"
	"github.com/vesper/vesper/backend/agent/internal/dockerops"
	"github.com/vesper/vesper/backend/agent/internal/fileops"
	"github.com/vesper/vesper/backend/agent/internal/firewallops"
	"github.com/vesper/vesper/backend/agent/internal/procops"
	"github.com/vesper/vesper/backend/agent/internal/snapshotops"
	"github.com/vesper/vesper/backend/agent/internal/dbops"
	"github.com/vesper/vesper/backend/agent/internal/hostops"
	"github.com/vesper/vesper/backend/agent/internal/netops"
	"github.com/vesper/vesper/backend/agent/internal/nginxops"
	"github.com/vesper/vesper/backend/agent/internal/siteops"
	"github.com/vesper/vesper/backend/agent/internal/secops"
	"github.com/vesper/vesper/backend/agent/internal/sysinfoops"
)

// RunConfig configures the helper process.
type RunConfig struct {
	Sock          string   // UDS path
	AuditDir      string   // JSONL audit directory
	AllowedUIDs   []string // peer uid:gid whitelist (empty = any)
	RotationBytes int64
	ReserveBytes  int64
	// AdmissionQuota is the normal audit budget the admission gate judges
	// against (ADR-0011: 512MB default; 0 = default).
	AdmissionQuota int64
	// DockerSocket is the Engine socket rootd's docker ops drive
	// (M2.1; empty = /var/run/docker.sock). rootd-only: the agent process
	// never opens it. A missing socket does not stop rootd — the first op
	// answers docker_daemon_unavailable.
	DockerSocket string
	// SnapshotDir is the snapshot op family's backup root (M2.3;
	// empty = <audit dir's parent>/backups).
	SnapshotDir string
	// FirewallDir is the firewall op family's state directory (M2.3;
	// empty = <audit dir's parent>/firewall). PanelPorts are the ports
	// locked open beside SSH (empty = 30081/30080/38443).
	FirewallDir string
	PanelPorts  []int
	// CronDir is the cronjob state directory (M2.3; empty =
	// <audit dir's parent>/cronjobs). CronLogDir is where job logs land
	// (empty = /var/log/vesper/cron).
	CronDir    string
	CronLogDir string
	Version    string
}

// Run boots the root Helper: audit writer -> registry (canary) -> UDS
// listener -> PrivilegedService, serving until ctx ends. Both entry points
// (cmd/vesper-rootd and `vesper-agent root-serve`, ADR-0011 D11 single
// binary) delegate here.
func Run(ctx context.Context, cfg RunConfig) error {
	if cfg.Sock == "" {
		return errors.New("rootd: sock path required")
	}
	if cfg.AuditDir == "" {
		return errors.New("rootd: audit dir required")
	}
	if cfg.Version != "" {
		HelperVersion = cfg.Version
	}

	audit, err := NewAuditWriter(cfg.AuditDir, cfg.RotationBytes, cfg.ReserveBytes)
	if err != nil {
		return err
	}
	defer audit.Close()

	// Emergency Audit Reserve + admission gate (ADR-0011).
	reserve, err := NewReserveWriter(cfg.AuditDir, cfg.ReserveBytes)
	if err != nil {
		return err
	}
	defer func() { _ = reserve.Close() }()
	admission := NewAdmission(cfg.AdmissionQuota, audit.Usage)

	reg := NewRootRegistry()
	if err := RegisterCanary(reg); err != nil {
		return err
	}
	if err := RegisterCanaryMark(reg, cfg.AuditDir); err != nil {
		return err
	}
	// Docker op family (M2.1). The SDK client is lazy — no socket dial at
	// startup — so a host without Docker still boots and answers typed
	// errors per op.
	dockerSock := cfg.DockerSocket
	if dockerSock == "" {
		dockerSock = "/var/run/docker.sock"
	}
	dockerBackend, err := dockerops.NewSDKBackend(dockerSock)
	if err != nil {
		return err
	}
	if err := RegisterDockerOps(reg, dockerBackend); err != nil {
		return err
	}
	// Compose op family (M2.2): docker compose CLI v2 through the execx
	// argv lane + SDK label-filtered live discovery. Same lazy-socket
	// discipline as the docker family.
	composeBackend := composeops.NewExecBackend(dockerSock)
	if err := RegisterComposeOps(reg, composeBackend); err != nil {
		return err
	}
	// Firewall op family (M2.3): the declarative nftables table
	// "inet vesper_fw". State lives in its own rootd directory; no daemon
	// to dial, so it always registers.
	firewallDir := cfg.FirewallDir
	if firewallDir == "" {
		firewallDir = filepath.Join(filepath.Dir(cfg.AuditDir), "firewall")
	}
	firewallBackend := firewallops.NewNFTBackend(firewallDir, cfg.PanelPorts)
	if err := RegisterFirewallOps(reg, firewallBackend); err != nil {
		return err
	}
	// Cronjob op family (M2.3): jobs in rootd's state, rendered into
	// /etc/cron.d/vesper; the system cron is the scheduler.
	cronDir := cfg.CronDir
	if cronDir == "" {
		cronDir = filepath.Join(filepath.Dir(cfg.AuditDir), "cronjobs")
	}
	cronBackend := cronjobops.NewFileBackend(cronDir, "/etc/cron.d", cfg.CronLogDir)
	if err := RegisterCronjobOps(reg, cronBackend); err != nil {
		return err
	}
	// File manager op family (M2.3): the whole filesystem, root-level;
	// path discipline lives in fileops.ValidatePath (no state of its own).
	if err := RegisterFileOps(reg, fileops.NewOSBackend()); err != nil {
		return err
	}
	// Process & unit op family (M2.3): /proc walks, ss, systemctl JSON;
	// the lockout guards (panel/SSH/init) live in procops.
	if err := RegisterProcOps(reg, procops.NewSysBackend()); err != nil {
		return err
	}
	// Snapshot op family (M2.3): stamp dirs under the backup root, manifest
	// last; the MAC key lives beside them. Filesystem is the state.
	snapDir := cfg.SnapshotDir
	if snapDir == "" {
		snapDir = filepath.Join(filepath.Dir(cfg.AuditDir), "backups")
	}
	// Default include set: the agent state directory (the grandparent of
	// the audit dir — /var/lib/vesper under the standard layout), which
	// covers agent.db, the mTLS material AND rootd's own state; the engine
	// skips the snapshot root inside it. Plus /etc/vesper when present.
	defaultDirs := []string{filepath.Dir(filepath.Dir(cfg.AuditDir))}
	if _, err := os.Stat("/etc/vesper"); err == nil {
		defaultDirs = append(defaultDirs, "/etc/vesper")
	}
	if err := RegisterSnapshotOps(reg, snapshotops.NewFileBackend(snapDir, defaultDirs)); err != nil {
		return err
	}
	// Host-tools op family (M2.3): overview/disks/network/journal reads and
	// the clean write — all /proc and exec, all root.
	if err := RegisterSysinfoOps(reg, sysinfoops.NewSysBackend()); err != nil {
		return err
	}
	// Database op family (M2.3 batch 2): engine detection + databases/users/
	// create/drop/dump through the CLIs; dumps land beside the backups.
	dumpDir := filepath.Join(filepath.Dir(cfg.AuditDir), "dumps")
	if err := RegisterDatabaseOps(reg, dbops.NewDbBackend(dumpDir)); err != nil {
		return err
	}
	// Security op family (M2.3 batch 3): sshd_config parsing + validate/
	// reload/restart and fail2ban jail status + ban/unban — all root.
	if err := RegisterSecurityOps(reg, secops.NewSysBackend()); err != nil {
		return err
	}
	// Nginx op family (M2.3 batch 4, the site surface): status + vhost
	// parsing + test/reload/restart — all root.
	if err := RegisterNginxOps(reg, nginxops.NewSysBackend()); err != nil {
		return err
	}
	// Site op family (M2.3 batch 5, the site write surface): vhost
	// render + sites-available/enabled management. The unit carries a
	// ReadWritePaths drop-in for the two site dirs.
	if err := RegisterSiteOps(reg, siteops.NewSiteBackend()); err != nil {
		return err
	}
	// Network op family (M2.3 batch 9): netplan read + apply — all root.
	if err := RegisterNetworkOps(reg, netops.NewSysBackend()); err != nil {
		return err
	}
	// Host op family (M2.6 batch 2): hostname/timezone + apt sources —
	// all root.
	if err := RegisterHostOps(reg, hostops.NewSysBackend()); err != nil {
		return err
	}
	srv := NewServer(reg, audit, cfg.AllowedUIDs)
	srv.SetReserve(reserve)
	srv.SetAdmission(admission)

	// UDS listener (AF_UNIX on linux and windows).
	if err := os.MkdirAll(filepath.Dir(cfg.Sock), 0o755); err != nil {
		return err
	}
	_ = os.Remove(cfg.Sock) // stale socket from a previous run
	lis, err := net.Listen("unix", cfg.Sock)
	if err != nil {
		return err
	}
	// 0660 root:vesper-agent in production; group chown lands with the
	// installer (P1 dev: agent runs as the same user).
	if err := os.Chmod(cfg.Sock, 0o660); err != nil {
		slog.Warn("sock chmod", "error", err)
	}

	// ucredCreds carries the kernel peer identity (SO_PEERCRED on linux)
	// into peer.Peer.AuthInfo — the whitelist check in Invoke reads it
	// from there. Non-linux: plain insecure transport, no AuthInfo.
	grpcSrv := grpc.NewServer(grpc.Creds(ucredCreds{}))
	vespercv1.RegisterPrivilegedServiceServer(grpcSrv, srv)

	gen, seq := audit.Cursor()
	slog.Info("vesper-rootd starting",
		"version", HelperVersion, "sock", cfg.Sock, "audit_dir", cfg.AuditDir,
		"gen", gen, "seq", seq, "ops", reg.Names(), "allowed_uids", cfg.AllowedUIDs)

	errCh := make(chan error, 1)
	go func() {
		if err := grpcSrv.Serve(lis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			errCh <- err
			return
		}
		errCh <- nil
	}()
	select {
	case <-ctx.Done():
		grpcSrv.GracefulStop()
		return <-errCh
	case err := <-errCh:
		return err
	}
}
