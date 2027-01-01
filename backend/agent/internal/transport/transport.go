// Package transport is the agent side of the control stream (ADR-0001):
// mTLS dial with the enrolled identity, Hello handshake, heartbeat ticker,
// dispatch consumption and reconnect with exponential backoff.
//
// Rejection semantics: a HelloAck{accepted:false} is fatal for the reconnect
// loop (cert revoked / agent_id mismatch / unknown agent) — retrying a
// revoked cert with the same key just burns the connection. Transport
// errors (network) reconnect with backoff.
package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// Options configures the transport.
type Options struct {
	CentralAddr string
	CertFile    string // agent.pem
	KeyFile     string // agent.key
	CAFile      string // ca.pem
	AgentID     string
	// AgentIDFn re-reads the agent identity from the local store on every
	// probe (M2.1.2-A.1 task A): a completed re-enrollment rewrites both the
	// certificate and the store meta, and the running process must pick the
	// new identity up without a restart. nil = use AgentID (static).
	AgentIDFn      func() (string, error)
	AgentVersion   string
	HeartbeatEvery time.Duration
	// DispatchQueue is the buffered dispatch channel size.
	DispatchQueue int
}

func (o *Options) withDefaults() {
	if o.HeartbeatEvery <= 0 {
		o.HeartbeatEvery = 30 * time.Second
	}
	if o.DispatchQueue <= 0 {
		o.DispatchQueue = 64
	}
}

// RejectedError: central rejected the Hello (cert revoked, id mismatch,
// unknown agent). Fatal for the reconnect loop.
type RejectedError struct{ Reason string }

func (e *RejectedError) Error() string { return "transport: hello rejected: " + e.Reason }

// IsRejected reports a fatal Hello rejection.
func IsRejected(err error) bool {
	var re *RejectedError
	return errors.As(err, &re)
}

// New builds a transport from options.
func New(opts Options) *Transport {
	return &Transport{opts: opts}
}

// Transport runs the control stream.
type Transport struct {
	opts Options

	// Sender is the thread-safe send handle the executor writes through.
	// runOnce installs the live stream into it after HelloAck.
	Sender *StreamSender

	// JournalSeq reports the agent's last persisted journal sequence
	// (nil = 0). Set by the task/journal commit.
	JournalSeq func() int64
	// JournalReader resends journal entries after ReconcileRequest
	// (nil = empty batch). Set by the task/journal commit.
	JournalReader func(fromSeq int64, limit int) (entries []*vespercv1.JournalEntry, latest int64, err error)
	// OnDispatch handles one dispatched task (nil = log + internal reject).
	OnDispatch func(ctx context.Context, task *vespercv1.DispatchTask)
	// OnCancel handles a task cancellation (nil = log only).
	OnCancel func(task *vespercv1.CancelTask)
	// OnTerminal receives central TerminalControl payloads (terminal lanes, M2.11).
	OnTerminal func(*vespercv1.TerminalControl)
	// OnMetricsAck routes a MetricsAck to the metrics flusher (nil = ignore).
	OnMetricsAck func(batchSeq int64, accepted bool, errMsg string)
	// OnAuditAck routes an AuditAck to the rootd audit tailer (nil = ignore;
	// marker #11: failed_seqs rewinds the tailer offset for re-ship).
	OnAuditAck func(ack *vespercv1.AuditAck)
	// Inventory feeds heartbeat fields (nil = zeros; metrics commit fills).
	Inventory func() (load1, memUsedPct, diskUsedPct float64, memTotal, diskTotal int64)
	// HelperState feeds heartbeat/helper fields (nil = unhealthy/unknown).
	HelperState func() (healthy bool, version string)
	// AuditCursor reports the last shipped rootd audit position (gen, seq);
	// central uses it as the agent's consumed watermark (nil = unknown).
	AuditCursor func() (gen, seq int64)
	// AuditStats reports the rootd audit observability snapshot (read from
	// audit_state.json): usage bytes, reserve watermark, dropped events,
	// write failures, truncated generations, reserve-exhausted flag.
	// nil = zeros (unknown).
	AuditStats func() (usageBytes, reserveWritten, droppedEvents, writeFailures, truncatedGens int64, reserveExhausted bool)
}

// Run connects and serves the control stream until ctx ends or the server
// rejects the Hello.
func (t *Transport) Run(ctx context.Context) error {
	t.opts.withDefaults()
	hostname, _ := os.Hostname()
	bootTime := time.Now().Unix()

	backoff := time.Second
	for {
		connected := time.Now()
		err := t.runOnce(ctx, hostname, bootTime)
		if ctx.Err() != nil {
			return nil
		}
		// Permanent auth rejections (task E / F6): revoked, superseded,
		// identity mismatch, unknown agent. Retrying at wire speed burns
		// connections — and under systemd Restart=always a fatal return
		// turned a rejection into a crash loop. Stay in the process and
		// probe on a slow cadence: runOnce reloads cert/key from disk, so a
		// completed re-enrollment is picked up without a restart.
		if IsRejected(err) {
			slog.Error("control stream rejected — re-enrollment required",
				"reason", rejectReason(err), "agent_id", t.resolveAgentID(),
				"probe_in", rejectedProbeInterval)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(rejectedProbeInterval):
			}
			continue
		}
		// Cert expired at the TLS layer: the agent cannot fix this alone —
		// same slow probe cadence, loud log, recovery = re-enroll (task E).
		if isCertExpiredErr(err) {
			slog.Error("agent certificate expired — re-enrollment required",
				"cert", t.opts.CertFile, "probe_in", rejectedProbeInterval)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(rejectedProbeInterval):
			}
			continue
		}
		if err != nil {
			slog.Error("control stream error", "error", err)
		}
		// A stream that lived a while resets the backoff.
		if time.Since(connected) > time.Minute {
			backoff = time.Second
		}
		slog.Info("reconnecting", "in", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

// rejectedProbeInterval is the slow re-probe cadence after a permanent auth
// rejection or cert expiry (task E): no crash loop, no hot retry, and a
// completed re-enrollment recovers on the next probe (runOnce reloads the
// key material from disk every iteration).
const rejectedProbeInterval = 5 * time.Minute

// rejectReason extracts the HelloAck reject reason from a RejectedError.
func rejectReason(err error) string {
	var re *RejectedError
	if errors.As(err, &re) {
		return re.Reason
	}
	return "unknown"
}

// isCertExpiredErr reports whether err is an x509 expiry (typed or, through
// gRPC status wrapping, textual).
func isCertExpiredErr(err error) bool {
	if err == nil {
		return false
	}
	var ci x509.CertificateInvalidError
	if errors.As(err, &ci) {
		return ci.Reason == x509.Expired
	}
	msg := err.Error()
	return strings.Contains(msg, "certificate expired") || strings.Contains(msg, "has expired")
}

// resolveAgentID returns the current agent identity: AgentIDFn when set
// (re-read from the store per probe — task A.1), else the static AgentID.
// A store read failure falls back to the static value (the previous probe's
// identity is still the best guess until the store answers again).
func (t *Transport) resolveAgentID() string {
	if t.opts.AgentIDFn != nil {
		if id, err := t.opts.AgentIDFn(); err == nil && id != "" {
			return id
		}
	}
	return t.opts.AgentID
}

func (t *Transport) runOnce(ctx context.Context, hostname string, bootTime int64) error {
	cert, err := tls.LoadX509KeyPair(t.opts.CertFile, t.opts.KeyFile)
	if err != nil {
		return err
	}
	agentID := t.resolveAgentID()
	caPEM, err := os.ReadFile(t.opts.CAFile)
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return errors.New("transport: no certs in CA file")
	}
	// No ServerName override: verify against the dial target (IP or DNS),
	// which is what the server leaf cert is provisioned for.
	creds := credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		MinVersion:   tls.VersionTLS12,
	})
	conn, err := grpc.NewClient(t.opts.CentralAddr,
		grpc.WithTransportCredentials(creds),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                30 * time.Second,
			Timeout:             10 * time.Second,
			PermitWithoutStream: false,
		}),
	)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	client := vespercv1.NewAgentServiceClient(conn)
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	st, err := client.Stream(streamCtx)
	if err != nil {
		return err
	}

	// Hello.
	journalSeq := int64(0)
	if t.JournalSeq != nil {
		journalSeq = t.JournalSeq()
	}
	hello := &vespercv1.Hello{
		AgentId:      agentID,
		AgentVersion: t.opts.AgentVersion,
		Hostname:     hostname,
		JournalSeq:   journalSeq,
		BootTime:     bootTime,
	}
	if t.HelperState != nil {
		hello.HelperHealthy, hello.HelperVersion = t.HelperState()
	}
	if err := st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Hello{Hello: hello}}); err != nil {
		return err
	}

	// HelloAck with a deadline.
	type ackRes struct {
		msg *vespercv1.CentralMessage
		err error
	}
	ackCh := make(chan ackRes, 1)
	go func() {
		m, err := st.Recv()
		ackCh <- ackRes{m, err}
	}()
	var ackMsg *vespercv1.CentralMessage
	select {
	case r := <-ackCh:
		if r.err != nil {
			return r.err
		}
		ackMsg = r.msg
	case <-time.After(15 * time.Second):
		return errors.New("transport: HelloAck deadline exceeded")
	case <-streamCtx.Done():
		return streamCtx.Err()
	}
	ack := ackMsg.GetHelloAck()
	if ack == nil {
		return errors.New("transport: first central message is not HelloAck")
	}
	if !ack.Accepted {
		return &RejectedError{Reason: ack.RejectReason}
	}
	// Install the live stream into the executor's sender.
	if t.Sender != nil {
		t.Sender.mu.Lock()
		t.Sender.st = st
		t.Sender.mu.Unlock()
		defer func() {
			t.Sender.mu.Lock()
			t.Sender.st = nil
			t.Sender.mu.Unlock()
		}()
	}
	slog.Info("control stream established",
		"central", t.opts.CentralAddr, "agent_id", t.opts.AgentID,
		"journal_seq_synced", ack.JournalSeqSynced,
	)

	// Heartbeat ticker.
	hbCtx, hbCancel := context.WithCancel(streamCtx)
	defer hbCancel()
	go t.heartbeatLoop(hbCtx, st)

	// Dispatch consumer.
	dispatch := make(chan *vespercv1.DispatchTask, t.opts.DispatchQueue)
	go t.dispatchLoop(streamCtx, st, dispatch)

	// Receive loop.
	for {
		msg, err := st.Recv()
		if err != nil {
			return err // network: reconnect
		}
		switch p := msg.GetPayload().(type) {
		case *vespercv1.CentralMessage_Dispatch:
			select {
			case dispatch <- p.Dispatch:
			default:
				slog.Warn("dispatch queue full", "task_id", p.Dispatch.GetTaskId())
			}
		case *vespercv1.CentralMessage_Reconcile:
			t.resendJournal(st, p.Reconcile.GetFromSeq())
		case *vespercv1.CentralMessage_Cancel:
			if t.OnCancel != nil {
				t.OnCancel(p.Cancel)
			} else {
				slog.Info("cancel (no engine)", "task_id", p.Cancel.GetTaskId(), "actor", p.Cancel.GetActor())
			}
		case *vespercv1.CentralMessage_MetricsAck:
			if t.OnMetricsAck != nil {
				t.OnMetricsAck(p.MetricsAck.GetBatchSeq(), p.MetricsAck.GetAccepted(), p.MetricsAck.GetError())
			}
		case *vespercv1.CentralMessage_AuditAck:
			// Marker #11: the ack confirms persistence — failed_seqs (if
			// any) rewind the tailer offset so the window re-ships.
			if t.OnAuditAck != nil {
				t.OnAuditAck(p.AuditAck)
			}
		case *vespercv1.CentralMessage_Terminal:
			if t.OnTerminal != nil {
				t.OnTerminal(p.Terminal)
			}
		case *vespercv1.CentralMessage_HelloAck:
			// Re-ack on a live stream: ignore.
		}
	}
}

func (t *Transport) heartbeatLoop(ctx context.Context, st vespercv1.AgentService_StreamClient) {
	tick := time.NewTicker(t.opts.HeartbeatEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		hb := &vespercv1.Heartbeat{Ts: time.Now().Unix()}
		if t.Inventory != nil {
			hb.Load1, hb.MemUsedPct, hb.DiskUsedPct, hb.MemTotalBytes, hb.DiskTotalBytes = t.Inventory()
		}
		if t.HelperState != nil {
			hb.HelperHealthy, hb.HelperVersion = t.HelperState()
		}
		if t.AuditCursor != nil {
			if g, s := t.AuditCursor(); g > 0 {
				hb.AuditCursor = &vespercv1.AuditCursor{Gen: g, Seq: s}
			}
		}
		if t.AuditStats != nil {
			usage, reserveW, dropped, wFail, truncGens, exhausted := t.AuditStats()
			hb.AuditCapacityBytes = usage
			hb.AuditReserveBytes = reserveW
			hb.AuditDroppedEventsTotal = dropped
			hb.AuditWriteFailuresTotal = wFail
			hb.AuditTruncatedGenerationsTotal = truncGens
			if exhausted {
				hb.AuditReserveBytes = -1 // sentinel: reserve exhausted
			}
		}
		if err := st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Heartbeat{Heartbeat: hb}}); err != nil {
			return // stream dying; recv loop will report
		}
	}
}

func (t *Transport) dispatchLoop(ctx context.Context, st vespercv1.AgentService_StreamClient, tasks <-chan *vespercv1.DispatchTask) {
	for {
		select {
		case <-ctx.Done():
			return
		case task, ok := <-tasks:
			if !ok {
				return
			}
			if t.OnDispatch != nil {
				t.OnDispatch(ctx, task)
				continue
			}
			// No task engine wired yet: acknowledge so central leaves the
			// task in a terminal state instead of retrying forever.
			slog.Info("dispatch (no engine)", "task_id", task.GetTaskId(), "op", task.GetOp())
			ack := &vespercv1.TaskAck{
				TaskId:       task.GetTaskId(),
				Accepted:     false,
				RejectReason: "internal",
				Ts:           time.Now().Unix(),
			}
			if err := st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Ack{Ack: ack}}); err != nil {
				return
			}
		}
	}
}

func (t *Transport) resendJournal(st vespercv1.AgentService_StreamClient, fromSeq int64) {
	batch := &vespercv1.JournalBatch{FromSeq: fromSeq}
	if t.JournalReader != nil {
		entries, latest, err := t.JournalReader(fromSeq, 500)
		if err != nil {
			slog.Error("journal read for reconcile", "from_seq", fromSeq, "error", err)
			return
		}
		batch.Entries = entries
		batch.LatestSeq = latest
		batch.Complete = true
	}
	if err := st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_JournalBatch{JournalBatch: batch}}); err != nil {
		slog.Error("journal resend", "error", err)
	}
}

// StreamSender is a thread-safe handle to the live agent stream, shared with
// the executor (which sends TaskAck/TaskResult outside the recv loop).
type StreamSender struct {
	mu sync.Mutex
	st vespercv1.AgentService_StreamClient
}

// Send delivers one message; ErrNoLiveStream when the stream is down.
func (s *StreamSender) Send(m *vespercv1.AgentMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st == nil {
		return errors.New("transport: no live stream")
	}
	return s.st.Send(m)
}
