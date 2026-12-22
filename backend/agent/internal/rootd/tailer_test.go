package rootd

import (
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
