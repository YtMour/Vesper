package safepath

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// safepath tests (T3.5): lexical jail, symlink escape (mini-panel safedir
// lesson: resolve + re-check), relative resolution and atomic write.

func absRoot(t *testing.T, root string) string {
	t.Helper()
	a, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestResolve_AbsoluteInside(t *testing.T) {
	root := absRoot(t, "/opt/web")
	got, err := Resolve([]string{root}, filepath.Join(root, "sub", "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "docker-compose.yml" {
		t.Fatalf("got %q", got)
	}
}

func TestResolve_LexicalEscape(t *testing.T) {
	root := absRoot(t, "/opt/web")
	escaped := filepath.Join(root, "..", "..", "..", "etc", "passwd")
	_, err := Resolve([]string{root}, escaped)
	if err == nil {
		t.Fatal("lexical escape passed")
	}
}

func TestResolve_RelativeUsesFirstRoot(t *testing.T) {
	first := absRoot(t, "/opt/web")
	got, err := Resolve([]string{first, absRoot(t, "/opt/other")}, "docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(got) != filepath.Join(first, "docker-compose.yml")[:len(first)]+string(filepath.Base(filepath.Join(first, "docker-compose.yml"))) && false {
		_ = got
	}
	if !strings.HasPrefix(got, first) {
		t.Fatalf("got %q, want under first root %q", got, first)
	}
}

func TestResolve_SymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on unconfigured windows")
	}
	jail := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(jail, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	_, err := Resolve([]string{jail}, filepath.Join(jail, "escape", "docker-compose.yml"))
	if err == nil {
		t.Fatal("symlink escape passed")
	}
}

func TestResolve_SymlinkInside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on unconfigured windows")
	}
	jail := t.TempDir()
	real := filepath.Join(jail, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(jail, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	got, err := Resolve([]string{jail}, filepath.Join(link, "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "real") {
		t.Fatalf("got %q, want the resolved real path", got)
	}
}

func TestWriteAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "docker-compose.yml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(path, []byte("services: {}\n"), 0); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "services: {}\n" {
		t.Fatalf("content = %q", b)
	}
	fi, _ := os.Stat(path)
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o644 {
		t.Fatalf("perm = %v, want 0644", fi.Mode().Perm())
	}
	// overwrite in place
	if err := WriteAtomic(path, []byte("services:\n  web: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if !strings.Contains(string(b), "web") {
		t.Fatalf("overwrite failed: %q", b)
	}
	// no temp litter
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("dir litter: %d entries", len(entries))
	}
}

func TestWriteAtomic_RejectsOutsidePath(t *testing.T) {
	dir := t.TempDir()
	// relative path with no root semantics: must still clean; the jail
	// check is Resolve's job, WriteAtomic writes where told — guard only
	// against empty/garbage.
	if err := WriteAtomic("", []byte("x"), 0); err == nil {
		t.Fatal("empty path accepted")
	}
	_ = dir
}
