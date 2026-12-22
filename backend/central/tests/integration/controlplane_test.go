// Package integration holds the control-plane integration tests:
// testcontainers PostgreSQL + real GORM schema + bufconn agent streams +
// real PKI-issued certificates (identity via the PeerAgentID override since
// bufconn carries no TLS).
package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
	"gorm.io/gorm"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/controlplane"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/metricsingest"
	"github.com/vesper/vesper/backend/central/internal/pki"
	"github.com/vesper/vesper/backend/central/internal/taskengine"
)

const testAgentID = "019b6f00-0000-7000-8000-cccccccc0001"

// env is one prepared test environment.
type env struct {
	d        *gorm.DB
	reg      *controlplane.Registry
	cp       *controlplane.Service
	lis      *bufconn.Listener
	serverID string
}

func setupEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()

	pg, err := postgres.Run(ctx, "postgres:16-alpine",
		postgres.WithDatabase("vesper"),
		postgres.WithUsername("vesper"),
		postgres.WithPassword("vesper"),
		// Occurrence 2: the first "ready" log comes from the initdb bootstrap
		// server, which is replaced by the real one right after.
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(2*time.Minute),
		),
	)
	if err != nil {
		t.Fatalf("postgres container: %v", err)
	}
	t.Cleanup(func() {
		if termErr := pg.Terminate(ctx); termErr != nil {
			t.Logf("terminate: %v", termErr)
		}
	})
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("dsn: %v", err)
	}

	// Retry: the bootstrap-server race can still shave us between restarts.
	var d *gorm.DB
	for i := 0; i < 30; i++ {
		d, err = db.Open(dsn, slog.LevelWarn)
		if err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("db open: %v", err)
	}

	// Seed: server + issued cert + agent row.
	serverID := "019b6f00-0000-7000-8000-cccccccc0002"
	certID := "019b6f00-0000-7000-8000-cccccccc0003"
	pkiDir := t.TempDir()
	ca, _, err := pki.EnsureCA(pkiDir)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := ca.IssueAgent(testAgentID, &key.PublicKey, pki.LeafValidity)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := d.Create(&db.Server{ID: serverID, Name: "test-01", Status: "offline"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := d.Create(&db.AgentCertificate{
		ID: certID, AgentID: testAgentID, Serial: bundle.Serial,
		Subject: "test", SANURI: pki.SANURIPrefix + testAgentID,
		NotBefore: now, NotAfter: bundle.NotAfter,
		FingerprintSHA256: bundle.Fingerprint, Status: "issued",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := d.Create(&db.Agent{
		ID: testAgentID, ServerID: serverID, Status: "disconnected", CurrentCertID: &certID,
	}).Error; err != nil {
		t.Fatal(err)
	}

	// gRPC server on bufconn with identity override.
	reg := controlplane.NewRegistry()
	cp := controlplane.New(d, reg)
	cp.PeerAgentID = func(context.Context) (string, error) { return testAgentID, nil }
	gs := grpc.NewServer()
	vespercv1.RegisterAgentServiceServer(gs, cp)
	lis := bufconn.Listen(4 << 20)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)

	return &env{d: d, reg: reg, cp: cp, lis: lis, serverID: serverID}
}

// newStream opens one agent stream and completes Hello.
func (e *env) newStream(t *testing.T, ctx context.Context, agentID string) vespercv1.AgentService_StreamClient {
	t.Helper()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(c context.Context, _ string) (net.Conn, error) {
			return e.lis.DialContext(c)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st, err := vespercv1.NewAgentServiceClient(conn).Stream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Hello{
		Hello: &vespercv1.Hello{AgentId: agentID, AgentVersion: "test-0.1", Hostname: "test-host"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// recvWithTimeout receives one message with a deadline.
func recvWithTimeout(t *testing.T, st vespercv1.AgentService_StreamClient, d time.Duration) *vespercv1.CentralMessage {
	t.Helper()
	type res struct {
		m   *vespercv1.CentralMessage
		err error
	}
	ch := make(chan res, 1)
	go func() {
		m, err := st.Recv()
		ch <- res{m, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("recv: %v", r.err)
		}
		return r.m
	case <-time.After(d):
		t.Fatal("recv timeout")
		return nil
	}
}

func waitForDB(t *testing.T, fn func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if fn() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("waitForDB timeout")
}

func TestControlPlaneHelloHeartbeatJournal(t *testing.T) {
	ctx := context.Background()
	e := setupEnv(t)
	st := e.newStream(t, ctx, testAgentID)

	// HelloAck accepted.
	msg := recvWithTimeout(t, st, 10*time.Second)
	ack := msg.GetHelloAck()
	if ack == nil {
		t.Fatalf("expected HelloAck, got %T", msg.GetPayload())
	}
	if !ack.Accepted {
		t.Fatalf("rejected: %s", ack.RejectReason)
	}
	if ack.ServerTime == 0 {
		t.Error("server time missing")
	}
	if e.reg.Count() != 1 {
		t.Errorf("registry count: %d", e.reg.Count())
	}

	// DB: agent connected, server online.
	waitForDB(t, func() bool {
		var a db.Agent
		e.d.First(&a, "id = ?", testAgentID)
		return a.Status == "connected"
	})
	var srv db.Server
	e.d.First(&srv, "name = ?", "test-01")
	if srv.Status != "online" {
		t.Errorf("server status: %s", srv.Status)
	}

	// Heartbeat -> last_heartbeat_at.
	st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Heartbeat{
		Heartbeat: &vespercv1.Heartbeat{Ts: time.Now().Unix(), HelperHealthy: true},
	}})
	waitForDB(t, func() bool {
		var a db.Agent
		e.d.First(&a, "id = ?", testAgentID)
		return a.LastHeartbeatAt != nil
	})

	// TaskAck with journal_seq -> anchor advances.
	st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Ack{
		Ack: &vespercv1.TaskAck{TaskId: "task-1", Accepted: true, JournalSeq: 42, Ts: time.Now().Unix()},
	}})
	waitForDB(t, func() bool {
		var a db.Agent
		e.d.First(&a, "id = ?", testAgentID)
		return a.JournalSeqLast == 42
	})

	// Lower journal_seq does not regress the anchor.
	st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Ack{
		Ack: &vespercv1.TaskAck{TaskId: "task-2", Accepted: true, JournalSeq: 7},
	}})
	time.Sleep(300 * time.Millisecond)
	var a db.Agent
	e.d.First(&a, "id = ?", testAgentID)
	if a.JournalSeqLast != 42 {
		t.Errorf("anchor regressed: %d", a.JournalSeqLast)
	}
}

func TestControlPlaneDispatchReconcileCancel(t *testing.T) {
	ctx := context.Background()
	e := setupEnv(t)
	st := e.newStream(t, ctx, testAgentID)
	recvWithTimeout(t, st, 10*time.Second) // HelloAck

	// Dispatch.
	if err := e.reg.Dispatch(testAgentID, &vespercv1.CentralMessage{
		Payload: &vespercv1.CentralMessage_Dispatch{
			Dispatch: &vespercv1.DispatchTask{TaskId: "task-d1", Op: "sys.info", IdempotencyKey: "k1"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	msg := recvWithTimeout(t, st, 5*time.Second)
	if msg.GetDispatch().GetTaskId() != "task-d1" {
		t.Errorf("dispatch: %+v", msg.GetPayload())
	}

	// Reconcile.
	if err := e.reg.RequestReconcile(testAgentID, 7); err != nil {
		t.Fatal(err)
	}
	msg = recvWithTimeout(t, st, 5*time.Second)
	if msg.GetReconcile().GetFromSeq() != 7 {
		t.Errorf("reconcile: %+v", msg.GetPayload())
	}

	// Cancel.
	if err := e.reg.CancelTask(testAgentID, "task-d1", "tester", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	msg = recvWithTimeout(t, st, 5*time.Second)
	if msg.GetCancel().GetTaskId() != "task-d1" {
		t.Errorf("cancel: %+v", msg.GetPayload())
	}

	// No stream -> ErrNoStream for a ghost agent.
	if err := e.reg.Dispatch("ghost-agent", &vespercv1.CentralMessage{}); err != controlplane.ErrNoStream {
		t.Errorf("ghost dispatch: %v", err)
	}
}

func TestControlPlaneMetricsAckAuditBatchDedup(t *testing.T) {
	ctx := context.Background()
	e := setupEnv(t)
	st := e.newStream(t, ctx, testAgentID)
	recvWithTimeout(t, st, 10*time.Second) // HelloAck

	// MetricsBatch -> ingest into metric_samples -> MetricsAck.
	e.cp.SetMetrics(metricsingest.New(e.d))
	nowMS := time.Now().UnixMilli()
	samples := []*vespercv1.MetricSample{
		{Metric: "mem.used_pct", Ts: nowMS, Value: 42.5, Labels: map[string]string{"zone": "a"}},
		{Metric: "disk.used_pct", Ts: nowMS, Value: 7.2, Labels: map[string]string{"path": "/"}},
	}
	st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_MetricsBatch{
		MetricsBatch: &vespercv1.MetricsBatch{BatchSeq: 9, Samples: samples, WindowStartTs: 1, WindowEndTs: 2},
	}})
	msg := recvWithTimeout(t, st, 5*time.Second)
	if msg.GetMetricsAck().GetBatchSeq() != 9 || !msg.GetMetricsAck().GetAccepted() {
		t.Errorf("metrics ack: %+v", msg.GetPayload())
	}
	waitForDB(t, func() bool {
		var n int64
		e.d.Model(&db.MetricSample{}).Count(&n)
		return n == 2
	})
	var rows []db.MetricSample
	e.d.Where("server_id = ?", e.serverID).
		Order("metric ASC").Find(&rows)
	if len(rows) != 2 || rows[0].Metric != "disk.used_pct" || rows[1].Metric != "mem.used_pct" {
		t.Errorf("rows: %+v", rows)
	}
	if rows[0].LabelsHash == "" || rows[0].LabelsHash == rows[1].LabelsHash {
		t.Error("labels hash missing or collides")
	}

	// Replay the same batch -> dedup, still 2 rows.
	st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_MetricsBatch{
		MetricsBatch: &vespercv1.MetricsBatch{BatchSeq: 9, Samples: samples},
	}})
	recvWithTimeout(t, st, 5*time.Second)
	time.Sleep(300 * time.Millisecond)
	var mn int64
	e.d.Model(&db.MetricSample{}).Count(&mn)
	if mn != 2 {
		t.Errorf("metrics dedup failed: %d rows", mn)
	}

	// Retention sweep: backdate one row past 48h, sweep, expect the fresh
	// row to survive.
	e.d.Exec(`UPDATE metric_samples SET ts = 1 WHERE metric = ?`, "disk.used_pct")
	ing := metricsingest.New(e.d) // default 48h retention
	if _, err := ing.Sweep(ctx); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	e.d.Model(&db.MetricSample{}).Count(&mn)
	if mn != 1 {
		t.Errorf("sweep left %d rows", mn)
	}

	// RootdAuditBatch: 2 records -> 2 rows + AuditAck(max_seq).
	recs := []*vespercv1.RootdAuditRecord{
		{EventId: "evt-1", Gen: 1, Seq: 10, Ts: time.Now().UnixMilli(), Op: "canary.whoami", Result: "success", Kind: ""},
		{EventId: "evt-2", Gen: 1, Seq: 11, Ts: time.Now().UnixMilli(), Op: "canary.whoami", Result: "failed", Kind: "", Error: "boom"},
	}
	st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_AuditBatch{
		AuditBatch: &vespercv1.RootdAuditBatch{Gen: 1, FromSeq: 10, Records: recs, Channel: ""},
	}})
	msg = recvWithTimeout(t, st, 5*time.Second)
	auditAck := msg.GetAuditAck()
	if auditAck == nil || auditAck.GetMaxSeq() != 11 || auditAck.GetGen() != 1 {
		t.Fatalf("audit ack: %+v", msg.GetPayload())
	}
	waitForDB(t, func() bool {
		var n int64
		e.d.Model(&db.AuditLog{}).Where("source = ?", "agent_rootd").Count(&n)
		return n == 2
	})

	// Replay the same batch -> dedup by source_event_id, no new rows.
	st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_AuditBatch{
		AuditBatch: &vespercv1.RootdAuditBatch{Gen: 1, FromSeq: 10, Records: recs},
	}})
	msg = recvWithTimeout(t, st, 5*time.Second)
	if msg.GetAuditAck().GetMaxSeq() != 11 {
		t.Errorf("replay ack: %+v", msg.GetPayload())
	}
	time.Sleep(300 * time.Millisecond)
	var n int64
	e.d.Model(&db.AuditLog{}).Where("source = ?", "agent_rootd").Count(&n)
	if n != 2 {
		t.Errorf("dedup failed: %d rows", n)
	}
}

func TestControlPlaneReconnectAndRevokedCert(t *testing.T) {
	ctx := context.Background()
	e := setupEnv(t)
	st1 := e.newStream(t, ctx, testAgentID)
	recvWithTimeout(t, st1, 10*time.Second) // HelloAck on stream 1

	// Reconnect: second stream replaces the first.
	st2 := e.newStream(t, ctx, testAgentID)
	msg := recvWithTimeout(t, st2, 10*time.Second)
	if !msg.GetHelloAck().GetAccepted() {
		t.Fatal("stream 2 rejected")
	}
	if err := e.reg.Dispatch(testAgentID, &vespercv1.CentralMessage{
		Payload: &vespercv1.CentralMessage_Dispatch{Dispatch: &vespercv1.DispatchTask{TaskId: "task-r1"}},
	}); err != nil {
		t.Fatal(err)
	}
	if recvWithTimeout(t, st2, 5*time.Second).GetDispatch().GetTaskId() != "task-r1" {
		t.Error("dispatch did not reach stream 2")
	}
	// Stream 1 is orphaned: its handle was replaced; registry has stream 2.
	if e.reg.Count() != 1 {
		t.Errorf("registry count after reconnect: %d", e.reg.Count())
	}

	// Disconnect: closing stream 2 marks the agent offline. Stream 1 is
	// orphaned but its connection lives — its handle was replaced, so it
	// must not resurrect or double-mark the agent.
	st2.CloseSend()
	waitForDB(t, func() bool {
		var a db.Agent
		e.d.First(&a, "id = ?", testAgentID)
		return a.Status == "disconnected"
	})

	// Revoked cert: new stream must be rejected at Hello.
	var cert db.AgentCertificate
	e.d.Where("agent_id = ?", testAgentID).First(&cert)
	e.d.Model(&db.AgentCertificate{}).Where("id = ?", cert.ID).Update("status", "revoked")
	st3 := e.newStream(t, ctx, testAgentID)
	msg = recvWithTimeout(t, st3, 10*time.Second)
	rej := msg.GetHelloAck()
	if rej == nil || rej.GetAccepted() {
		t.Fatalf("expected revocation reject, got %+v", msg.GetPayload())
	}
	if rej.GetRejectReason() != "cert_revoked" {
		t.Errorf("reject reason: %s", rej.GetRejectReason())
	}

	// Hello with mismatched agent_id is rejected even before the DB check.
	e.d.Model(&db.AgentCertificate{}).Where("id = ?", cert.ID).Update("status", "issued")
	st4 := e.newStream(t, ctx, "some-other-agent-id")
	msg = recvWithTimeout(t, st4, 10*time.Second)
	rej = msg.GetHelloAck()
	if rej == nil || rej.GetRejectReason() != "agent_id_mismatch" {
		t.Errorf("mismatch reject: %+v", msg.GetPayload())
	}
}

// --- task engine ---------------------------------------------------------------

func TestTaskEngineDispatchToResult(t *testing.T) {
	ctx := context.Background()
	e := setupEnv(t)
	st := e.newStream(t, ctx, testAgentID)
	recvWithTimeout(t, st, 10*time.Second) // HelloAck

	engine := taskengine.New(e.d, e.reg)
	e.cp.SetTaskHandler(engine)

	task, replayed, err := engine.CreateTask(ctx, taskengine.CreateRequest{
		ScopeServerID:  e.serverID,
		Op:             "sys.info",
		IdempotencyKey: "task-e2e-1",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if replayed {
		t.Error("first create replayed")
	}

	// Agent receives the dispatch.
	msg := recvWithTimeout(t, st, 5*time.Second)
	dispatch := msg.GetDispatch()
	if dispatch.GetOp() != "sys.info" || dispatch.GetTaskId() != task.ID {
		t.Fatalf("dispatch: %+v", dispatch)
	}
	if dispatch.GetParams().GetTypeUrl() == "" {
		t.Error("params Any missing")
	}

	// Agent: ack accepted + result succeeded.
	st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Ack{
		Ack: &vespercv1.TaskAck{TaskId: task.ID, Accepted: true, JournalSeq: 1, Ts: time.Now().Unix()},
	}})
	waitForDB(t, func() bool {
		var row db.Task
		e.d.First(&row, "id = ?", task.ID)
		return row.Status == "running"
	})
	out, _ := protojson.Marshal(&vespercv1.SysInfoResponse{Hostname: "test-host", Platform: "linux"})
	st.Send(&vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Result{
		Result: &vespercv1.TaskResult{
			TaskId: task.ID, State: vespercv1.TaskState_TASK_STATE_SUCCEEDED,
			OutputRef: string(out), DurationMs: 12, JournalSeq: 2, Ts: time.Now().Unix(),
		},
	}})
	waitForDB(t, func() bool {
		var row db.Task
		e.d.First(&row, "id = ?", task.ID)
		return row.Status == "succeeded"
	})
	var row db.Task
	e.d.First(&row, "id = ?", task.ID)
	if !strings.Contains(string(row.Result), "test-host") {
		t.Errorf("result: %s", row.Result)
	}

	// Idempotent replay resolves the same task.
	_, replayed, err = engine.CreateTask(ctx, taskengine.CreateRequest{
		ScopeServerID: e.serverID, Op: "sys.info", IdempotencyKey: "task-e2e-1",
	})
	if err != nil || !replayed {
		t.Errorf("replay: %v %v", replayed, err)
	}

	// Unknown op rejected at creation.
	if _, _, err := engine.CreateTask(ctx, taskengine.CreateRequest{
		ScopeServerID: e.serverID, Op: "ghost.op",
	}); err == nil {
		t.Error("unknown op accepted")
	}
}
