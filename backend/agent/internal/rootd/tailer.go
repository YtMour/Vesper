package rootd

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// AuditTailer forwards rootd's JSONL audit trail to central as RootdAuditBatch
// messages. It tracks (path, offset) in the agent's meta store so restarts
// resume; the active file is the highest-generation rootd-audit-<gen>.jsonl
// in the audit dir (rootd rotates by bumping the generation).
type AuditTailer struct {
	auditDir string
	meta     MetaStore
	sender   BatchSender
	every    time.Duration

	mu      sync.Mutex
	lastGen int64
	lastSeq int64

	// Marker #11: in-flight batch tracking. The ack must only confirm what
	// is persisted, so a shipped batch's pre-ship offset is remembered until
	// its AuditAck arrives; failed seqs rewind the offset and the window
	// re-ships (central dedups by source_event_id).
	inFlight *shipWindow
	// parkRetries counts consecutive failed re-ships of the same window.
	// After auditParkAfter failures the window is abandoned (offset stays
	// rewound, warning surfaced) so one permanently-bad record cannot pin
	// the tailer forever.
	parkRetries int
}

// shipWindow is one in-flight RootdAuditBatch.
type shipWindow struct {
	path         string // file the batch was read from
	offsetBefore int64  // pre-ship offset (rewind target)
	gen          int64
	fromSeq      int64
	toSeq        int64
}

// MetaStore is the subset of the agent store the tailer needs (vesper.db meta).
type MetaStore interface {
	MetaGet(key string) (string, error)
	MetaSet(key, value string) error
}

// BatchSender ships agent messages (the control stream).
type BatchSender interface {
	Send(m *vespercv1.AgentMessage) error
}

// NewAuditTailer builds the tailer. every <= 0 defaults to 5s.
func NewAuditTailer(auditDir string, meta MetaStore, sender BatchSender, every time.Duration) *AuditTailer {
	if every <= 0 {
		every = 5 * time.Second
	}
	return &AuditTailer{auditDir: auditDir, meta: meta, sender: sender, every: every}
}

// latestTrail returns the highest-generation audit file path.
func (t *AuditTailer) latestTrail() (string, error) {
	entries, err := os.ReadDir(t.auditDir)
	if err != nil {
		return "", err
	}
	best, bestGen := "", -1
	for _, ent := range entries {
		rest, ok := strings.CutPrefix(ent.Name(), "rootd-audit-")
		if !ok {
			continue
		}
		genStr, ok := strings.CutSuffix(rest, ".jsonl")
		if !ok {
			continue
		}
		gen, err := strconv.Atoi(genStr)
		if err != nil {
			continue
		}
		if gen > bestGen {
			bestGen, best = gen, ent.Name()
		}
	}
	if best == "" {
		return "", os.ErrNotExist
	}
	return t.auditDir + "/" + best, nil
}

// Run tails until ctx ends.
func (t *AuditTailer) Run(ctx context.Context) {
	tick := time.NewTicker(t.every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			t.Poll()
		}
	}
}

// Poll ships whatever new lines exist since the last poll.
func (t *AuditTailer) Poll() {
	path, err := t.latestTrail()
	if err != nil {
		return // trail not created yet
	}
	offset := int64(0)
	if saved, err := t.meta.MetaGet("rootd_audit_offset"); err == nil && saved != "" {
		if v, e := strconv.ParseInt(saved, 10, 64); e == nil {
			offset = v
		}
	}
	savedPath, _ := t.meta.MetaGet("rootd_audit_path")

	f, err := os.Open(path)
	if err != nil {
		return // trail not created yet
	}
	defer func() { _ = f.Close() }()

	if savedPath != path {
		// Generation rollover (or fresh start): restart from the head.
		offset = 0
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			offset = 0 // truncated/replaced: restart
		}
	}

	var batch []*vespercv1.RootdAuditRecord
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	newOffset := offset
	for scanner.Scan() {
		line := scanner.Bytes()
		newOffset += int64(len(line)) + 1
		if len(line) == 0 {
			continue
		}
		var rec vespercv1.RootdAuditRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			continue // torn write: skip (rotation boundary)
		}
		batch = append(batch, &rec)
	}
	if len(batch) == 0 || newOffset == offset {
		return
	}
	msg := &vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_AuditBatch{
		AuditBatch: &vespercv1.RootdAuditBatch{
			Gen:     batch[0].Gen,
			FromSeq: batch[0].Seq,
			Records: batch,
			Channel: "rootd_jsonl",
		},
	}}
	if err := t.sender.Send(msg); err != nil {
		slog.Debug("rootd audit ship", "error", err) // retry next poll (offset unchanged)
		return
	}
	// Meta persistence is best-effort: on failure the offset stays behind
	// and the next cycle re-reads the tail (at-least-once, dedup by seq).
	_ = t.meta.MetaSet("rootd_audit_offset", strconv.FormatInt(newOffset, 10))
	_ = t.meta.MetaSet("rootd_audit_path", path)
	t.mu.Lock()
	t.lastGen = batch[len(batch)-1].Gen
	t.lastSeq = batch[len(batch)-1].Seq
	// Marker #11: remember the pre-ship offset until the ack arrives. An
	// ack carrying failed_seqs rewinds to offsetBefore and re-ships; the
	// previous window (if any) is superseded — its records were already
	// reported failed and will ride this window's re-ship only if this
	// window covers them (same trail, sequential reads), otherwise the
	// park path below surfaces them.
	t.inFlight = &shipWindow{
		path: path, offsetBefore: offset,
		gen: batch[0].Gen, fromSeq: batch[0].Seq, toSeq: batch[len(batch)-1].Seq,
	}
	t.mu.Unlock()
	slog.Info("rootd audit shipped", "records", len(batch), "gen", batch[0].Gen)
}

// auditParkAfter is how many consecutive failed re-ships of the same window
// are attempted before the window is abandoned (offset stays rewound,
// warning surfaced). Prevents one permanently-bad record from pinning the
// tailer: the audit trail on disk keeps the record; central logs the loss.
const auditParkAfter = 3

// HandleAuditAck applies an AuditAck from central (marker #11). Only the
// window matching the ack's (gen, from-range) is actionable; failed_seqs
// non-empty rewinds the offset to the window's pre-ship value so the next
// Poll re-ships it. Empty failed_seqs clears the window (full success).
func (t *AuditTailer) HandleAuditAck(ack *vespercv1.AuditAck) {
	if ack == nil {
		return
	}
	t.mu.Lock()
	win := t.inFlight
	if win == nil {
		t.mu.Unlock()
		return // stale or unknown ack (e.g. after restart)
	}
	if ack.Gen != win.gen || ack.MaxSeq < win.fromSeq {
		t.mu.Unlock()
		return // ack for another generation/window: ignore
	}
	if len(ack.FailedSeqs) == 0 {
		t.inFlight = nil // persisted in full
		t.parkRetries = 0
		t.mu.Unlock()
		return
	}
	// Partial failure: rewind to the pre-ship offset. The next Poll
	// re-reads the window from offsetBefore and re-ships; ON CONFLICT
	// (source_event_id) on central absorbs records that did land.
	t.parkRetries++
	park := t.parkRetries >= auditParkAfter
	// Both paths rewind to the pre-ship offset; the park path additionally
	// abandons the window so one permanently-bad record cannot pin the
	// tailer forever (records stay on the rootd trail; central logs the
	// loss via the warning + audit_state write_failures).
	_ = t.meta.MetaSet("rootd_audit_offset", strconv.FormatInt(win.offsetBefore, 10))
	_ = t.meta.MetaSet("rootd_audit_path", win.path)
	if park {
		t.inFlight = nil
		t.parkRetries = 0
	}
	failed := len(ack.FailedSeqs)
	t.mu.Unlock()
	if park {
		slog.Warn("rootd audit window parked after repeated insert failures",
			"gen", win.gen, "from_seq", win.fromSeq, "to_seq", win.toSeq,
			"failed_seqs", failed, "offset", win.offsetBefore,
			"hint", "records stay on the rootd trail; central audit lost the window")
		return
	}
	slog.Warn("rootd audit batch partially failed; rewinding for re-ship",
		"gen", win.gen, "from_seq", win.fromSeq, "to_seq", win.toSeq,
		"failed_seqs", failed, "rewind_to", win.offsetBefore, "attempt", t.parkRetries)
}

// Cursor reports the last shipped (gen, seq) watermark for heartbeats.
func (t *AuditTailer) Cursor() (int64, int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastGen, t.lastSeq
}
