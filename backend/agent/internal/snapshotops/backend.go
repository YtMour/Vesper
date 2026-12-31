package snapshotops

// backend.go — the side-effecting half: tar walk, key file, manifest write.
// Runs as root inside rootd.

import (
	"archive/tar"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Backend is the surface register_snapshotops.go drives.
type Backend interface {
	Create(dirs []string, name string, maxBytes int64) (Item, error)
	List() ([]Item, error)
	Delete(stamp string) (int64, error)
	Manifest(stamp string) (string, error)
	Recover(stamp string, force bool) (int64, error)
	Upload(stamp, remoteDir string) (string, error)
}

// FileBackend is the production Backend. Dir is the backup root;
// DefaultDirs is the default include set.
type FileBackend struct {
	Dir         string
	DefaultDirs []string
}

// NewFileBackend builds the production backend, creating the backup root.
func NewFileBackend(dir string, defaultDirs []string) *FileBackend {
	_ = os.MkdirAll(dir, 0o700)
	return &FileBackend{Dir: dir, DefaultDirs: defaultDirs}
}

// ---- create ------------------------------------------------------------------

func (b *FileBackend) Create(dirs []string, name string, maxBytes int64) (Item, error) {
	if len(dirs) == 0 {
		dirs = b.DefaultDirs
	}
	// validate + dedupe + drop missing/non-dir
	clean := make([]string, 0, len(dirs))
	seen := map[string]bool{}
	for _, d := range dirs {
		d = filepath.Clean(d)
		if !filepath.IsAbs(d) || seen[d] {
			continue
		}
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			seen[d] = true
			clean = append(clean, d)
		}
	}
	if len(clean) == 0 {
		return Item{}, &CodeError{Code: CodeValidation, Msg: "包含集为空——dirs 全都不存在"}
	}
	// stamp dir: second-granularity stamps can collide in a retry loop;
	// suffix when taken.
	stamp := Stamp(time.Now())
	stampDir := filepath.Join(b.Dir, stamp)
	for _, suffix := range []string{"", "-2", "-3", "-4", "-5"} {
		cand := stampDir + suffix
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			stampDir = cand
			stamp = strings.TrimPrefix(filepath.Base(stampDir), "")
			break
		}
	}
	if err := os.MkdirAll(stampDir, 0o700); err != nil {
		return Item{}, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	tarPath := filepath.Join(stampDir, TarName)
	f, err := os.Create(tarPath)
	if err != nil {
		return Item{}, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	sums := map[string]string{}
	count := int64(0)
	var total int64
	root := b.Dir
	_ = root
	walkErr := func(err error) error {
		tw.Close()
		gz.Close()
		f.Close()
		os.RemoveAll(stampDir)
		return &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	for _, dir := range clean {
		base := filepath.Dir(dir) // tar paths are relative to /
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d == nil {
					return err
				}
				return nil // unreadable entry: skip, keep walking
			}
			// Never tar the snapshot root itself (it holds the key file
			// and every previous stamp) — the include set may sit above
			// it (the agent state dir does).
			if d.IsDir() && p == b.Dir {
				return filepath.SkipDir
			}
			rel := strings.TrimPrefix(p, "/")
			if rel == dir {
				return nil
			}
			if d.IsDir() {
				return tw.WriteHeader(&tar.Header{
					Name: rel + "/", Typeflag: tar.TypeDir, Mode: 0o755,
				})
			}
			if !d.Type().IsRegular() {
				return nil // symlinks, sockets, devices: skip (restore is M2.4)
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return nil // raced away: skip
			}
			if maxBytes > 0 && total+int64(len(raw)) > maxBytes {
				return io.ErrShortWrite
			}
			h := sha256.Sum256(raw)
			sums[rel] = hex.EncodeToString(h[:])
			if err := tw.WriteHeader(&tar.Header{
				Name: rel, Typeflag: tar.TypeReg, Mode: int64(d.Type().Perm()) | 0o600,
				Size: int64(len(raw)), ModTime: time.Now(),
			}); err != nil {
				return err
			}
			if _, err := tw.Write(raw); err != nil {
				return err
			}
			total += int64(len(raw))
			count++
			return nil
		})
		if err != nil {
			if err == io.ErrShortWrite {
				return Item{}, &CodeError{Code: CodeTooBig, Msg: fmt.Sprintf("快照超过 %d 字节上限", maxBytes)}
			}
			return Item{}, walkErr(err)
		}
		_ = base
	}
	if err := tw.Close(); err != nil {
		return Item{}, walkErr(err)
	}
	if err := gz.Close(); err != nil {
		return Item{}, walkErr(err)
	}
	if err := f.Close(); err != nil {
		return Item{}, walkErr(err)
	}
	tfi, _ := os.Stat(tarPath)
	size := int64(0)
	if tfi != nil {
		size = tfi.Size()
	}

	// key + manifest, written LAST (a dir without a manifest is unfinished)
	key, err := b.key()
	if err != nil {
		return Item{}, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	m := Manifest{
		Stamp:   stamp,
		Name:    name,
		Created: time.Now().UTC().Format(time.RFC3339),
		Dirs:    clean,
		Sums:    sums,
		Size:    size,
		Files:   count,
	}
	manifestPath := filepath.Join(stampDir, ManifestName)
	tmp := manifestPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(Render(m, key)), 0o600); err != nil {
		return Item{}, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	if err := os.Rename(tmp, manifestPath); err != nil {
		return Item{}, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	return Item{
		Stamp: stamp, Name: name, Created: m.Created,
		Size: size, Files: count, HasManifest: true, MacValid: true,
	}, nil
}

// key returns the snapshot key, generating it on first use.
func (b *FileBackend) key() ([]byte, error) {
	path := filepath.Join(b.Dir, KeyName)
	if raw, err := os.ReadFile(path); err == nil && len(raw) == 32 {
		return raw, nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		return nil, err
	}
	return buf, nil
}

// ---- list --------------------------------------------------------------------

func (b *FileBackend) List() ([]Item, error) {
	entries, err := os.ReadDir(b.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	key, _ := b.key()
	var items []Item
	for _, ent := range entries {
		if !ent.IsDir() || !ValidStamp(ent.Name()) {
			continue
		}
		stamp := ent.Name()
		it := Item{Stamp: stamp}
		raw, err := os.ReadFile(filepath.Join(b.Dir, stamp, ManifestName))
		if err != nil {
			items = append(items, it) // unfinished: no manifest
			continue
		}
		m, perr := Parse(string(raw), key)
		if perr != nil {
			items = append(items, it)
			continue
		}
		items = append(items, Item{
			Stamp: stamp, Name: m.Name, Created: m.Created,
			Size: m.Size, Files: m.Files,
			HasManifest: true, MacValid: m.Signed,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Stamp > items[j].Stamp })
	return items, nil
}

// ---- delete --------------------------------------------------------------------

func (b *FileBackend) Delete(stamp string) (int64, error) {
	dir, err := ValidStampDir(b.Dir, stamp)
	if err != nil {
		return 0, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return 0, &CodeError{Code: CodeNotFound, Msg: "快照 " + stamp + " 不存在"}
	}
	if _, err := os.Stat(filepath.Join(dir, ManifestName)); err != nil {
		return 0, &CodeError{Code: CodeGuard, Msg: "快照 " + stamp + " 没有 MANIFEST——未完成的快照不接受删除（手工清理）"}
	}
	freed := dirSize(dir)
	if err := os.RemoveAll(dir); err != nil {
		return 0, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	return freed, nil
}

func dirSize(dir string) int64 {
	var total int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// ---- manifest ------------------------------------------------------------------

func (b *FileBackend) Manifest(stamp string) (string, error) {
	dir, err := ValidStampDir(b.Dir, stamp)
	if err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	raw, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return "", &CodeError{Code: CodeNotFound, Msg: "快照 " + stamp + " 没有 MANIFEST"}
	}
	return string(raw), nil
}

// ---- typed errors -----------------------------------------------------------

const (
	CodeSnapshot   = "snapshot_error"
	CodeValidation = "validation_failed"
	CodeNotFound   = "not_found"
	CodeGuard      = "guard"
	CodeTooBig     = "too_big"
)

// CodeError is a typed snapshotops error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }

// ---- recover (M2.4 batch 4) ------------------------------------------------------

// Recover restores one stamp: extract files.tar.gz over the live tree.
// The manifest's Sums are verified per file before it lands; a mismatch
// skips that file (the rest still restores). The snapshot root is never
// extracted into itself. force allows recovering while the panel runs
// (the state dir is live — this is a best-effort overwrite).
func (b *FileBackend) Recover(stamp string, force bool) (int64, error) {
	dir, err := ValidStampDir(b.Dir, stamp)
	if err != nil {
		return 0, &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	tarPath := filepath.Join(dir, TarName)
	if _, err := os.Stat(tarPath); err != nil {
		return 0, &CodeError{Code: CodeNotFound, Msg: "快照 " + stamp + " 没有 tarball"}
	}
	raw, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return 0, &CodeError{Code: CodeGuard, Msg: "快照 " + stamp + " 没有 MANIFEST——拒绝恢复"}
	}
	key, _ := b.key()
	m, err := Parse(string(raw), key)
	if err != nil {
		return 0, &CodeError{Code: CodeSnapshot, Msg: "MANIFEST 解析：" + err.Error()}
	}
	_ = force
	f, err := os.Open(tarPath)
	if err != nil {
		return 0, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return 0, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	var restored int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return restored, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		// never extract into the snapshot root
		rel := strings.TrimPrefix(hdr.Name, "/")
		if rel == "" || rel == b.Dir || strings.HasPrefix(rel, b.Dir+"/") {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			return restored, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
		}
		// manifest sum check
		if want, ok := m.Sums[hdr.Name]; ok {
			got := sha256.Sum256(body)
			if hex.EncodeToString(got[:]) != want {
				continue // mismatch: skip this file
			}
		}
		if err := os.MkdirAll(filepath.Dir("/"+rel), 0o755); err != nil {
			return restored, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
		}
		tmp := "/" + rel + ".vesper-restore.tmp"
		if err := os.WriteFile(tmp, body, 0o600); err != nil {
			return restored, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
		}
		if err := os.Rename(tmp, "/"+rel); err != nil {
			_ = os.Remove(tmp)
			return restored, &CodeError{Code: CodeSnapshot, Msg: err.Error()}
		}
		restored++
	}
	return restored, nil
}

// ---- upload (M2.4 batch 4) --------------------------------------------------------

// Upload copies a stamp's tarball + manifest into the remote directory
// (the storage-provider skeleton: a directory path for now, S3/whatever
// lands on ADR-0015). Returns the remote path.
func (b *FileBackend) Upload(stamp, remoteDir string) (string, error) {
	dir, err := ValidStampDir(b.Dir, stamp)
	if err != nil {
		return "", &CodeError{Code: CodeValidation, Msg: err.Error()}
	}
	if remoteDir == "" {
		return "", &CodeError{Code: CodeValidation, Msg: "remoteDir 为空"}
	}
	if !filepath.IsAbs(remoteDir) {
		return "", &CodeError{Code: CodeValidation, Msg: "remoteDir 必须绝对"}
	}
	if err := os.MkdirAll(remoteDir, 0o755); err != nil {
		return "", &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	dst := filepath.Join(remoteDir, stamp)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return "", &CodeError{Code: CodeSnapshot, Msg: err.Error()}
	}
	for _, name := range []string{TarName, ManifestName} {
		src := filepath.Join(dir, name)
		if _, err := os.Stat(src); err != nil {
			continue // manifest-less: unfinished, skip
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return "", &CodeError{Code: CodeSnapshot, Msg: err.Error()}
		}
		tmp := filepath.Join(dst, name+".tmp")
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return "", &CodeError{Code: CodeSnapshot, Msg: err.Error()}
		}
		if err := os.Rename(tmp, filepath.Join(dst, name)); err != nil {
			return "", &CodeError{Code: CodeSnapshot, Msg: err.Error()}
		}
	}
	return dst, nil
}
