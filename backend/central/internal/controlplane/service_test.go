package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/db"
)

// newAuditTestService builds a control-plane Service on in-memory SQLite for
// rootd audit batch tests. The audit ack at the end of onRootdAuditBatch hits
// an empty registry (unknown agent) and only logs a warning.
func newAuditTestService(t *testing.T) *Service {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.AuditLog{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	// Same dedup index db.go's bootstrap creates on PG (AutoMigrate alone
	// does not; ON CONFLICT (source_event_id) needs the constraint to infer).
	if err := gdb.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS ux_audit_logs_source_event_id
		ON audit_logs (source_event_id)`).Error; err != nil {
		t.Fatalf("dedup index: %v", err)
	}
	return &Service{db: gdb, reg: NewRegistry()}
}

// TestOnRootdAuditBatch_InvalidParamsWrapped pins the E3 live-fire fix: the
// rootd JSONL trail carries params_redacted as raw proto wire bytes (e.g.
// canary.mark's note "\n\ve3-window-1"). The params_redacted column is jsonb;
// PG rejects non-JSON text with SQLSTATE 22P02 and a single bad row failed the
// whole batch INSERT, burying the entire window (8 records lost live in E3).
// The fix wraps non-JSON payloads as JSON strings.
func TestOnRootdAuditBatch_InvalidParamsWrapped(t *testing.T) {
	svc := newAuditTestService(t)
	batch := &vespercv1.RootdAuditBatch{
		Channel: "rootd_jsonl",
		Gen:     1,
		FromSeq: 277,
		Records: []*vespercv1.RootdAuditRecord{
			{EventId: "ev-1", Gen: 1, Seq: 277, Ts: 1797966840328, Op: "canary.whoami",
				Result: "result", Kind: "result", ParamsRedacted: ""},
			{EventId: "ev-2", Gen: 1, Seq: 278, Ts: 1797966840329, Op: "canary.mark",
				Result: "intent", Kind: "intent", ParamsRedacted: "\n\ve3-window-1"},
		},
	}
	svc.onRootdAuditBatch(context.Background(), "agent-x", batch)

	var count int64
	svc.db.Model(&db.AuditLog{}).Count(&count)
	if count != 2 {
		t.Fatalf("want 2 rows inserted, got %d (batch lost to invalid JSON?)", count)
	}

	// ev-1: empty params -> "{}" default.
	var ev1 db.AuditLog
	svc.db.Where("source_event_id = ?", "ev-1").First(&ev1)
	if string(ev1.ParamsRedacted) != "{}" {
		t.Fatalf("ev-1 params: want {}, got %q", string(ev1.ParamsRedacted))
	}

	// ev-2: raw wire bytes -> valid JSON string wrapping the exact payload.
	var ev2 db.AuditLog
	svc.db.Where("source_event_id = ?", "ev-2").First(&ev2)
	if !json.Valid(ev2.ParamsRedacted) {
		t.Fatalf("ev-2 params_redacted not valid JSON: %q", string(ev2.ParamsRedacted))
	}
	var s string
	if err := json.Unmarshal(ev2.ParamsRedacted, &s); err != nil {
		t.Fatalf("ev-2 unmarshal: %v", err)
	}
	if s != "\n\ve3-window-1" {
		t.Fatalf("ev-2 roundtrip: want %q, got %q", "\n\ve3-window-1", s)
	}
}

// TestOnRootdAuditBatch_DedupOnSourceEventID pins the ON CONFLICT DO NOTHING
// dedup: replaying the same batch (agent reconnect redelivery) must not
// duplicate audit rows.
func TestOnRootdAuditBatch_DedupOnSourceEventID(t *testing.T) {
	svc := newAuditTestService(t)
	rec := &vespercv1.RootdAuditRecord{EventId: "ev-dup", Gen: 1, Seq: 10, Ts: 1, Op: "canary.whoami", Result: "result"}
	batch := &vespercv1.RootdAuditBatch{Channel: "rootd_jsonl", Gen: 1, FromSeq: 10, Records: []*vespercv1.RootdAuditRecord{rec}}
	svc.onRootdAuditBatch(context.Background(), "agent-x", batch)
	svc.onRootdAuditBatch(context.Background(), "agent-x", batch) // replay

	var count int64
	svc.db.Model(&db.AuditLog{}).Count(&count)
	if count != 1 {
		t.Fatalf("want 1 row after replay, got %d", count)
	}
}

// ---- marker #11: the ack only confirms persisted records ----

// captureSink stands in for the agent stream: Register hands back the send
// channel the service writes acks into.
type captureSink struct {
	recv chan *vespercv1.CentralMessage
}

func newAuditSinkService(t *testing.T) (*Service, *captureSink) {
	t.Helper()
	svc := newAuditTestService(t)
	sink := &captureSink{recv: make(chan *vespercv1.CentralMessage, 4)}
	svc.reg.streams["agent-x"] = &streamHandle{AgentID: "agent-x", Send: sink.recv}
	return svc, sink
}

func drainAck(t *testing.T, sink *captureSink) *vespercv1.AuditAck {
	t.Helper()
	select {
	case msg := <-sink.recv:
		return msg.GetAuditAck()
	default:
		t.Fatal("expected an AuditAck on the stream")
		return nil
	}
}

// TestAuditAck_FailedSeqsOnInsertFailure pins the marker #11 central half:
// when the batch INSERT fails and the per-record fallback fails for a subset,
// the ack must name exactly the failed trail seqs (not timestamps).
func TestAuditAck_FailedSeqsOnInsertFailure(t *testing.T) {
	svc, sink := newAuditSinkService(t)

	// Force the batch path to fail and reject one row in the per-record
	// fallback: a GORM create callback that fails every audit_logs insert
	// while failAll is set, then rejects the row whose source_event_id is
	// rejectEv (the deterministic portable lever — no trigger dialect).
	// failAll guards the BATCH create only: a batch create carries a slice
	// Dest, per-record fallback rows carry a single *db.AuditLog.
	failAll := false
	rejectEv := ""
	svc.db.Callback().Create().Before("gorm:create").Register("test:fail", func(d *gorm.DB) {
		switch dest := d.Statement.Dest.(type) {
		case *[]db.AuditLog: // batch insert path (Create(&rows))
			if failAll {
				_ = d.AddError(errInjected)
			}
		case *db.AuditLog: // per-record fallback (Create(&rows[i]))
			if dest.SourceEventID != nil && rejectEv != "" && *dest.SourceEventID == rejectEv {
				_ = d.AddError(errInjected)
			}
		}
	})

	batch := &vespercv1.RootdAuditBatch{
		Channel: "rootd_jsonl",
		Gen:     1,
		FromSeq: 100,
		Records: []*vespercv1.RootdAuditRecord{
			{EventId: "ev-a", Gen: 1, Seq: 100, Ts: 1, Op: "canary.whoami"},
			{EventId: "ev-b", Gen: 1, Seq: 101, Ts: 2, Op: "canary.mark"},
		},
	}

	// Pass 1: batch succeeds cleanly (callback idle) -> empty failed_seqs.
	svc.onRootdAuditBatch(context.Background(), "agent-x", batch)
	ack := drainAck(t, sink)
	if len(ack.GetFailedSeqs()) != 0 {
		t.Fatalf("clean batch: want empty failed_seqs, got %v", ack.GetFailedSeqs())
	}

	batch2 := &vespercv1.RootdAuditBatch{
		Channel: "rootd_jsonl",
		Gen:     1,
		FromSeq: 100,
		Records: []*vespercv1.RootdAuditRecord{
			{EventId: "ev-a", Gen: 1, Seq: 100, Ts: 1, Op: "canary.whoami"},
			{EventId: "ev-b", Gen: 1, Seq: 101, Ts: 2, Op: "canary.mark"},
		},
	}

	// Pass 2: the batch INSERT fails wholesale (failAll) and the per-record
	// fallback runs too, but ev-b is rejected in it (callback still armed —
	// failAll only matches the batch table guard; ev-b rides rejectEv).
	// The ack must name exactly the failed trail seqs: [100 101] minus
	// whatever landed. ev-a lands in the fallback (rejectEv=ev-b), ev-b
	// does not -> failed_seqs must be [101] — trail coordinates, not
	// timestamps, not both rows.
	rejectEv = "ev-b"
	svc.db.Where("1 = 1").Delete(&db.AuditLog{})
	failAll = true
	svc.onRootdAuditBatch(context.Background(), "agent-x", batch2)
	failAll = false
	ack = drainAck(t, sink)
	got := ack.GetFailedSeqs()
	if len(got) != 1 || got[0] != 101 {
		t.Fatalf("want failed_seqs [101], got %v", got)
	}

	// ev-b did not persist; ev-a did (via fallback).
	var eva int64
	svc.db.Model(&db.AuditLog{}).Where("source_event_id = ?", "ev-a").Count(&eva)
	if eva != 1 {
		t.Fatal("ev-a should have persisted via fallback")
	}
}

var errInjected = errors.New("injected insert failure")
