// Package rootd is the root Helper (ADR-0011): a root process listening on
// a UDS, accepting PrivilegedService Invoke calls from the low-privilege
// agent, checking SO_PEERCRED against a whitelist, executing fixed typed ops
// (P1: canary.whoami) and writing a two-phase JSONL audit trail.
package rootd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/ops"
)

const (
	// DefaultRotationBytes rotates the JSONL at 32MB.
	DefaultRotationBytes = 32 * 1024 * 1024
	// DefaultReserveBytes stops writing when free space drops below 1MB
	// (audit_capacity instead of a full disk).
	DefaultReserveBytes = 1 * 1024 * 1024
)

// AuditWriter appends RootdAuditRecord JSON lines with gen/seq coordinates.
// State (gen, seq) persists in audit_state.json beside the trail so a rootd
// restart continues the same generation counters.
type AuditWriter struct {
	mu            sync.Mutex
	dir           string
	rotation      int64
	reserve       int64
	gen           int64
	seq           int64
	file          *os.File
	path          string
	size          int64
	truncatedGens []int64
}

// NewAuditWriter opens (or resumes) the audit trail in dir.
func NewAuditWriter(dir string, rotation, reserve int64) (*AuditWriter, error) {
	if rotation <= 0 {
		rotation = DefaultRotationBytes
	}
	if reserve <= 0 {
		reserve = DefaultReserveBytes
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	w := &AuditWriter{dir: dir, rotation: rotation, reserve: reserve}
	if err := w.loadState(); err != nil {
		return nil, err
	}
	if err := w.openCurrent(); err != nil {
		return nil, err
	}
	return w, nil
}

// State is the persisted gen/seq cursor.
type State struct {
	Gen int64 `json:"gen"`
	Seq int64 `json:"seq"`
}

func (w *AuditWriter) statePath() string { return filepath.Join(w.dir, "audit_state.json") }

func (w *AuditWriter) loadState() error {
	b, err := os.ReadFile(w.statePath())
	if os.IsNotExist(err) {
		w.gen = 1
		w.seq = 0
		return nil
	}
	if err != nil {
		return err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}
	w.gen, w.seq = st.Gen, st.Seq
	if w.gen == 0 {
		w.gen = 1
	}
	return nil
}

func (w *AuditWriter) saveState() {
	b, _ := json.Marshal(State{Gen: w.gen, Seq: w.seq})
	_ = os.WriteFile(w.statePath(), b, 0o640)
}

func (w *AuditWriter) openCurrent() error {
	w.path = filepath.Join(w.dir, fmt.Sprintf("rootd-audit-%d.jsonl", w.gen))
	st, err := os.Stat(w.path)
	if err == nil {
		w.size = st.Size()
		f, err := os.OpenFile(w.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
		if err != nil {
			return err
		}
		w.file = f
		return nil
	}
	f, err := os.OpenFile(w.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	w.file = f
	w.size = 0
	return nil
}

// Rotate forces a generation bump (new file, seq restarts at 0).
func (w *AuditWriter) Rotate() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.rotateLocked()
}

func (w *AuditWriter) rotateLocked() error {
	if w.file != nil {
		_ = w.file.Close() // fsync-per-append: close cannot lose data
	}
	w.gen++
	w.seq = 0
	w.truncatedGens = append(w.truncatedGens, w.gen-1)
	if len(w.truncatedGens) > 8 {
		w.truncatedGens = w.truncatedGens[len(w.truncatedGens)-8:]
	}
	return w.openCurrent()
}

// Append writes one audit record, assigning event_id/gen/seq/ts when unset.
// Returns the record as written.
func (w *AuditWriter) Append(rec *vespercv1.RootdAuditRecord) (*vespercv1.RootdAuditRecord, error) {
	return w.append(rec, false)
}

// AppendSync writes one audit record and fsyncs it before returning.
// Intent records (ADR-0011: intent persisted BEFORE execution) use this —
// a crash after execution must not lose the intent.
func (w *AuditWriter) AppendSync(rec *vespercv1.RootdAuditRecord) (*vespercv1.RootdAuditRecord, error) {
	return w.append(rec, true)
}

func (w *AuditWriter) append(rec *vespercv1.RootdAuditRecord, fsync bool) (*vespercv1.RootdAuditRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if rec.EventId == "" {
		u, err := uuid.NewV7()
		if err != nil {
			return nil, err
		}
		rec.EventId = u.String()
	}
	if rec.Ts == 0 {
		rec.Ts = time.Now().UnixMilli()
	}
	// Reserve check: stop writing when free space is exhausted.
	if free, ok := freeSpace(w.dir); ok && free < w.reserve {
		return rec, fmt.Errorf("audit_capacity: free %d < reserve %d", free, w.reserve)
	}
	w.seq++
	rec.Gen = w.gen
	rec.Seq = w.seq
	line, err := json.Marshal(rec)
	if err != nil {
		w.seq--
		return nil, err
	}
	line = append(line, '\n')
	if w.size+int64(len(line)) > w.rotation {
		if err := w.rotateLocked(); err != nil {
			w.seq--
			return nil, err
		}
		w.seq++
		rec.Gen = w.gen
		rec.Seq = w.seq
		line, err = json.Marshal(rec)
		if err != nil {
			w.seq--
			return nil, err
		}
		line = append(line, '\n')
	}
	if _, err := w.file.Write(line); err != nil {
		w.seq--
		return nil, err
	}
	if fsync {
		if err := w.file.Sync(); err != nil {
			w.seq--
			return nil, err
		}
	}
	w.size += int64(len(line))
	w.saveState()
	return rec, nil
}

// Dir is the audit directory.
func (w *AuditWriter) Dir() string { return w.dir }

// Gen is the current generation.
func (w *AuditWriter) Gen() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.gen
}

// Usage is the total bytes across all generation files in the audit dir
// (the admission gate's "written" input — ADR-0011 reserve-based accounting).
// The current generation's size comes from memory: on Windows an open handle
// can report a stale directory-entry size.
func (w *AuditWriter) Usage() int64 {
	w.mu.Lock()
	curPath, curSize := w.path, w.size
	w.mu.Unlock()
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return curSize
	}
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !strings.HasPrefix(e.Name(), "rootd-audit-") || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		if filepath.Join(w.dir, e.Name()) == curPath {
			total += curSize
			continue
		}
		if fi, err := e.Info(); err == nil {
			total += fi.Size()
		}
	}
	return total
}

// GensOnDisk counts the generation files currently on disk (marker #14).
func (w *AuditWriter) GensOnDisk() int64 {
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return 0
	}
	var n int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "rootd-audit-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if _, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(name, "rootd-audit-"), ".jsonl"), 10, 64); err == nil {
			n++
		}
	}
	return n
}

// StateSnapshot is the full observability state persisted beside the trail
// (audit_state.json) for the agent heartbeat to report.
type StateSnapshot struct {
	Gen                int64 `json:"gen"`
	Seq                int64 `json:"seq"`
	UsageBytes         int64 `json:"usage_bytes"`
	ReserveWritten     int64 `json:"reserve_written"`
	ReserveCursor      int64 `json:"reserve_cursor"`
	ReserveQuota       int64 `json:"reserve_quota"`
	ReserveDropped     int64 `json:"reserve_dropped"`
	ReserveExhausted   bool  `json:"reserve_exhausted"`
	WriteFailures      int64 `json:"write_failures"`
	DroppedEvents      int64 `json:"dropped_events"`
	TruncatedGensTotal int64 `json:"truncated_gens_total"`
	// GensOnDisk: generation files currently on disk. Usage() caps below
	// quota while truncate keeps freeing space (the F3 equilibrium: 32908
	// shots flowed while usage stayed < quota and no tier warning fired).
	// A falling gens_on_disk with a rising truncated_gens_total is the
	// observable signal for that silent ceiling (marker #14).
	GensOnDisk int64 `json:"gens_on_disk"`
}

// SaveSnapshot persists the observability snapshot (gen/seq filled in here).
func (w *AuditWriter) SaveSnapshot(snap StateSnapshot) {
	w.mu.Lock()
	snap.Gen, snap.Seq = w.gen, w.seq
	w.mu.Unlock()
	b, _ := json.Marshal(snap)
	_ = os.WriteFile(w.statePath(), b, 0o640)
}

// TruncatedGens returns generations whose head may have been lost (rotation
// marker for the loss report).
func (w *AuditWriter) TruncatedGens() []int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]int64, len(w.truncatedGens))
	copy(out, w.truncatedGens)
	return out
}

// Cursor returns the current (gen, seq).
func (w *AuditWriter) Cursor() (int64, int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.gen, w.seq
}

// Close flushes the file handle.
func (w *AuditWriter) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		_ = w.file.Close() // fsync-per-append: close cannot lose data
		w.file = nil
	}
}

// CurrentPath exposes the active trail file (tailer).
func (w *AuditWriter) CurrentPath() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.path
}

func freeSpace(dir string) (int64, bool) {
	total, free, err := ops.DiskUsage(dir)
	if err != nil || total == 0 {
		return 0, false
	}
	return free, true
}
