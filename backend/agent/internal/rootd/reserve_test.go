package rootd

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

func TestReserveWriter_Creation(t *testing.T) {
	dir := t.TempDir()
	r, err := NewReserveWriter(dir, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	// .reserve dir 0700 + events.jsonl 0600 (permission-bit assertions are
	// linux-only; windows/MSYS reports 0777/0666 regardless of the mode).
	if runtime.GOOS == "windows" {
		return
	}
	dfi, err := os.Stat(filepath.Join(dir, ".reserve"))
	if err != nil {
		t.Fatal(err)
	}
	if dfi.Mode().Perm() != 0o700 {
		t.Errorf("reserve dir mode = %o, want 700", dfi.Mode().Perm())
	}
	fi, err := os.Stat(filepath.Join(dir, ".reserve", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("events.jsonl mode = %o, want 600", fi.Mode().Perm())
	}

	// A setgid audit dir (2750, the production layout) leaks the setgid bit
	// into fresh subdirs — .reserve must end up exactly 0700.
	if err := os.Chmod(dir, 0o2750); err != nil {
		t.Fatal(err)
	}
	r2, err := NewReserveWriter(dir, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	dfi2, err := os.Stat(filepath.Join(dir, ".reserve"))
	if err != nil {
		t.Fatal(err)
	}
	if dfi2.Mode()&os.ModeSetgid != 0 {
		t.Errorf("reserve dir inherited setgid (mode %v)", dfi2.Mode())
	}
}

func TestReserveWriter_AppendCritical_QuotaEnforced(t *testing.T) {
	dir := t.TempDir()
	r, err := NewReserveWriter(dir, 64) // tiny quota
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	rec := &vespercv1.RootdAuditRecord{Op: ReserveEventCapacity, Result: "intent"}
	if err := r.AppendCritical(rec); err != nil {
		t.Fatal(err)
	}
	// Fill until exhausted.
	drops := 0
	for i := 0; i < 20; i++ {
		if err := r.AppendCritical(&vespercv1.RootdAuditRecord{Op: ReserveEventCapacity, Result: "intent"}); err != nil {
			drops++
			if err != ErrReserveExhausted {
				t.Fatalf("drop %d: %v, want ErrReserveExhausted", i, err)
			}
		}
	}
	if drops == 0 {
		t.Fatal("quota never enforced")
	}
	st := r.Stats()
	if st.Dropped != int64(drops) {
		t.Errorf("dropped = %d, want %d", st.Dropped, drops)
	}
	if !st.Exhausted {
		t.Error("exhausted = false, want true")
	}
	if st.Written > st.Quota {
		t.Errorf("written %d > quota %d", st.Written, st.Quota)
	}
}

func TestReserveWriter_CursorRecovery(t *testing.T) {
	dir := t.TempDir()
	r, err := NewReserveWriter(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := r.AppendCritical(&vespercv1.RootdAuditRecord{Op: ReserveEventCapacity, Result: "intent"}); err != nil {
			t.Fatal(err)
		}
	}
	st := r.Stats()
	if err := r.MarkForwarded(st.Written); err != nil {
		t.Fatal(err)
	}
	r.Close()

	// Restart: cursor persisted.
	r2, err := NewReserveWriter(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	if r2.Stats().Cursor != st.Written {
		t.Errorf("cursor = %d, want %d", r2.Stats().Cursor, st.Written)
	}

	// Corrupt watermark: cursor > size → reset to zero.
	os.WriteFile(filepath.Join(dir, ".reserve", "cursor"), []byte("999999"), 0o600)
	r3, err := NewReserveWriter(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Close()
	if r3.Stats().Cursor != 0 {
		t.Errorf("corrupt cursor not reset: %d", r3.Stats().Cursor)
	}
}

func TestReserveWriter_CapacityWarningThrottle(t *testing.T) {
	dir := t.TempDir()
	r, err := NewReserveWriter(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.CapacityWarning(75, 400, 512)
	r.CapacityWarning(75, 400, 512) // throttled
	r.CapacityWarning(90, 470, 512) // new tier
	b, err := os.ReadFile(filepath.Join(dir, ".reserve", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := 0
	for _, c := range string(b) {
		if c == '\n' {
			lines++
		}
	}
	if lines != 2 {
		t.Errorf("warning lines = %d, want 2 (75 throttled, 90 new)", lines)
	}
}

func TestReserveWriter_NormalRecordsDontTouch(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer aw.Close()
	r, err := NewReserveWriter(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	// Normal audit records must not consume the reserve.
	for i := 0; i < 10; i++ {
		if _, err := aw.Append(&vespercv1.RootdAuditRecord{Op: "sys.info", Result: "result"}); err != nil {
			t.Fatal(err)
		}
	}
	if r.Stats().Written != 0 {
		t.Errorf("reserve written = %d, want 0 (normal records must not touch reserve)", r.Stats().Written)
	}
	// Reserve file is separate from the trail.
	if aw.Usage() == 0 {
		t.Error("trail usage = 0")
	}
}

// F1: physical preallocation — events.jsonl is capped at the reserve quota
// at creation (ftruncate, ADR-0011 §125), so the reserve bytes physically
// exist from first boot and survive a full audit disk.
func TestReserveWriter_PhysicalPreallocation(t *testing.T) {
	dir := t.TempDir()
	r, err := NewReserveWriter(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	fi, err := os.Stat(filepath.Join(dir, ".reserve", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != 4096 {
		t.Errorf("reserve file size = %d, want 4096 (physical preallocation)", fi.Size())
	}
	if r.Stats().Written != 0 {
		t.Errorf("written = %d on a fresh reserve, want 0", r.Stats().Written)
	}
}

// Restart over the preallocated file: the data watermark is the last
// complete JSONL line, never the file size — otherwise every restart would
// report the reserve as full.
func TestReserveWriter_RestartOverPreallocatedTail(t *testing.T) {
	dir := t.TempDir()
	r, err := NewReserveWriter(dir, 1024)
	if err != nil {
		t.Fatal(err)
	}
	rec := &vespercv1.RootdAuditRecord{Op: ReserveEventTruncated, Result: "intent"}
	if err := r.AppendCritical(rec); err != nil {
		t.Fatal(err)
	}
	w1 := r.Stats().Written
	r.Close()

	r2, err := NewReserveWriter(dir, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	if got := r2.Stats().Written; got != w1 {
		t.Errorf("restart written = %d, want %d (last complete line, not file size)", got, w1)
	}
	// Append still works after restart: the zero-padding tail is reserved
	// space, not written data (no false exhaustion).
	if err := r2.AppendCritical(&vespercv1.RootdAuditRecord{Op: ReserveEventRecovered, Result: "result"}); err != nil {
		t.Errorf("append after restart: %v", err)
	}
	fi, err := os.Stat(filepath.Join(dir, ".reserve", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != 1024 {
		t.Errorf("file size = %d, want 1024 (capped by ftruncate)", fi.Size())
	}
}
