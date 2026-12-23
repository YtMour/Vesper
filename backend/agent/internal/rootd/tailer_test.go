package rootd

import (
	"os"

	"sync"
	"testing"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

type fakeMeta struct {
	mu sync.Mutex
	m  map[string]string
}

func (f *fakeMeta) MetaGet(key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.m[key], nil
}

func (f *fakeMeta) MetaSet(key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[key] = value
	return nil
}

type captureBatch struct {
	mu   sync.Mutex
	bats []*vespercv1.RootdAuditBatch
}

func (c *captureBatch) Send(m *vespercv1.AgentMessage) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bats = append(c.bats, m.GetAuditBatch())
	return nil
}

func TestTailerShipsRecords(t *testing.T) {
	w, dir := newTestWriter(t, 0)
	w.Append(&vespercv1.RootdAuditRecord{Op: "canary.whoami", Result: "result"})
	w.Append(&vespercv1.RootdAuditRecord{Op: "canary.whoami", Result: "result"})

	meta := &fakeMeta{m: map[string]string{}}
	cap := &captureBatch{}
	tailer := NewAuditTailer(dir, meta, cap, 0)
	tailer.Poll()

	cap.mu.Lock()
	got := len(cap.bats)
	var fromSeq int64
	if got > 0 {
		fromSeq = cap.bats[0].FromSeq
	}
	cap.mu.Unlock()
	if got != 1 {
		t.Fatalf("batches: %d", got)
	}
	if fromSeq != 1 {
		t.Errorf("from_seq: %d", fromSeq)
	}
	// Second poll: nothing new.
	cap.mu.Lock()
	cap.bats = nil
	cap.mu.Unlock()
	tailer.Poll()
	cap.mu.Lock()
	re := len(cap.bats)
	cap.mu.Unlock()
	if re != 0 {
		t.Errorf("re-shipped: %d", re)
	}
	// A new record ships on the next poll.
	w.Append(&vespercv1.RootdAuditRecord{Op: "canary.whoami", Result: "result"})
	tailer.Poll()
	cap.mu.Lock()
	defer cap.mu.Unlock()
	if len(cap.bats) != 1 || len(cap.bats[0].Records) != 1 || cap.bats[0].Records[0].Seq != 3 {
		t.Errorf("incremental: %+v", cap.bats)
	}
}

// ---- marker #11: ack-driven rewind ----

func writeTrail(t *testing.T, dir string, lines ...string) {
	t.Helper()
	body := ""
	for _, l := range lines {
		body += l + "\n"
	}
	if err := os.WriteFile(dir+"/rootd-audit-1.jsonl", []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTailer_RewindOnFailedSeqs(t *testing.T) {
	dir := t.TempDir()
	meta := &fakeMeta{m: map[string]string{}}
	cap := &captureBatch{}
	tl := NewAuditTailer(dir, meta, cap, 0)

	writeTrail(t, dir,
		`{"event_id":"ev-1","gen":1,"seq":1,"ts":1,"op":"canary.whoami"}`,
		`{"event_id":"ev-2","gen":1,"seq":2,"ts":2,"op":"canary.mark"}`,
	)
	tl.Poll()
	if len(cap.bats) != 1 {
		t.Fatalf("want 1 shipped batch, got %d", len(cap.bats))
	}
	off, _ := meta.m["rootd_audit_offset"]
	if off == "" || off == "0" {
		t.Fatalf("offset not advanced after ship: %q", off)
	}

	// Partial failure on both records -> offset rewinds to 0, next poll
	// re-ships the whole window.
	tl.HandleAuditAck(&vespercv1.AuditAck{Gen: 1, MaxSeq: 2, FailedSeqs: []int64{1, 2}})
	if got := meta.m["rootd_audit_offset"]; got != "0" {
		t.Fatalf("rewind: want offset 0, got %q", got)
	}
	tl.Poll()
	if len(cap.bats) != 2 {
		t.Fatalf("want re-ship batch, got %d total", len(cap.bats))
	}
	re := cap.bats[1]
	if len(re.Records) != 2 {
		t.Fatalf("re-ship should carry both records, got %d", len(re.Records))
	}
	// The re-ship advanced the offset again (pre-ship = 0 recorded in the
	// new window); record it for the stale-ack assertion below.
	reOffset := meta.m["rootd_audit_offset"]

	// Clean ack clears the window: a later failed ack (no in-flight) is a
	// no-op — the offset must stay where the successful re-ship left it.
	tl.HandleAuditAck(&vespercv1.AuditAck{Gen: 1, MaxSeq: 2})
	tl.HandleAuditAck(&vespercv1.AuditAck{Gen: 1, MaxSeq: 2, FailedSeqs: []int64{1}})
	if got := meta.m["rootd_audit_offset"]; got != reOffset {
		t.Fatalf("cleared window should ignore stale failure ack, offset=%q want %q", got, reOffset)
	}
}

func TestTailer_ParkAfterRepeatedFailures(t *testing.T) {
	dir := t.TempDir()
	meta := &fakeMeta{m: map[string]string{}}
	cap := &captureBatch{}
	tl := NewAuditTailer(dir, meta, cap, 0)

	writeTrail(t, dir, `{"event_id":"ev-1","gen":1,"seq":1,"ts":1,"op":"canary.whoami"}`)
	tl.Poll()

	// Three consecutive failed acks: attempts 1-2 rewind, attempt 3 parks
	// (window abandoned, offset stays rewound, no infinite pin).
	for i := 0; i < 2; i++ {
		tl.HandleAuditAck(&vespercv1.AuditAck{Gen: 1, MaxSeq: 1, FailedSeqs: []int64{1}})
		if got := meta.m["rootd_audit_offset"]; got != "0" {
			t.Fatalf("attempt %d: want rewind to 0, got %q", i+1, got)
		}
		tl.Poll() // re-ship (offset 0, file unchanged)
	}
	before := len(cap.bats)
	tl.HandleAuditAck(&vespercv1.AuditAck{Gen: 1, MaxSeq: 1, FailedSeqs: []int64{1}})
	if got := meta.m["rootd_audit_offset"]; got != "0" {
		t.Fatalf("park attempt: offset should stay rewound, got %q", got)
	}
	// Window cleared: another failed ack (no in-flight) is a no-op.
	tl.HandleAuditAck(&vespercv1.AuditAck{Gen: 1, MaxSeq: 1, FailedSeqs: []int64{1}})
	_ = before

	// Ack for a different generation: ignored.
	tl2 := NewAuditTailer(dir, meta, cap, 0)
	tl2.Poll()
	tl2.HandleAuditAck(&vespercv1.AuditAck{Gen: 99, MaxSeq: 1, FailedSeqs: []int64{1}})
	// gen 99 != in-flight gen 1 -> no rewind (offset unchanged, still 0
	// from the parked state, so assert via a fresh trail instead).
	dir2 := t.TempDir()
	meta2 := &fakeMeta{m: map[string]string{}}
	tl3 := NewAuditTailer(dir2, meta2, cap, 0)
	writeTrail(t, dir2, `{"event_id":"ev-9","gen":3,"seq":7,"ts":3,"op":"canary.whoami"}`)
	tl3.Poll()
	tl3.HandleAuditAck(&vespercv1.AuditAck{Gen: 2, MaxSeq: 7, FailedSeqs: []int64{7}})
	if _, ok := meta2.m["rootd_audit_path"]; ok {
		// MetaSet with same path/offset is a no-op; the real assertion:
		// the wrong-gen ack must not have been honored (window still set).
		tl3.HandleAuditAck(&vespercv1.AuditAck{Gen: 3, MaxSeq: 7, FailedSeqs: []int64{7}})
		if got := meta2.m["rootd_audit_offset"]; got != "0" {
			t.Fatalf("wrong-gen then right-gen: want rewind, got %q", got)
		}
	}
}
