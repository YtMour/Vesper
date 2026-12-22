package controlplane

import (
	"context"
	"encoding/json"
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
