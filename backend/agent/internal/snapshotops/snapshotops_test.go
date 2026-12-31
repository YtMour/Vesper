package snapshotops

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestValidStamp(t *testing.T) {
	for _, s := range []string{"20261230-131500", "19990101-000000"} {
		if !ValidStamp(s) {
			t.Errorf("%q rejected", s)
		}
	}
	for _, s := range []string{"20261230-13150", "2026-1230-131500", "", "../x", "20261230-131500/", "a20261230-131500"} {
		if ValidStamp(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestStamp(t *testing.T) {
	ts := time.Date(2026, 12, 30, 13, 15, 0, 0, time.FixedZone("x", 8*3600))
	if got := Stamp(ts); got != "20261230-051500" {
		t.Errorf("stamp = %q", got) // UTC conversion
	}
}

func TestManifestRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	m := Manifest{
		Stamp:   "20261230-131500",
		Name:    "e2e test",
		Created: "2026-12-30T13:15:00Z",
		Dirs:    []string{"/var/lib/vesper"},
		Sums:    map[string]string{"var/lib/vesper/agent.db": "aa", "var/lib/vesper/agent.key": "bb"},
		Size:    1234,
		Files:   2,
	}
	text := Render(m, key)
	if !strings.Contains(text, "vesper snapshot 1") {
		t.Error("header missing")
	}
	got, err := Parse(text, key)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Signed {
		t.Error("not signed")
	}
	if got.Name != "e2e test" || got.Size != 1234 || got.Files != 2 {
		t.Errorf("fields = %+v", got)
	}
	if got.Sums["var/lib/vesper/agent.db"] != "aa" {
		t.Errorf("sums = %v", got.Sums)
	}
	// wrong key → unsigned
	got2, _ := Parse(text, []byte("ffffffffffffffffffffffffffffffff"))
	if got2.Signed {
		t.Error("wrong key verified")
	}
	// no key → parseable, untrusted
	got3, _ := Parse(text, nil)
	if got3.Signed {
		t.Error("nil key verified")
	}
	if len(got3.Sums) != 2 {
		t.Error("sums lost without key")
	}
	// tampered mac
	bad := strings.Replace(text, "mac=", "mXac=", 1)
	if _, err := Parse(bad, key); err != nil {
		t.Errorf("tamper parse err %v", err)
	}
	// bad header
	if _, err := Parse("junk\n", key); err == nil {
		t.Error("bad header accepted")
	}
}

func TestValidStampDir(t *testing.T) {
	dir, err := ValidStampDir("/var/backups/vesper", "20261230-131500")
	want := filepath.Join("/var/backups/vesper", "20261230-131500")
	if err != nil || dir != want {
		t.Errorf("dir = %q, want %q, %v", dir, want, err)
	}
	if _, err := ValidStampDir("/var/backups/vesper", "../escape"); err == nil {
		t.Error("traversal accepted")
	}
}

func TestBackendCreateListDelete(t *testing.T) {
	root := t.TempDir()
	// fake state dir
	state := filepath.Join(root, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(state, "agent.db"), []byte("db-bytes"), 0o600)
	os.MkdirAll(filepath.Join(state, "sub"), 0o755)
	os.WriteFile(filepath.Join(state, "sub", "cert.pem"), []byte("cert"), 0o644)

	backupRoot := filepath.Join(root, "backups")
	b := NewFileBackend(backupRoot, []string{state})

	item, err := b.Create(nil, "unit test", 0)
	if err != nil {
		t.Fatal(err)
	}
	if item.Files != 2 || item.Size <= 0 {
		t.Errorf("item = %+v", item)
	}
	if !item.HasManifest || !item.MacValid {
		t.Errorf("manifest flags = %+v", item)
	}
	// tarball exists + manifest exists
	if _, err := os.Stat(filepath.Join(backupRoot, item.Stamp, TarName)); err != nil {
		t.Error("tarball missing")
	}
	if _, err := os.Stat(filepath.Join(backupRoot, item.Stamp, ManifestName)); err != nil {
		t.Error("manifest missing")
	}
	// key file (0600 on linux; windows temp dirs ignore it)
	if fi, err := os.Stat(filepath.Join(backupRoot, KeyName)); err != nil {
		t.Errorf("key stat: %v", err)
	} else if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("key perm = %o", fi.Mode().Perm())
	}

	// list
	items, err := b.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Stamp != item.Stamp || !items[0].MacValid {
		t.Errorf("list = %+v", items)
	}

	// manifest
	text, err := b.Manifest(item.Stamp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "agent.db") {
		t.Error("manifest lacks sums")
	}

	// unfinished dir: no manifest → list shows it, delete refuses
	unfinished := filepath.Join(backupRoot, "20200101-000000")
	os.MkdirAll(filepath.Join(unfinished, TarName), 0o700)
	items, err = b.List()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, it := range items {
		if it.Stamp == "20200101-000000" {
			found = !it.HasManifest
		}
	}
	if !found {
		t.Error("unfinished not flagged")
	}
	if _, err := b.Delete("20200101-000000"); err == nil {
		t.Error("unfinished delete accepted")
	}

	// delete the real one
	freed, err := b.Delete(item.Stamp)
	if err != nil {
		t.Fatal(err)
	}
	if freed <= 0 {
		t.Errorf("freed = %d", freed)
	}
	if _, err := os.Stat(filepath.Join(backupRoot, item.Stamp)); !os.IsNotExist(err) {
		t.Error("stamp dir survived delete")
	}
	// delete again
	if _, err := b.Delete(item.Stamp); err == nil {
		t.Error("ghost delete accepted")
	}
}

func TestLocalProviderPut(t *testing.T) {
	dir := t.TempDir()
	stampDir := dir + "/20261231-120000"
	_ = os.MkdirAll(stampDir, 0o755)
	_ = os.WriteFile(stampDir+"/files.tar.gz", []byte("tarball"), 0o644)
	_ = os.WriteFile(stampDir+"/MANIFEST", []byte("manifest"), 0o644)
	remote := dir + "/remote"
	p := NewLocalProvider(remote)
	got, err := p.Put(stampDir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "20261231-120000" || filepath.ToSlash(filepath.Dir(got)) != filepath.ToSlash(remote) {
		t.Fatalf("got %q want under %q", got, remote)
	}
	data, err := os.ReadFile(got + "/files.tar.gz")
	if err != nil || string(data) != "tarball" {
		t.Fatalf("tarball: %q %v", data, err)
	}
	data2, err := os.ReadFile(got + "/MANIFEST")
	if err != nil || string(data2) != "manifest" {
		t.Fatalf("manifest: %q %v", data2, err)
	}
}
