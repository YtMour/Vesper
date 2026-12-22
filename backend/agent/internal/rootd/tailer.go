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
	t.mu.Unlock()
	slog.Info("rootd audit shipped", "records", len(batch), "gen", batch[0].Gen)
}

// Cursor reports the last shipped (gen, seq) watermark for heartbeats.
func (t *AuditTailer) Cursor() (int64, int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastGen, t.lastSeq
}
