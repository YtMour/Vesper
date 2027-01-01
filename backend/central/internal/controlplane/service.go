package controlplane

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/eventbus"
	"github.com/vesper/vesper/backend/central/internal/metricsingest"
	"github.com/vesper/vesper/backend/central/internal/pki"
	"gorm.io/datatypes"
)

// TaskHandler receives task lifecycle messages from agent streams. The task
// engine registers itself; nil means log-only (control-plane-only mode).
type TaskHandler interface {
	OnTaskAck(ctx context.Context, agentID string, ack *vespercv1.TaskAck)
	OnTaskProgress(ctx context.Context, agentID string, p *vespercv1.TaskProgress)
	OnTaskResult(ctx context.Context, agentID string, r *vespercv1.TaskResult)
	// OnJournalBatch applies replayed journal entries (crash recovery).
	OnJournalBatch(ctx context.Context, agentID string, batch *vespercv1.JournalBatch)
}

// Service implements AgentService.Stream.
type Service struct {
	vespercv1.UnimplementedAgentServiceServer
	db    *gorm.DB
	reg   *Registry
	tasks TaskHandler
	// metrics receives MetricsBatches (nil = ack without ingest).
	metrics *metricsingest.Service
	bus     *eventbus.Bus

	// PeerAgentID resolves the authenticated agent id from the stream context
	// (mTLS peer cert SAN). Overridable in tests (bufconn has no TLS).
	PeerAgentID func(ctx context.Context) (string, error)
	// RenewAfterSeconds is advertised in HelloAck (0 = no).
	RenewAfterSeconds int32

	// caCert is the agent CA certificate used to re-verify the mTLS peer
	// chain per-RPC (M2.1.2 task C). With ClientAuth=RequestClientCert the
	// TLS layer does not guarantee a verified client chain, so the Stream
	// handler re-verifies against this CA before trusting the SAN URI.
	// nil = verification skipped (test mode / not wired yet).
	caCert *x509.Certificate

	// term receives terminal frames/status reflux (M2.11); nil = no terminal.
	term TerminalHandler
}

// SetCA installs the agent CA for peer chain verification (task C).
func (s *Service) SetCA(ca *pki.CA) {
	if ca != nil {
		s.caCert = ca.Cert
	}
}

// KickAgent terminates the live stream of agentID (task F5: enrollment
// supersede calls this so the old certificate's stream dies immediately
// instead of surviving until its next drop).
func (s *Service) KickAgent(agentID, reason string) bool {
	if !s.reg.Kick(agentID) {
		return false
	}
	slog.Info("agent stream kicked", "agent_id", agentID, "reason", reason)
	return true
}

// New builds the control-plane service.
func New(d *gorm.DB, reg *Registry) *Service {
	return &Service{
		db:                d,
		reg:               reg,
		PeerAgentID:       PeerCertAgentID,
		RenewAfterSeconds: 30 * 24 * 3600, // 30 days, ADR-0002 rotation window
	}
}

// SetTaskHandler registers the task engine.
func (s *Service) SetTaskHandler(h TaskHandler) { s.tasks = h }

// SetMetrics registers the metrics ingest service.
func (s *Service) SetMetrics(m *metricsingest.Service) { s.metrics = m }

// SetBus installs the SSE fan-out bus (agent connect/disconnect events).
func (s *Service) SetBus(b *eventbus.Bus) { s.bus = b }

// TerminalHandler receives terminal lane reflux from agent streams (M2.11).
type TerminalHandler interface {
	OnFrames(agentID string, frames *vespercv1.TerminalFrames)
	OnStatus(agentID string, status *vespercv1.TerminalStatus)
}

// SetTerminalHandler wires the terminal service (main.go).
func (s *Service) SetTerminalHandler(h TerminalHandler) { s.term = h }

func (s *Service) publishBus(e eventbus.Event) {
	if s.bus != nil {
		s.bus.Publish(e)
	}
}

// Stream runs one agent control stream.
func (s *Service) Stream(st vespercv1.AgentService_StreamServer) error {
	ctx := st.Context()

	// 1. First message must be Hello.
	first, err := st.Recv()
	if err != nil {
		return nil // agent hung up before Hello
	}
	hello := first.GetHello()
	if hello == nil {
		return status.Error(codes.InvalidArgument, "first stream message must be Hello")
	}

	// 2. Identity: mTLS peer cert SAN (the authority); Hello.agent_id is an
	//    early-reject cross-check only.
	agentID, err := s.PeerAgentID(ctx)
	if err != nil {
		// No client cert (or none parseable): an unauthenticated TLS handshake
		// is not identity (task C) — log the peer address and reject.
		slog.Warn("stream unauthenticated: no peer cert identity",
			"remote", peerAddr(ctx), "error", err)
		return status.Errorf(codes.Unauthenticated, "peer certificate: %v", err)
	}
	// 2b. Chain re-verification (task C): with RequestClientCert the TLS layer
	// may hand over an *unverified* peer certificate (wrong-CA client). Verify
	// the chain against the agent CA before trusting the SAN URI identity.
	if s.caCert != nil {
		if err := s.verifyPeerChain(ctx); err != nil {
			slog.Warn("stream unauthenticated: peer cert chain",
				"remote", peerAddr(ctx), "cert_agent", agentID, "error", err)
			return status.Error(codes.Unauthenticated, "peer certificate chain not verified")
		}
	}
	if hello.AgentId != "" && hello.AgentId != agentID {
		// Security event (task E): the cert says X, the Hello claims Y.
		slog.Warn("hello agent_id mismatch",
			"cert_agent", agentID, "hello_agent", hello.AgentId, "remote", peerAddr(ctx))
		_ = st.Send(helloAck(false, "agent_id_mismatch", 0, s.RenewAfterSeconds))
		return nil
	}

	// 3. Agent row + current cert status. A superseded current cert rejects
	// too (task F5): after re-enrollment the old certificate must not open a
	// new stream — only the revoked/superseded pair is fatal, issued/rotated
	// pass. The 24h superseded sweep (task F4) later flips these to revoked.
	var agent db.Agent
	if err := s.db.Where("id = ?", agentID).First(&agent).Error; err != nil {
		slog.Warn("hello unknown agent", "agent_id", agentID, "remote", peerAddr(ctx))
		_ = st.Send(helloAck(false, "unknown_agent", 0, s.RenewAfterSeconds))
		return nil
	}
	if agent.CurrentCertID != nil {
		var cert db.AgentCertificate
		err := s.db.Where("id = ? AND status IN ?", *agent.CurrentCertID,
			[]string{"revoked", "superseded"}).First(&cert).Error
		if err == nil {
			reason := "cert_revoked"
			if cert.Status == "superseded" {
				reason = "cert_superseded"
			}
			slog.Warn("hello rejected: cert status",
				"agent_id", agentID, "cert_status", cert.Status, "remote", peerAddr(ctx))
			_ = st.Send(helloAck(false, reason, 0, s.RenewAfterSeconds))
			return nil
		}
	}

	// 4. Register (reconnect replaces the previous stream).
	h, old := s.reg.Register(agentID, 256)
	if old != nil {
		slog.Info("agent stream replaced", "agent_id", agentID)
		// Task B6 (M2.1.2-A.1): Register kicked the stale handle — its send
		// loop exits via the kick case and the stale stream unwinds through
		// the sendDone branch instead of lingering with a dead send path.
		// (No close(old.Send): the close-free lifecycle keeps Dispatch
		// senders race-free — see streamHandle docs.)
	}
	defer s.reg.Remove(agentID, h)

	// 5. DB presence: agent connected, server online.
	now := time.Now()
	agentUpd := map[string]any{
		"status":           "connected",
		"agent_version":    hello.AgentVersion,
		"protocol_version": 1,
	}
	if agent.StartedAt == nil {
		agentUpd["started_at"] = now
	}
	s.db.Model(&db.Agent{}).Where("id = ?", agentID).Updates(agentUpd)
	s.db.Model(&db.Server{}).Where("id = ?", agent.ServerID).Updates(map[string]any{
		"status":       "online",
		"last_seen_at": now,
	})
	slog.Info("agent connected",
		"agent_id", agentID, "hostname", hello.Hostname,
		"version", hello.AgentVersion, "journal_seq", hello.JournalSeq,
		"helper_healthy", hello.HelperHealthy,
	)
	s.publishBus(eventbus.Event{
		Type: "server.connected", Topic: "servers", ServerID: agent.ServerID,
		Payload: gin.H{"agent_id": agentID, "hostname": hello.Hostname},
	})

	// 6. HelloAck: central's journal anchor + renewal + server time.
	if err := st.Send(helloAck(true, "", agent.JournalSeqLast, s.RenewAfterSeconds)); err != nil {
		// The stream died right at handshake; the agent reconnects and retries.
		slog.Warn("helloAck send failed", "agent_id", agentID, "err", err)
	}

	// 7. Send loop: queued central -> wire. Exits on the kick channel
	// (replace / supersede / Remove) or a wire error. Send is never closed
	// (close-free lifecycle): a queued message into a dying handle sits in
	// the buffer until GC; delivery guarantee is journal/reconcile.
	sendDone := make(chan struct{})
	go func() {
		defer close(sendDone)
		for {
			select {
			case msg := <-h.Send:
				if err := st.Send(msg); err != nil {
					slog.Warn("stream send failed", "agent_id", agentID, "error", err)
					s.reg.Remove(agentID, h) // kicks h; recv loop unwinds
					return
				}
			case <-h.kick:
				return
			}
		}
	}()

	// 8. Recv loop: wire -> handlers, with a kick side channel (task F5):
	// enrollment supersede closes h.kick so the old stream terminates even
	// while its agent keeps sending heartbeats.
	//
	// streamDone unblocks the recv goroutine's channel sends when the
	// handler returns while the wire is still alive (kick during active
	// traffic): without it, a message parked in the size-1 msgCh buffer
	// would block the next error send forever — one leaked goroutine per
	// terminated stream (M2.1.2-A.1 final verification).
	type streamMsg struct {
		msg *vespercv1.AgentMessage
		err error
	}
	streamDone := make(chan struct{})
	defer close(streamDone)
	msgCh := make(chan streamMsg, 1)
	go func() {
		for {
			msg, err := st.Recv()
			select {
			case msgCh <- streamMsg{msg: msg, err: err}:
			case <-streamDone:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		select {
		case <-h.kick:
			// Kicked (superseded by re-enrollment): unregister + return; the
			// agent reconnects and is rejected at Hello by the cert check.
			slog.Info("agent stream terminated by kick", "agent_id", agentID)
			s.reg.Remove(agentID, h) // kicks h; send loop unwinds
			<-sendDone
			return nil
		case <-sendDone:
			// The send loop exited on its own: this handle was replaced by a
			// newer stream for the same agent (M2.1.2-A.1 task B6). Remove is
			// a no-op when already replaced; the stale stream unwinds instead
			// of lingering with a dead send channel.
			s.reg.Remove(agentID, h)
			return nil
		case m := <-msgCh:
			if m.err != nil {
				// Clean close (io.EOF) or transport error. Remove first (kicks
				// h so the send loop exits), then reap. A replaced stream
				// (reconnect) must not mark the agent offline.
				s.reg.Remove(agentID, h)
				<-sendDone
				if !s.reg.Has(agentID) {
					s.markDisconnected(agentID)
				}
				return nil
			}
			// Kicked-check before the handler (task B): select may hand this
			// branch even after Kick fired — a kicked stream must not process
			// another protected message (heartbeat, task ack) in the race
			// window. The cert-status gate at Hello is the reconnect-side
			// guarantee; this closes the live-stream window.
			if h.Kicked() {
				slog.Info("agent stream terminated by kick", "agent_id", agentID)
				s.reg.Remove(agentID, h)
				<-sendDone
				return nil
			}
			s.handleMessage(ctx, st, h, agentID, m.msg)
		}
	}
}

// verifyPeerChain re-verifies the mTLS peer certificate against the agent CA
// (task C). RequestClientCert does not guarantee a verified client chain, so
// a wrong-CA client cert must not reach identity resolution.
func (s *Service) verifyPeerChain(ctx context.Context) error {
	pr, ok := peer.FromContext(ctx)
	if !ok {
		return errors.New("no peer info")
	}
	tlsInfo, ok := pr.AuthInfo.(credentials.TLSInfo)
	if !ok {
		return errors.New("no tls peer info")
	}
	certs := tlsInfo.State.PeerCertificates
	if len(certs) == 0 {
		return errors.New("no peer certificate")
	}
	roots := x509.NewCertPool()
	roots.AddCert(s.caCert)
	_, err := certs[0].Verify(x509.VerifyOptions{
		Roots:     roots,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	return err
}

// peerAddr renders the stream peer address for security logs ("" when the
// peer info is absent, e.g. bufconn in tests).
func peerAddr(ctx context.Context) string {
	pr, ok := peer.FromContext(ctx)
	if !ok {
		return ""
	}
	return pr.Addr.String()
}

// handleMessage routes one agent message.
func (s *Service) handleMessage(ctx context.Context, st vespercv1.AgentService_StreamServer, h *streamHandle, agentID string, msg *vespercv1.AgentMessage) {
	switch p := msg.GetPayload().(type) {
	case *vespercv1.AgentMessage_Heartbeat:
		s.onHeartbeat(agentID, p.Heartbeat)

	case *vespercv1.AgentMessage_Ack:
		s.bumpJournalSeq(agentID, p.Ack.JournalSeq)
		if s.tasks != nil {
			s.tasks.OnTaskAck(ctx, agentID, p.Ack)
		} else {
			slog.Debug("task ack (no engine)", "agent_id", agentID, "task_id", p.Ack.TaskId, "accepted", p.Ack.Accepted)
		}

	case *vespercv1.AgentMessage_Progress:
		if s.tasks != nil {
			s.tasks.OnTaskProgress(ctx, agentID, p.Progress)
		}

	case *vespercv1.AgentMessage_Result:
		s.bumpJournalSeq(agentID, p.Result.JournalSeq)
		if s.tasks != nil {
			s.tasks.OnTaskResult(ctx, agentID, p.Result)
		} else {
			slog.Debug("task result (no engine)", "agent_id", agentID, "task_id", p.Result.TaskId)
		}

	case *vespercv1.AgentMessage_JournalBatch:
		s.onJournalBatch(agentID, p.JournalBatch)
		if s.tasks != nil {
			s.tasks.OnJournalBatch(ctx, agentID, p.JournalBatch)
		}

	case *vespercv1.AgentMessage_MetricsBatch:
		// Metrics pipeline (ADR-0006 P1): ingest into metric_samples
		// (dedup via unique key) then ack so the agent advances its cursor.
		ackErr := ""
		accepted := true
		if s.metrics != nil {
			if _, err := s.metrics.Ingest(ctx, agentID, p.MetricsBatch); err != nil {
				slog.Error("metrics ingest", "agent_id", agentID, "error", err)
				ackErr = err.Error()
				accepted = false
			}
		}
		select {
		case h.Send <- &vespercv1.CentralMessage{Payload: &vespercv1.CentralMessage_MetricsAck{
			MetricsAck: &vespercv1.MetricsAck{BatchSeq: p.MetricsBatch.BatchSeq, Accepted: accepted, Error: ackErr},
		}}:
		default:
		}

	case *vespercv1.AgentMessage_AuditBatch:
		s.onRootdAuditBatch(ctx, agentID, p.AuditBatch)

	case *vespercv1.AgentMessage_TerminalFrames:
		if s.term != nil {
			s.term.OnFrames(agentID, p.TerminalFrames)
		}
	case *vespercv1.AgentMessage_TerminalStatus:
		if s.term != nil {
			s.term.OnStatus(agentID, p.TerminalStatus)
		}
	case *vespercv1.AgentMessage_AuditLossReport:
		s.onAuditLossReport(ctx, agentID, p.AuditLossReport)

	case *vespercv1.AgentMessage_Hello:
		// Re-Hello mid-stream: agent process restart on the same connection.
		// P1: refresh version + log; journal reconcile is Hello-time only.
		slog.Info("agent re-hello", "agent_id", agentID, "journal_seq", p.Hello.JournalSeq)
	}
}

func (s *Service) onHeartbeat(agentID string, hb *vespercv1.Heartbeat) {
	now := time.Now()
	s.db.Model(&db.Agent{}).Where("id = ?", agentID).Update("last_heartbeat_at", now)
	s.db.Model(&db.Server{}).
		Where("id = (SELECT server_id FROM agents WHERE id = ?)", agentID).
		Updates(map[string]any{"status": "online", "last_seen_at": now})
	slog.Debug("heartbeat",
		"agent_id", agentID, "load1", hb.Load1, "helper_healthy", hb.HelperHealthy,
		"audit_cursor_gen", hb.AuditCursor.GetGen(), "audit_cursor_seq", hb.AuditCursor.GetSeq(),
	)
}

// bumpJournalSeq advances the reconcile anchor monotonically.
func (s *Service) bumpJournalSeq(agentID string, seq int64) {
	if seq <= 0 {
		return
	}
	s.db.Model(&db.Agent{}).Where("id = ?", agentID).
		Update("journal_seq_last", gorm.Expr("GREATEST(journal_seq_last, ?)", seq))
}

func (s *Service) onJournalBatch(agentID string, batch *vespercv1.JournalBatch) {
	latest := batch.LatestSeq
	for _, e := range batch.Entries {
		if e.JournalSeq > latest {
			latest = e.JournalSeq
		}
	}
	s.bumpJournalSeq(agentID, latest)
	slog.Info("journal batch", "agent_id", agentID, "from_seq", batch.FromSeq, "entries", len(batch.Entries), "latest_seq", latest, "complete", batch.Complete)
}

// onRootdAuditBatch persists rootd audit records with source_event_id dedup
// and acks the batch position.
func (s *Service) onRootdAuditBatch(ctx context.Context, agentID string, batch *vespercv1.RootdAuditBatch) {
	var agent db.Agent
	s.db.Select("server_id").Where("id = ?", agentID).First(&agent)

	maxSeq := batch.FromSeq
	rows := make([]db.AuditLog, 0, len(batch.Records))
	// seqOf[i] = the trail seq of rows[i] (marker #11: failed_seqs on the
	// ack must name trail coordinates, not storage timestamps).
	seqOf := make([]int64, 0, len(batch.Records))
	var failedSeqs []int64
	for _, rec := range batch.Records {
		if rec.Seq > maxSeq {
			maxSeq = rec.Seq
		}
		target, _ := json.Marshal(map[string]any{
			"op": rec.Op, "gen": rec.Gen, "seq": rec.Seq, "channel": batch.Channel, "kind": rec.Kind,
		})
		params := datatypes.JSON(rec.ParamsRedacted)
		if len(params) == 0 {
			params = datatypes.JSON("{}")
		} else if !json.Valid(params) {
			// The rootd JSONL trail carries params_redacted as raw proto
			// wire bytes (e.g. canary.mark's note field). jsonb rejects
			// non-JSON text with SQLSTATE 22P02 — and a single bad row
			// fails the whole batch INSERT, burying the entire window
			// (caught live in E3: 8 records lost to one mark row). Wrap
			// non-JSON payloads as JSON strings so the trail lands.
			enc, _ := json.Marshal(string(rec.ParamsRedacted))
			params = datatypes.JSON(enc)
		}
		rows = append(rows, db.AuditLog{
			ID:             newUUID(),
			TS:             time.UnixMilli(rec.Ts),
			ActorType:      "agent",
			ActorID:        agentID,
			Source:         "agent_rootd",
			ServerID:       &agent.ServerID,
			Action:         "rootd." + rec.Op,
			Target:         target,
			ParamsRedacted: params,
			Result:         mapAuditResult(rec.Result),
			Error:          rec.Error,
			DurationMS:     rec.DurationMs,
			CorrelationID:  rec.OpId,
			SourceEventID:  strPtr(rec.EventId),
		})
		seqOf = append(seqOf, rec.Seq)
	}
	if len(rows) > 0 {
		onConflict := clause.OnConflict{
			Columns:   []clause.Column{{Name: "source_event_id"}},
			DoNothing: true,
		}
		err := s.db.WithContext(ctx).Clauses(onConflict).Create(&rows).Error
		if err != nil {
			// Defense in depth: one rejected row fails the whole batch
			// (e.g. a future column-type mismatch). Fall back to per-record
			// inserts so a single bad record cannot bury the window.
			slog.Error("rootd audit batch insert failed; falling back per-record",
				"agent_id", agentID, "error", err, "records", len(rows))
			// Marker #11: the ack must only confirm what is persisted.
			// Seqs that fail both the batch and the per-record retry ride
			// the ack home so the agent rewinds its tailer offset and
			// re-ships the window (dedup absorbs what did land).
			failedSeqs = make([]int64, 0, len(rows))
			for i := range rows {
				if e := s.db.WithContext(ctx).Clauses(onConflict).Create(&rows[i]).Error; e != nil {
					sid := ""
					if rows[i].SourceEventID != nil {
						sid = *rows[i].SourceEventID
					}
					slog.Error("rootd audit record insert failed",
						"agent_id", agentID, "source_event_id", sid, "seq", seqOf[i], "error", e)
					failedSeqs = append(failedSeqs, seqOf[i])
				}
			}
		}
	}
	// Ack through the stream's send queue (ordered with dispatch).
	if err := s.reg.Dispatch(agentID, &vespercv1.CentralMessage{
		Payload: &vespercv1.CentralMessage_AuditAck{
			AuditAck: &vespercv1.AuditAck{Gen: batch.Gen, MaxSeq: maxSeq, FailedSeqs: failedSeqs},
		},
	}); err != nil {
		slog.Warn("audit ack enqueue", "agent_id", agentID, "error", err)
	}
}

func (s *Service) onAuditLossReport(ctx context.Context, agentID string, rep *vespercv1.AuditLossReport) {
	slog.Warn("audit loss report",
		"agent_id", agentID,
		"lost_from_seq", rep.LostFromSeq, "lost_to_seq", rep.LostToSeq, "lost_count", rep.LostCount,
	)
	var agent db.Agent
	s.db.Select("server_id").Where("id = ?", agentID).First(&agent)
	params, _ := json.Marshal(map[string]any{
		"lost_from_seq": rep.LostFromSeq, "lost_to_seq": rep.LostToSeq, "lost_count": rep.LostCount,
		"truncated_gens": rep.TruncatedGens, "note": rep.Note,
	})
	row := db.AuditLog{
		ID:             newUUID(),
		TS:             time.Now(),
		ActorType:      "agent",
		ActorID:        agentID,
		Source:         "agent_rootd",
		ServerID:       &agent.ServerID,
		Action:         "rootd.audit.loss_report",
		ParamsRedacted: params,
		Result:         "error",
		CorrelationID:  "",
	}
	s.db.WithContext(ctx).Create(&row)
}

func (s *Service) markDisconnected(agentID string) {
	s.db.Model(&db.Agent{}).Where("id = ?", agentID).Update("status", "disconnected")
	var sid struct{ ServerID string }
	serverID := ""
	if err := s.db.Raw("SELECT server_id FROM agents WHERE id = ?", agentID).Scan(&sid).Error; err == nil {
		serverID = sid.ServerID
	}
	s.db.Model(&db.Server{}).
		Where("id = (SELECT server_id FROM agents WHERE id = ?)", agentID).
		Update("status", "offline")
	s.publishBus(eventbus.Event{
		Type: "server.disconnected", Topic: "servers", ServerID: serverID,
		Payload: gin.H{"agent_id": agentID},
	})
	slog.Info("agent disconnected", "agent_id", agentID)
}

// helloAck builds the central verdict envelope.
func helloAck(accepted bool, reason string, journalSynced int64, renewAfter int32) *vespercv1.CentralMessage {
	return &vespercv1.CentralMessage{Payload: &vespercv1.CentralMessage_HelloAck{
		HelloAck: &vespercv1.HelloAck{
			Accepted:          accepted,
			RejectReason:      reason,
			JournalSeqSynced:  journalSynced,
			RenewAfterSeconds: renewAfter,
			ServerTime:        time.Now().Unix(),
		},
	}}
}

// PeerCertAgentID extracts the agent id from the mTLS peer certificate SAN URI.
func PeerCertAgentID(ctx context.Context) (string, error) {
	pr, ok := peer.FromContext(ctx)
	if !ok {
		return "", status.Error(codes.Unauthenticated, "no peer info")
	}
	tlsInfo, ok := pr.AuthInfo.(credentials.TLSInfo)
	if !ok {
		return "", status.Error(codes.Unauthenticated, "no tls peer info")
	}
	certs := tlsInfo.State.PeerCertificates
	if len(certs) == 0 {
		return "", status.Error(codes.Unauthenticated, "no peer certificate")
	}
	return agentIDFromCert(certs[0])
}

// agentIDFromCert reads the SAN URI vesper://agent/<id>.
func agentIDFromCert(cert *x509.Certificate) (string, error) {
	for _, u := range cert.URIs {
		if rest, ok := strings.CutPrefix(u.String(), pki.SANURIPrefix); ok && rest != "" {
			return rest, nil
		}
	}
	return "", status.Error(codes.Unauthenticated, "peer cert has no agent SAN URI")
}

func mapAuditResult(r string) string {
	switch r {
	case "success", "failed", "error", "intent", "result", "unknown":
		return r
	default:
		return "unknown"
	}
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func newUUID() string {
	u, err := uuid.NewV7()
	if err != nil {
		panic("vesper: uuid v7 clock source failed: " + err.Error())
	}
	return u.String()
}
