package rootd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// canary.mark is the safe root WRITE op: append-only JSON lines into the
// audit dir. The handler test pins the append semantics, the fsync'd line
// format, and the response counters; the destructive/admission behaviour is
// covered by the Server capacity tests.
func TestRegisterCanaryMark_AppendsLines(t *testing.T) {
	dir := t.TempDir()
	reg := NewRootRegistry()
	if err := RegisterCanaryMark(reg, dir); err != nil {
		t.Fatal(err)
	}
	spec, ok := reg.Get("canary.mark")
	if !ok {
		t.Fatal("canary.mark not registered")
	}
	if !spec.Destructive {
		t.Error("canary.mark must be Destructive (rides intent-first + admission)")
	}

	invoke := func(note, peer string) *vespercv1.CanaryMarkResponse {
		t.Helper()
		msg, err := spec.Handler(context.Background(), &vespercv1.CanaryMarkRequest{Note: note}, peer)
		if err != nil {
			t.Fatalf("handler(%q): %v", note, err)
		}
		resp, ok := msg.(*vespercv1.CanaryMarkResponse)
		if !ok {
			t.Fatalf("handler returned %T", msg)
		}
		return resp
	}

	r1 := invoke("first", "0:0")
	if r1.Lines != 1 || r1.BytesAppended <= 0 {
		t.Errorf("first mark: lines=%d bytes=%d", r1.Lines, r1.BytesAppended)
	}
	wantPath := filepath.Join(dir, "canary-marks.jsonl")
	if r1.Path != wantPath {
		t.Errorf("path = %s, want %s", r1.Path, wantPath)
	}

	r2 := invoke("", "997:988") // empty note -> "mark"
	if r2.Lines != 2 {
		t.Errorf("second mark: lines=%d, want 2", r2.Lines)
	}

	b, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("file lines = %d, want 2", len(lines))
	}
	if !strings.Contains(lines[0], `"note":"first"`) || !strings.Contains(lines[0], `"peer_uid":"0:0"`) {
		t.Errorf("line 1 = %s", lines[0])
	}
	if !strings.Contains(lines[1], `"note":"mark"`) || !strings.Contains(lines[1], `"peer_uid":"997:988"`) {
		t.Errorf("line 2 = %s", lines[1])
	}

	// 0640 on linux (group-readable for the agent-side tailer/forensics).
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(wantPath)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o640 {
			t.Errorf("mark file mode = %o, want 640", fi.Mode().Perm())
		}
	}
}
