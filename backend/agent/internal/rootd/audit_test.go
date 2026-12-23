package rootd

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

func newTestWriter(t *testing.T, rotation int64) (*AuditWriter, string) {
	t.Helper()
	dir := filepath.Join(shortTemp(t), "audit")
	w, err := NewAuditWriter(dir, rotation, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return w, dir
}

func shortTemp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "rdx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestAuditAppendResumeRotate(t *testing.T) {
	w, dir := newTestWriter(t, 0)
	for i := 0; i < 3; i++ {
		rec, err := w.Append(&vespercv1.RootdAuditRecord{Op: "canary.whoami", Result: "result"})
		if err != nil {
			t.Fatal(err)
		}
		if rec.EventId == "" {
			t.Error("event_id not assigned")
		}
	}
	gen, seq := w.Cursor()
	if gen != 1 || seq != 3 {
		t.Errorf("cursor: %d:%d", gen, seq)
	}

	// Resume: same dir, new writer instance.
	w2, err := NewAuditWriter(dir, 0, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()
	rec, _ := w2.Append(&vespercv1.RootdAuditRecord{Op: "x", Result: "result"})
	if rec.Seq != 4 || rec.Gen != 1 {
		t.Errorf("resume: %d:%d", rec.Gen, rec.Seq)
	}

	// Rotation: 500-byte rotation with printable fill -> the second append
	// rotates into generation 2. (NUL bytes would JSON-escape to \u0000 and
	// blow the line size past the rotation threshold.)
	w3, _ := NewAuditWriter(filepath.Join(dir, "rot"), 500, DefaultReserveBytes)
	defer w3.Close()
	big := strings.Repeat("x", 200)
	for i := 0; i < 2; i++ {
		if _, err := w3.Append(&vespercv1.RootdAuditRecord{
			Op: "fill", Result: "result", Error: string(big),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if g, _ := w3.Cursor(); g != 2 {
		t.Errorf("rotation gen: %d", g)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "rot", "rootd-audit-*.jsonl"))
	if len(files) != 2 {
		t.Errorf("files: %v", files)
	}
	// TruncatedGens marks the rotated-away generation.
	if gens := w3.TruncatedGens(); len(gens) == 0 || gens[0] != 1 {
		t.Errorf("truncated gens: %v", gens)
	}
}

func TestAuditJSONLRoundTrip(t *testing.T) {
	w, dir := newTestWriter(t, 0)
	w.Append(&vespercv1.RootdAuditRecord{Op: "canary.whoami", Result: "result", PeerUid: "0:0"})
	data, err := os.ReadFile(filepath.Join(dir, "rootd-audit-1.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var rec vespercv1.RootdAuditRecord
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&rec); err != nil {
		t.Fatal(err)
	}
	if rec.Op != "canary.whoami" || rec.Seq != 1 || rec.Gen != 1 || rec.PeerUid != "0:0" {
		t.Errorf("roundtrip: op=%s seq=%d gen=%d peer=%s", rec.Op, rec.Seq, rec.Gen, rec.PeerUid)
	}
}

// --- marker #14: gens_on_disk observability ----------------------------------

// TestGensOnDisk_CountsGenerationFiles pins the snapshot field: generation
// files on disk are counted; non-trail files (audit_state.json, reserve) are
// ignored. Usage() alone can hide the F3 equilibrium (truncate keeps usage
// under quota while gens keep being sacrificed) — gens_on_disk makes the
// ceiling observable.
func TestGensOnDisk_CountsGenerationFiles(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer aw.Close()

	if got := aw.GensOnDisk(); got != 1 {
		t.Fatalf("fresh writer: want 1 gen, got %d", got)
	}
	// Plant two more generations + a non-trail file.
	os.WriteFile(filepath.Join(dir, "rootd-audit-2.jsonl"), []byte("{}\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "rootd-audit-3.jsonl"), []byte("{}\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "audit_state.json"), []byte("{}"), 0o640)
	if got := aw.GensOnDisk(); got != 3 {
		t.Fatalf("want 3 gens, got %d", got)
	}
	// Delete one -> 2.
	os.Remove(filepath.Join(dir, "rootd-audit-2.jsonl"))
	if got := aw.GensOnDisk(); got != 2 {
		t.Fatalf("after delete: want 2 gens, got %d", got)
	}

	// The snapshot carries it through SaveSnapshot.
	reg := NewRootRegistry()
	srv := NewServer(reg, aw, nil)
	snap := srv.Snapshot()
	if snap.GensOnDisk != 2 {
		t.Fatalf("snapshot gens_on_disk = %d, want 2", snap.GensOnDisk)
	}
}

// TestTruncate_BelowTierWarning pins the marker #14 warn path: a truncation
// while admission tier < 75 logs the equilibrium warning (slog capture) —
// usage-based tiers say "healthy" while generations are being sacrificed.
func TestTruncate_BelowTierWarning(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer aw.Close()
	// Plant an older gen to truncate.
	os.WriteFile(filepath.Join(dir, "rootd-audit-1.jsonl"), []byte("{}\n"), 0o640)
	aw.mu.Lock()
	aw.gen = 3
	aw.file.Close()
	aw.openCurrent()
	aw.mu.Unlock()

	reg := NewRootRegistry()
	srv := NewServer(reg, aw, nil)
	r, err := NewReserveWriter(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	srv.SetReserve(r)
	// Usage ~0 of 512MB default quota -> tier 0 (< 75): the warn path fires.
	srv.SetAdmission(NewAdmission(DefaultAdmissionQuota, func() int64 { return 0 }))

	var buf strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	ok := srv.truncateOldestLocked()
	slog.SetDefault(old)

	if !ok {
		t.Fatal("truncate should succeed")
	}
	if !strings.Contains(buf.String(), "truncated below warning tier") {
		t.Errorf("missing below-tier warning:\n%s", buf.String())
	}
}
