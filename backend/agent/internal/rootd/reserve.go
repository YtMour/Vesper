package rootd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// Emergency Audit Reserve (ADR-0011): a dedicated 1MB writer-quotas area for
// CRITICAL events only — audit.truncated, audit.capacity_warning,
// audit.recovered, audit.reserve_exhausted. Normal audit records (op records,
// Intent, Result) never touch it: the writer is separate and the fd is bound
// to the reserve area.
//
// Layout under <audit_dir>/.reserve/:
//   - events.jsonl  0600, critical-event JSONL, every write fsynced
//   - cursor        0600, forwarded watermark (bytes consumed by the agent)
//
// The quota is enforced by the writer (written + len(line) > quota →
// exhausted), not by filesystem quotas.
type ReserveWriter struct {
	mu   sync.Mutex
	dir  string
	file *os.File
	path string
	// cursorPath is the persisted forwarded watermark file (.reserve/cursor).
	cursorPath string
	quota      int64

	written     int64 // bytes currently in events.jsonl
	cursor      int64 // forwarded watermark
	dropped     int64 // audit_reserve_dropped_total
	writeFails  int64 // reserve write/fsync failures
	exhausted   bool
	lastWarning int64 // tier of the last capacity_warning (throttle)
}

// Reserve critical event kinds (ADR-0011).
const (
	ReserveEventTruncated = "audit.truncated"
	ReserveEventCapacity  = "audit.capacity_warning"
	ReserveEventRecovered = "audit.recovered"
	ReserveEventExhausted = "audit.reserve_exhausted"
)

// ErrReserveExhausted: the reserve quota is full; the event was dropped.
var ErrReserveExhausted = errors.New("rootd: reserve exhausted")

// NewReserveWriter opens (or resumes) the reserve in auditDir.
// Recovery (ADR-0011): cursor > file size → reset to zero and re-read from
// the head (critical events are idempotent by event_id).
func NewReserveWriter(auditDir string, quota int64) (*ReserveWriter, error) {
	if quota <= 0 {
		quota = DefaultReserveBytes
	}
	dir := filepath.Join(auditDir, ".reserve")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// The audit dir is setgid (2750) so the tailer reads new generations
	// with the agent group; a fresh subdirectory inherits the setgid bit —
	// clear it so .reserve is exactly 0700 root-owned (ADR-0011 §121).
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	r := &ReserveWriter{dir: dir, quota: quota}
	r.path = filepath.Join(dir, "events.jsonl")
	r.cursorPath = filepath.Join(dir, "cursor")

	f, err := os.OpenFile(r.path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	if errors.Is(err, fs.ErrExist) {
		// Restart: the reserve already exists; reopen without EXCL.
		f, err = os.OpenFile(r.path, os.O_RDWR, 0)
		if err != nil {
			return nil, err
		}
	}
	r.file = f
	// Physical preallocation (ADR-0011 §125): ftruncate caps events.jsonl at
	// the reserve quota, so the reserve bytes physically exist from first
	// boot — the whole point of the reserve is that critical events can still
	// be written when the audit disk is full. Idempotent across restarts.
	if err := f.Truncate(quota); err != nil {
		return nil, err
	}
	// Data watermark = end of the last complete JSONL line. The file is now
	// always `quota` bytes; the preallocated tail is zero padding, so file
	// size no longer tells how much data was written.
	r.written = r.dataWatermark()
	r.cursor = r.loadCursor()
	if r.cursor > r.written {
		// Corrupt watermark: re-read from the head.
		r.cursor = 0
	}
	return r, nil
}

// dataWatermark returns the offset just past the last '\n' in events.jsonl
// (complete-lines-only discipline, ADR-0011 corruption recovery). The
// zero-padding tail after the watermark is reserved space, not data.
func (r *ReserveWriter) dataWatermark() int64 {
	b, err := os.ReadFile(r.path)
	if err != nil {
		return 0
	}
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] == '\n' {
			return int64(i + 1)
		}
	}
	return 0
}

func (r *ReserveWriter) loadCursor() int64 {
	b, err := os.ReadFile(r.cursorPath)
	if err != nil {
		return 0
	}
	var c int64
	if _, err := fmt.Sscanf(string(b), "%d", &c); err != nil {
		return 0
	}
	if c < 0 {
		return 0
	}
	return c
}

func (r *ReserveWriter) saveCursor() {
	_ = os.WriteFile(r.cursorPath, []byte(fmt.Sprintf("%d", r.cursor)), 0o600)
}

// AppendCritical writes one critical event. Every write is fsynced (the
// reserve is 1MB; no periodic batching). Returns ErrReserveExhausted when
// the quota would be exceeded — the event is dropped and counted.
func (r *ReserveWriter) AppendCritical(rec *vespercv1.RootdAuditRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	line, err := json.Marshal(rec)
	if err != nil {
		r.writeFails++
		return err
	}
	line = append(line, '\n')
	if r.written+int64(len(line)) > r.quota {
		r.exhausted = true
		r.dropped++
		return ErrReserveExhausted
	}
	if _, err := r.file.Write(line); err != nil {
		r.writeFails++
		r.exhausted = true
		return err
	}
	if err := r.file.Sync(); err != nil {
		r.writeFails++
		return err
	}
	r.written += int64(len(line))
	return nil
}

// MarkForwarded advances the cursor after the agent shipped n bytes of
// reserve events. When an exhausted reserve drains, an audit.recovered
// critical event is appended (ADR-0011 recovery flow).
func (r *ReserveWriter) MarkForwarded(n int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cursor += n
	if r.cursor > r.written {
		r.cursor = r.written
	}
	r.saveCursor()
	if r.exhausted && r.cursor >= r.written {
		r.exhausted = false
		return r.appendCriticalLocked(&vespercv1.RootdAuditRecord{
			Op: ReserveEventRecovered, Result: "result",
		})
	}
	return nil
}

// ReserveStats is the observability snapshot (heartbeat + audit_state.json).
type ReserveStats struct {
	Written    int64 `json:"written"`
	Cursor     int64 `json:"cursor"`
	Quota      int64 `json:"quota"`
	Dropped    int64 `json:"dropped"`
	WriteFails int64 `json:"write_fails"`
	Exhausted  bool  `json:"exhausted"`
}

// Stats returns the reserve snapshot.
func (r *ReserveWriter) Stats() ReserveStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ReserveStats{
		Written: r.written, Cursor: r.cursor, Quota: r.quota,
		Dropped: r.dropped, WriteFails: r.writeFails, Exhausted: r.exhausted,
	}
}

// CapacityWarning appends a capacity_warning critical event, throttled per
// tier (75/90/100) so a saturated writer emits one event per tier.
func (r *ReserveWriter) CapacityWarning(tierPct int64, usage, quota int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastWarning >= tierPct {
		return
	}
	r.lastWarning = tierPct
	_ = r.appendCriticalLocked(&vespercv1.RootdAuditRecord{
		Op: ReserveEventCapacity, Result: "intent",
		ParamsRedacted: fmt.Sprintf("tier=%d%% usage=%d quota=%d", tierPct, usage, quota),
	})
}

// appendCriticalLocked writes without re-locking (callers hold r.mu).
func (r *ReserveWriter) appendCriticalLocked(rec *vespercv1.RootdAuditRecord) error {
	line, err := json.Marshal(rec)
	if err != nil {
		r.writeFails++
		return err
	}
	line = append(line, '\n')
	if r.written+int64(len(line)) > r.quota {
		r.exhausted = true
		r.dropped++
		return ErrReserveExhausted
	}
	if _, err := r.file.Write(line); err != nil {
		r.writeFails++
		return err
	}
	if err := r.file.Sync(); err != nil {
		r.writeFails++
		return err
	}
	r.written += int64(len(line))
	return nil
}

// Close releases the reserve file.
func (r *ReserveWriter) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		return r.file.Close()
	}
	return nil
}
