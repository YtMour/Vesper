package metrics

import (
	"sync"
	"testing"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/store"
)

type captureSender struct {
	mu    sync.Mutex
	batch *vespercv1.MetricsBatch
}

func (c *captureSender) Send(m *vespercv1.AgentMessage) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.batch = m.GetMetricsBatch()
	return nil
}

func (c *captureSender) last() *vespercv1.MetricsBatch {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.batch
}

func TestCollectorFlushAck(t *testing.T) {
	stores, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()

	coll := NewCollector(stores.Metrics, 0)
	coll.CollectOnce()

	sender := &captureSender{}
	flusher := NewFlusher(stores.Metrics, sender, 0)
	flusher.Flush()
	b := sender.last()
	if b == nil {
		t.Fatal("no batch sent")
	}
	if b.BatchSeq != 1 {
		t.Errorf("batch_seq: %d", b.BatchSeq)
	}
	// Windows has no load1; mem/disk may vary — require at least disk rows
	// on any platform (DiskUsage works on windows+unix).
	if len(b.Samples) == 0 {
		t.Fatal("empty batch")
	}
	if flusher.Buffered() == 0 {
		t.Error("rows should still be buffered pre-ack")
	}

	// Ack -> rows deleted + cursor advanced.
	flusher.OnAck(b.BatchSeq, true, "")
	if flusher.Buffered() != 0 {
		t.Errorf("buffer after ack: %d", flusher.Buffered())
	}
	var seq int64
	stores.Metrics.QueryRow(`SELECT batch_seq FROM upload_cursor WHERE id = 1`).Scan(&seq)
	if seq != 1 {
		t.Errorf("cursor: %d", seq)
	}

	// Second flush with an empty buffer -> nothing sent.
	flusher.Flush()
	if sender.last() != nil && len(sender.last().Samples) == 0 {
		t.Error("empty batch sent")
	}
}

func TestFlushRetryOnSendFailure(t *testing.T) {
	stores, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()

	// Seed a sample row directly.
	stores.Metrics.Exec(
		`INSERT INTO samples (server_id, metric, labels, ts, value) VALUES ('', 'mem.used_pct', '{}', 1000, 5)`)

	failSender := &failSender{}
	flusher := NewFlusher(stores.Metrics, failSender, 0)
	flusher.Flush()
	if flusher.Buffered() == 0 {
		t.Error("sample vanished")
	}

	// Retry succeeds -> ack clears.
	okSender := &captureSender{}
	flusher.sender = okSender
	flusher.Flush()
	b := okSender.last()
	if b == nil || b.BatchSeq != 1 || len(b.Samples) != 1 {
		t.Fatalf("retry batch: %+v", b)
	}
	flusher.OnAck(1, true, "")
	if flusher.Buffered() != 0 {
		t.Error("rows not cleared after ack")
	}
}

type failSender struct{}

func (f *failSender) Send(m *vespercv1.AgentMessage) error {
	return errFake
}

var errFake = fakeErr("no live stream")

type fakeErr string

func (e fakeErr) Error() string { return string(e) }
