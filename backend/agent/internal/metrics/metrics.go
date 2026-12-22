// Package metrics is the agent-side metrics pipeline (ADR-0006 P1):
// a Collector samples the system into the metrics.db ring buffer, a Flusher
// ships up to 5000 buffered samples per MetricsBatch and deletes them on
// MetricsAck. Offline continuity: samples persist in SQLite until acked, so
// a Central outage only delays upload (dedup on central side makes replays
// safe).
package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/ops"
)

const (
	// MaxBatchSamples is the protocol cap (metrics.proto).
	MaxBatchSamples = 5000
	// MaxBufferedSamples caps the ring; oldest rows are swept past this.
	MaxBufferedSamples = 500_000
)

// Collector samples system metrics into metrics.db.
type Collector struct {
	db    *sql.DB
	every time.Duration
}

// NewCollector builds a collector. every <= 0 defaults to 30s.
func NewCollector(db *sql.DB, every time.Duration) *Collector {
	if every <= 0 {
		every = 30 * time.Second
	}
	return &Collector{db: db, every: every}
}

// Every returns the collection period.
func (c *Collector) Every() time.Duration { return c.every }

// Run collects until ctx ends.
func (c *Collector) Run(ctx context.Context) {
	c.CollectOnce() // immediate first sample
	tick := time.NewTicker(c.every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			c.CollectOnce()
		}
	}
}

// CollectOnce samples the system once.
func (c *Collector) CollectOnce() {
	now := time.Now().UnixMilli()
	for _, s := range c.sample(now) {
		labels := "{}"
		if len(s.Labels) > 0 {
			if b, err := json.Marshal(s.Labels); err == nil {
				labels = string(b)
			}
		}
		_, err := c.db.Exec(
			`INSERT INTO samples (server_id, metric, labels, ts, value) VALUES ('', ?, ?, ?, ?)`,
			s.Metric, labels, s.Ts, s.Value)
		if err != nil {
			slog.Error("metrics sample", "metric", s.Metric, "error", err)
			break
		}
	}
	c.sweep()
}

func (c *Collector) sample(now int64) []*vespercv1.MetricSample {
	out := []*vespercv1.MetricSample{}
	add := func(metric string, labels map[string]string, value float64) {
		out = append(out, &vespercv1.MetricSample{Metric: metric, Labels: labels, Ts: now, Value: value})
	}
	if load1, ok := loadAvg1(); ok {
		add("load.load1", nil, load1)
	}
	total, available, ok := memInfo()
	if ok && total > 0 {
		used := total - available
		add("mem.total_bytes", nil, float64(total))
		add("mem.used_bytes", nil, float64(used))
		add("mem.used_pct", nil, float64(used)/float64(total)*100)
	}
	if total, free, err := ops.DiskUsage("/"); err == nil && total > 0 {
		used := total - free
		add("disk.total_bytes", map[string]string{"path": "/"}, float64(total))
		add("disk.used_bytes", map[string]string{"path": "/"}, float64(used))
		add("disk.used_pct", map[string]string{"path": "/"}, float64(used)/float64(total)*100)
	}
	return out
}

// sweep trims the ring buffer to MaxBufferedSamples.
func (c *Collector) sweep() {
	var n int64
	row := c.db.QueryRow(`SELECT COUNT(*) FROM samples`)
	if err := row.Scan(&n); err != nil || n <= MaxBufferedSamples {
		return
	}
	over := n - MaxBufferedSamples
	_, _ = c.db.Exec(`DELETE FROM samples WHERE rowid IN (
		SELECT rowid FROM samples ORDER BY ts ASC LIMIT ?)`, over)
}

func loadAvg1() (float64, bool) {
	if runtime.GOOS != "linux" {
		return 0, false // > 待确认: windows load via PDH in the metrics commit
	}
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func memInfo() (total, available int64, ok bool) {
	if runtime.GOOS != "linux" {
		return 0, 0, false // > 待确认: windows GlobalMemoryStatusEx
	}
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		rest, isTotal := strings.CutPrefix(line, "MemTotal:")
		restAvail, isAvail := strings.CutPrefix(line, "MemAvailable:")
		fields := strings.Fields(rest)
		if isTotal && len(fields) > 0 {
			if v, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
				total = v * 1024
			}
		}
		fieldsA := strings.Fields(restAvail)
		if isAvail && len(fieldsA) > 0 {
			if v, err := strconv.ParseInt(fieldsA[0], 10, 64); err == nil {
				available = v * 1024
			}
		}
	}
	return total, available, total > 0
}

// --- Flusher -------------------------------------------------------------------

// Sender ships agent -> central messages.
type Sender interface {
	Send(m *vespercv1.AgentMessage) error
}

// Flusher ships buffered samples in MetricsBatches.
type Flusher struct {
	db      *sql.DB
	sender  Sender
	every   time.Duration
	mu      sync.Mutex
	pending *pendingBatch // rows held for the in-flight batch (deleted on ack)
}

type pendingBatch struct {
	batchSeq int64
	rowIDs   []int64
	samples  []*vespercv1.MetricSample
	startTS  int64
	endTS    int64
}

// NewFlusher builds a flusher. every <= 0 defaults to 30s.
func NewFlusher(db *sql.DB, sender Sender, every time.Duration) *Flusher {
	if every <= 0 {
		every = 30 * time.Second
	}
	return &Flusher{db: db, sender: sender, every: every}
}

// Run flushes until ctx ends.
func (f *Flusher) Run(ctx context.Context) {
	tick := time.NewTicker(f.every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			f.Flush()
		}
	}
}

// Flush ships one batch (if the buffer has rows and no batch is in flight).
func (f *Flusher) Flush() {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.pending == nil {
		cursor, err := f.cursorSeq()
		if err != nil {
			slog.Error("metrics cursor", "error", err)
			return
		}
		rows, err := f.db.Query(
			`SELECT rowid, metric, labels, ts, value FROM samples ORDER BY ts ASC LIMIT ?`, MaxBatchSamples)
		if err != nil {
			slog.Error("metrics read", "error", err)
			return
		}
		defer func() { _ = rows.Close() }()
		pb := &pendingBatch{batchSeq: cursor + 1}
		for rows.Next() {
			var (
				rowID      int64
				metric     string
				labelsJSON string
				ts         int64
				value      float64
			)
			if err := rows.Scan(&rowID, &metric, &labelsJSON, &ts, &value); err != nil {
				slog.Error("metrics scan", "error", err)
				continue
			}
			var labels map[string]string
			_ = json.Unmarshal([]byte(labelsJSON), &labels)
			pb.rowIDs = append(pb.rowIDs, rowID)
			pb.samples = append(pb.samples, &vespercv1.MetricSample{
				Metric: metric, Labels: labels, Ts: ts, Value: value,
			})
			if pb.startTS == 0 || ts < pb.startTS {
				pb.startTS = ts
			}
			if ts > pb.endTS {
				pb.endTS = ts
			}
		}
		if len(pb.samples) == 0 {
			return
		}
		f.pending = pb
	}

	pb := f.pending
	msg := &vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_MetricsBatch{
		MetricsBatch: &vespercv1.MetricsBatch{
			BatchSeq:      pb.batchSeq,
			Samples:       pb.samples,
			WindowStartTs: pb.startTS / 1000,
			WindowEndTs:   pb.endTS / 1000,
		},
	}}
	if err := f.sender.Send(msg); err != nil {
		slog.Warn("metrics batch send failed, will retry", "batch_seq", pb.batchSeq, "error", err)
		// Keep pending: retry next tick (central dedups replays).
		return
	}
	slog.Info("metrics batch sent", "batch_seq", pb.batchSeq, "samples", len(pb.samples))
}

// OnAck applies a MetricsAck: accepted deletes the held rows and advances the
// cursor; rejected drops the batch (samples stay, re-shipped next flush).
func (f *Flusher) OnAck(batchSeq int64, accepted bool, errMsg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending == nil || f.pending.batchSeq != batchSeq {
		return // stale or unknown ack
	}
	if !accepted {
		slog.Warn("metrics batch rejected", "batch_seq", batchSeq, "error", errMsg)
		f.pending = nil
		return
	}
	ids := make([]any, len(f.pending.rowIDs))
	for i, id := range f.pending.rowIDs {
		ids[i] = id
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	if _, err := f.db.Exec(`DELETE FROM samples WHERE rowid IN (`+ph+`)`, ids...); err != nil {
		slog.Warn("metrics ack: delete samples", "err", err)
	}
	if _, err := f.db.Exec(`UPDATE upload_cursor SET batch_seq = ?, last_ts = ?, updated_at = datetime('now') WHERE id = 1`,
		batchSeq, f.pending.endTS); err != nil {
		slog.Warn("metrics ack: advance cursor", "err", err)
	}
	slog.Info("metrics batch acked", "batch_seq", batchSeq, "deleted", len(ids))
	f.pending = nil
}

func (f *Flusher) cursorSeq() (int64, error) {
	var seq int64
	err := f.db.QueryRow(`SELECT batch_seq FROM upload_cursor WHERE id = 1`).Scan(&seq)
	if err == sql.ErrNoRows {
		_, _ = f.db.Exec(`INSERT INTO upload_cursor (id, batch_seq) VALUES (1, 0)`)
		return 0, nil
	}
	return seq, err
}

// Buffered returns the current ring size (diagnostics / heartbeat field).
func (f *Flusher) Buffered() int64 {
	var n int64
	_ = f.db.QueryRow(`SELECT COUNT(*) FROM samples`).Scan(&n)
	return n
}
