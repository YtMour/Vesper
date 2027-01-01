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
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/config"
	"github.com/vesper/vesper/backend/agent/internal/enrollcli"
	"github.com/vesper/vesper/backend/agent/internal/executor"
	"github.com/vesper/vesper/backend/agent/internal/journal"
	"github.com/vesper/vesper/backend/agent/internal/metrics"
	"github.com/vesper/vesper/backend/agent/internal/opregistry"
	"github.com/vesper/vesper/backend/agent/internal/ops"
	"github.com/vesper/vesper/backend/agent/internal/rootd"
	"github.com/vesper/vesper/backend/agent/internal/agentterm"
	"github.com/vesper/vesper/backend/agent/internal/rootdclient"
	"github.com/vesper/vesper/backend/agent/internal/store"
	"github.com/vesper/vesper/backend/agent/internal/transport"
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

	// D11: vesper-rootd is an alias copy of the agent binary — argv[0]
	// basename picks the root-serve mode; an explicit subcommand wins.
	// (TrimSuffix: Windows argv[0] carries .exe.)
	mode := "serve"
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "vesper-rootd" {
		mode = "root-serve"
	}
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
		defer func() { _ = stores.Close() }()
		slog.Info("stores ready", "dbs", "vesper/task/metrics")

		// Identity: enrolled agent_id + central address from meta.
		agentID, err := stores.MetaGet("agent_id")
		if err != nil {
			slog.Error("meta read", "error", err)
			os.Exit(1)
		}
		if agentID == "" {
			slog.Error("not enrolled", "hint", "run: vesper-agent enroll -central <addr> -token <token> [-ca <ca.pem>]")
			os.Exit(1)
		}
		centralAddr := cfg.CentralAddr
		if metaAddr, _ := stores.MetaGet("central_addr"); metaAddr != "" {
			centralAddr = metaAddr
		}

		tp := transport.New(transport.Options{
			CentralAddr: centralAddr,
			CertFile:    filepath.Join(cfg.DataDir, "agent.pem"),
			KeyFile:     filepath.Join(cfg.DataDir, "agent.key"),
			CAFile:      filepath.Join(cfg.DataDir, "ca.pem"),
			AgentID:     agentID,
			// Task A.1: re-read the identity per probe so a completed
			// re-enrollment (new cert + new store meta) recovers the
			// running process without a restart.
			AgentIDFn:      func() (string, error) { return stores.MetaGet("agent_id") },
			AgentVersion:   Version,
			HeartbeatEvery: cfg.HeartbeatInterval,
		})

		// Task engine: journal + op registry + executor wired into transport.
		jr := journal.New(stores.Vesper)
		opreg := opregistry.New()
		ops.RegisterAll(opreg, Version)
		sender := &transport.StreamSender{}
		ex := executor.New(opreg, jr, stores, sender, Version, 8)
		tp.Sender = sender
		tp.JournalSeq = func() int64 {
			s, _ := jr.LastSeq()
			return s
		}
		tp.JournalReader = jr.ReadFrom
		tp.OnDispatch = func(ctx context.Context, task *vespercv1.DispatchTask) {
			ex.Handle(ctx, task)
		}
		slog.Info("ops registered", "ops", opreg.Names())

		// Metrics pipeline (ADR-0006 P1): collector samples into the
		// metrics.db ring; the flusher ships batches through the live stream
		// (retry on failure, central dedups on replay).
		coll := metrics.NewCollector(stores.Metrics, cfg.MetricsInterval)
		flusher := metrics.NewFlusher(stores.Metrics, sender, cfg.MetricsBatchInterval)
		tp.OnMetricsAck = flusher.OnAck
		tp.Inventory = func() (load1, memUsedPct, diskUsedPct float64, memTotal, diskTotal int64) {
			latest := func(metric string) float64 {
				var v float64
				_ = stores.Metrics.QueryRow(
					`SELECT value FROM samples WHERE metric = ? ORDER BY ts DESC LIMIT 1`, metric).Scan(&v)
				return v
			}
			return latest("load.load1"), latest("mem.used_pct"), latest("disk.used_pct"),
				int64(latest("mem.total_bytes")), int64(latest("disk.total_bytes"))
		}

		// Root Helper lane (ADR-0011): canary op routed through the UDS
		// client; rootd's JSONL audit trail is tailer-forwarded to central.
		_ = opreg.Register(&opregistry.Spec{
			Name: "canary.whoami", ParamsProto: &vespercv1.CanaryWhoamiRequest{},
			ResultProto: &vespercv1.CanaryWhoamiResponse{}, Risk: "read", Privilege: "root",
		})
		_ = opreg.Register(&opregistry.Spec{
			Name: "canary.mark", ParamsProto: &vespercv1.CanaryMarkRequest{},
			ResultProto: &vespercv1.CanaryMarkResponse{}, Risk: "destructive", Privilege: "root",
		})
		rootdCli := rootdclient.New(cfg.RootdSock)
		ex.SetRootd(rootdCli)

		// Terminal lanes (M2.11, ADR-0005): central TerminalControl →
		// rootd InvokeStream; rootd frames batch back up the control stream.
		termBridge := agentterm.New(
			func(ctx context.Context) (agentterm.Stream, error) { return rootdCli.InvokeStream(ctx) },
			sender.Send,
		)
		tp.OnTerminal = termBridge.Handle
		defer termBridge.Close()
		tailer := rootd.NewAuditTailer(cfg.RootdAuditDir, stores, sender, 5*time.Second)
		tp.OnAuditAck = tailer.HandleAuditAck

		srvCtx, srvCancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer srvCancel()
		tp.HelperState = func() (bool, string) {
			return rootdCli.Healthy(srvCtx)
		}
		tp.AuditCursor = tailer.Cursor
		// Rootd observability: read audit_state.json (rootd writes it after
		// every destructive op / capacity event) into heartbeat fields.
		tp.AuditStats = func() (usageBytes, reserveWritten, droppedEvents, writeFailures, truncatedGens int64, reserveExhausted bool) {
			b, err := os.ReadFile(filepath.Join(cfg.RootdAuditDir, "audit_state.json"))
			if err != nil {
				return 0, 0, 0, 0, 0, false
			}
			var snap rootd.StateSnapshot
			if json.Unmarshal(b, &snap) != nil {
				return 0, 0, 0, 0, 0, false
			}
			return snap.UsageBytes, snap.ReserveWritten, snap.DroppedEvents,
				snap.WriteFailures, snap.TruncatedGensTotal, snap.ReserveExhausted
		}
		go coll.Run(srvCtx)
		go flusher.Run(srvCtx)
		go tailer.Run(srvCtx)
		slog.Info("control plane starting", "central", centralAddr, "agent_id", agentID)
		if err := tp.Run(srvCtx); err != nil {
			slog.Error("control plane", "error", err)
			os.Exit(1)
		}
	case "root-serve":
		if runtime.GOOS != "windows" && os.Geteuid() != 0 && os.Getenv("VESPER_ROOTD_ALLOW_NONROOT") != "1" {
			// uid-0 gate with an explicit dev/CI escape hatch: the e2e journey
			// and CI runners start rootd as the unprivileged runner user
			// (the SO_PEERCRED whitelist remains the security boundary; this
			// gate is a process-level guard against accidental root daemons).
			slog.Error("root-serve requires uid 0 (VESPER_ROOTD_ALLOW_NONROOT=1 to override)")
			os.Exit(1)
		}
		// D11 single binary: the agent binary doubles as the root Helper
		// (vesper-agent root-serve). Config comes from the agent config;
		// VESPER_ROOTD_ALLOWED_UIDS overrides the peer whitelist;
		// VESPER_ROOTD_ADMISSION_QUOTA sets the audit budget (0 = 512MB).
		rootCtx, rootStop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer rootStop()
		quota, _ := strconv.ParseInt(os.Getenv("VESPER_ROOTD_ADMISSION_QUOTA"), 10, 64)
		if err := rootd.Run(rootCtx, rootd.RunConfig{
			Sock:           cfg.RootdSock,
			AuditDir:       cfg.RootdAuditDir,
			AllowedUIDs:    splitCSV(os.Getenv("VESPER_ROOTD_ALLOWED_UIDS")),
			AdmissionQuota: quota,
			DockerSocket:   os.Getenv("VESPER_ROOTD_DOCKER_SOCK"),
			Version:        Version,
		}); err != nil {
			slog.Error("root-serve", "error", err)
			os.Exit(1)
		}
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

// splitCSV splits a comma-separated list, dropping empty entries.
func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}
