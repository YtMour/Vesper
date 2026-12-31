package fileops

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidatePath(t *testing.T) {
	good := map[string]string{
		"":            "/",
		"/":           "/",
		"/etc":        "/etc",
		"/etc/nginx":  "/etc/nginx",
		"/etc/nginx/": "/etc/nginx",
		"/a//b":       "/a/b",
		"/a/./b":      "/a/b",
	}
	for in, want := range good {
		got, err := ValidatePath(in)
		if err != nil || got != want {
			t.Errorf("ValidatePath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"etc/nginx",                // not absolute
		"../etc",                   // not absolute
		"/etc/../etc/shadow",       // ".." element
		"/etc/..",                  // ".." element
		"/etc\\nginx",              // backslash
		"/etc/\x01x",               // control character
		strings.Repeat("/a", 3000), // > MaxPath (6000 bytes)
	}
	for _, in := range bad {
		if got, err := ValidatePath(in); err == nil {
			t.Errorf("ValidatePath(%q) = %q, nil; want error", in, got)
		}
	}
}

func TestValidName(t *testing.T) {
	if !ValidName("nginx.conf") {
		t.Error("good name rejected")
	}
	for _, s := range []string{"", ".", "..", "a/b", "a\\b", strings.Repeat("x", 256), "a\nb"} {
		if ValidName(s) {
			t.Errorf("ValidName(%q) accepted", s)
		}
	}
}

func TestParseMode(t *testing.T) {
	cases := map[string]uint32{"755": 0o755, "0755": 0o755, "644": 0o644, "0": 0, "0644": 0o644, "7777": 0o7777, "0755 ": 0o755}
	for in, want := range cases {
		got, err := ParseMode(in)
		if err != nil || got != want {
			t.Errorf("ParseMode(%q) = %o, %v; want %o", in, got, err, want)
		}
	}
	for _, in := range []string{"", "888", "12345", "abc", "0o"} {
		if _, err := ParseMode(in); err == nil {
			t.Errorf("ParseMode(%q) accepted", in)
		}
	}
}

func TestModeString(t *testing.T) {
	cases := map[os.FileMode]string{
		0o644: "rw-r--r--",
		0o755: "rwxr-xr-x",
		0o600: "rw-------",
	}
	for m, want := range cases {
		if got := ModeString(m); got != want {
			t.Errorf("ModeString(%o) = %q; want %q", m, got, want)
		}
	}
}

func TestListDirsFirst(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"zebra.txt", "alpha.txt", "Mdir"} {
		if strings.HasSuffix(n, ".txt") {
			os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644)
		} else {
			os.Mkdir(filepath.Join(dir, n), 0o755)
		}
	}
	res, err := NewOSBackend().List(filepath.ToSlash(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 3 {
		t.Fatalf("entries = %d", len(res.Entries))
	}
	if !res.Entries[0].IsDir {
		t.Error("dir not first")
	}
	if res.Entries[1].Name != "alpha.txt" {
		t.Errorf("order = %q", res.Entries[1].Name)
	}
	if want := path.Dir(filepath.ToSlash(dir)); res.Parent != want {
		t.Errorf("parent = %q, want %q", res.Parent, want)
	}
}

func TestWriteReadRemove(t *testing.T) {
	dir := t.TempDir()
	b := NewOSBackend()
	p := filepath.Join(dir, "a.txt")

	if _, err := b.Write(p, "hello"); err != nil {
		t.Fatal(err)
	}
	res, err := b.Read(p)
	if err != nil || res.Content != "hello" || res.Size != 5 {
		t.Fatalf("read = %+v %v", res, err)
	}
	// binary refused
	bin := filepath.Join(dir, "b.bin")
	os.WriteFile(bin, []byte{0x7f, 'E', 'L', 'F', 0, 1}, 0o644)
	if _, err := b.Read(bin); err == nil {
		t.Error("binary file read accepted")
	} else if ce, ok := err.(*CodeError); !ok || ce.Code != CodeBinary {
		t.Errorf("binary code = %T", err)
	}
	// is_dir refused
	if _, err := b.Read(dir); err == nil {
		t.Error("dir read accepted")
	}
	// remove file
	if err := b.Remove(p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Error("file survived remove")
	}
	// remove empty dir ok
	ed := filepath.Join(dir, "emptydir")
	os.Mkdir(ed, 0o755)
	if err := b.Remove(ed); err != nil {
		t.Fatal(err)
	}
	// remove non-empty dir refused
	nd := filepath.Join(dir, "full")
	os.Mkdir(nd, 0o755)
	os.WriteFile(filepath.Join(nd, "x"), []byte("x"), 0o644)
	if err := b.Remove(nd); err == nil {
		t.Error("non-empty dir removed")
	} else if ce, ok := err.(*CodeError); !ok || ce.Code != CodeIsDir {
		t.Errorf("non-empty code = %T", err)
	}
	// write into missing parent refused
	if _, err := b.Write(filepath.Join(dir, "nope", "x.txt"), "x"); err == nil {
		t.Error("write into missing parent accepted")
	}
}

func TestMoveChmod(t *testing.T) {
	dir := t.TempDir()
	b := NewOSBackend()
	from := filepath.Join(dir, "src.txt")
	to := filepath.Join(dir, "dst.txt")
	os.WriteFile(from, []byte("payload"), 0o644)

	if err := b.Move(from, to); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(from); !os.IsNotExist(err) {
		t.Error("source survived move")
	}
	raw, _ := os.ReadFile(to)
	if string(raw) != "payload" {
		t.Errorf("content = %q", raw)
	}
	// move missing source
	if err := b.Move(filepath.Join(dir, "ghost"), to); err == nil {
		t.Error("ghost move accepted")
	}
	// chmod
	mode, err := b.Chmod(to, 0o600)
	if err != nil || mode != 0o600 {
		t.Fatalf("chmod = %o %v", mode, err)
	}
	if runtime.GOOS != "windows" {
		// Windows chmod only carries the read-only bit; perm 666 there is
		// the platform, not the op.
		fi, _ := os.Lstat(to)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("perm = %o", fi.Mode().Perm())
		}
	}
}

func TestResolveUIDGID(t *testing.T) {
	// numeric strings go straight through
	if n, err := resolveUID("0"); err != nil || n != 0 {
		t.Fatalf("uid 0: %d %v", n, err)
	}
	if n, err := resolveGID("0"); err != nil || n != 0 {
		t.Fatalf("gid 0: %d %v", n, err)
	}
	if _, err := resolveUID("nosuchuser-xyz"); err == nil {
		t.Fatal("bad user accepted")
	}
}

func TestTarGzRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	_ = os.MkdirAll(filepath.Join(src, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "a.txt"), []byte("alpha"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("beta"), 0o644)

	archive := filepath.Join(dir, "src.tar.gz")
	if err := tarGz(src, archive, true); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(archive)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("archive: %v %v", fi, err)
	}
	dest := filepath.Join(dir, "out")
	if err := untarGz(archive, dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "src", "a.txt"))
	if err != nil || string(got) != "alpha" {
		t.Fatalf("a.txt: %q %v", got, err)
	}
	got2, err := os.ReadFile(filepath.Join(dest, "src", "sub", "b.txt"))
	if err != nil || string(got2) != "beta" {
		t.Fatalf("b.txt: %q %v", got2, err)
	}
}

func TestZipRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	_ = os.MkdirAll(src, 0o755)
	_ = os.WriteFile(filepath.Join(src, "x.txt"), []byte("xray"), 0o644)

	archive := filepath.Join(dir, "src.zip")
	if err := zipDir(src, archive); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "out")
	if err := unzip(archive, dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "src", "x.txt"))
	if err != nil || string(got) != "xray" {
		t.Fatalf("x.txt: %q %v", got, err)
	}
}
