package rootd

import (
	"bytes"
	"encoding/json"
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
