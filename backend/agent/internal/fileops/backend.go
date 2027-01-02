package fileops

// backend.go — the side-effecting half: the os calls behind the seven file
// ops. Runs as root inside rootd. No state file: the filesystem is the
// state; only paths and caps need discipline.

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Backend is the surface register_fileops.go drives.
type Backend interface {
	List(p string) (Result, error)
	Stat(p string) (Entry, error)
	Read(p string) (ReadResult, error)
	Write(p, content string) (int64, error)
	Mkdir(p string) error
	Remove(p string) error
	Move(from, to string) error
	Copy(from, to string) (int64, error)
	Chmod(p string, mode uint32) (uint32, error)
	Chown(p, user, group string) (string, string, error)
	Compress(p, format string) (string, int64, error)
	Decompress(p, dest string) (string, error)
	Upload(p, contentB64 string) (int64, error)
	Download(p string) (string, string, int64, error)
	RemoveRecursive(p string) (int64, error)
	Recycle(p string) (string, error)
	RecycleList() ([]RecycleEntry, error)
	RecyclePurge(name string) (int64, error)
	HistoryList(pathFilter string, limit int) ([]HistoryMeta, error)
	HistoryRestore(id string) (string, int64, error)
}

// RecycleEntry is one file recycle-bin entry.
type RecycleEntry struct {
	Name    string
	Created string
	IsDir   bool
	Size    int64
}

// OSBackend is the production Backend (plain os calls).
type OSBackend struct{}

func NewOSBackend() *OSBackend { return &OSBackend{} }

func (b *OSBackend) Stat(p string) (Entry, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Entry{}, &CodeError{Code: CodeNotFound, Msg: "不存在"}
		}
		return Entry{}, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	return entryOf(fi), nil
}

func entryOf(fi os.FileInfo) Entry {
	return Entry{
		Name:    fi.Name(),
		IsDir:   fi.IsDir(),
		IsLink:  fi.Mode()&fs.ModeSymlink != 0,
		Size:    fi.Size(),
		Mode:    uint32(fi.Mode().Perm()),
		ModTime: fi.ModTime(),
	}
}

// List implements Backend: directories first, then names; capped at
// MaxEntries with the cut flagged.
func (b *OSBackend) List(p string) (Result, error) {
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Result{}, &CodeError{Code: CodeNotFound, Msg: "目录不存在"}
		}
		return Result{}, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return Result{}, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	truncated := len(names) > MaxEntries
	if truncated {
		names = names[:MaxEntries]
	}
	type pair struct {
		e Entry
		d bool
	}
	pairs := make([]pair, 0, len(names))
	for _, n := range names {
		fi, err := os.Lstat(path.Join(p, n))
		if err != nil {
			continue // raced away between readdir and lstat
		}
		e := entryOf(fi)
		e.Name = n
		pairs = append(pairs, pair{e, fi.IsDir()})
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].d != pairs[j].d {
			return pairs[i].d
		}
		return strings.ToLower(pairs[i].e.Name) < strings.ToLower(pairs[j].e.Name)
	})
	out := Result{Path: p, Parent: DirParent(p)}
	for _, pr := range pairs {
		out.Entries = append(out.Entries, pr.e)
	}
	out.Truncated = truncated
	return out, nil
}

// Read implements Backend: text file, ≤MaxReadBytes, NUL in the probe means
// binary.
func (b *OSBackend) Read(p string) (ReadResult, error) {
	fi, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ReadResult{}, &CodeError{Code: CodeNotFound, Msg: "不存在"}
		}
		return ReadResult{}, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	if fi.IsDir() {
		return ReadResult{}, &CodeError{Code: CodeIsDir, Msg: "是目录——用 list"}
	}
	f, err := os.Open(p)
	if err != nil {
		return ReadResult{}, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	defer f.Close()
	probe := make([]byte, BinaryProbe)
	n, _ := f.Read(probe)
	if bytes.IndexByte(probe[:n], 0) >= 0 {
		return ReadResult{}, &CodeError{Code: CodeBinary, Msg: "二进制文件——文本视图读不了"}
	}
	rest, err := io.ReadAll(io.LimitReader(f, MaxReadBytes))
	if err != nil {
		return ReadResult{}, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	truncated := false
	if fi.Size() > int64(n+MaxReadBytes) {
		truncated = true
	}
	return ReadResult{
		Content:   string(probe[:n]) + string(rest),
		Size:      fi.Size(),
		Truncated: truncated,
		ModTime:   fi.ModTime(),
	}, nil
}

// Write implements Backend: create or overwrite, parent must exist.
func (b *OSBackend) Write(p, content string) (int64, error) {
	if len(content) > MaxWriteBytes {
		return 0, &CodeError{Code: CodeTooBig, Msg: fmt.Sprintf("内容超过 %d 字节", MaxWriteBytes)}
	}
	parent := path.Dir(p)
	if fi, err := os.Lstat(parent); err != nil || !fi.IsDir() {
		return 0, &CodeError{Code: CodeNotFound, Msg: "父目录不存在：" + parent}
	}
	snapshotHistory(p) // M2.14: pre-write snapshot (best effort)
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	defer f.Close()
	n, err := f.WriteString(content)
	if err != nil {
		return int64(n), &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	return int64(n), nil
}

// Mkdir implements Backend: MkdirAll semantics, mode 0755.
func (b *OSBackend) Mkdir(p string) error {
	if err := os.MkdirAll(p, 0o755); err != nil {
		return &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	return nil
}

// Remove implements Backend: a file, or an EMPTY directory. No recursive rm
// — that is an M2.4+ op with its own guard story.
func (b *OSBackend) Remove(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &CodeError{Code: CodeNotFound, Msg: "不存在"}
		}
		return &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	if !fi.IsDir() {
		if err := os.Remove(p); err != nil {
			return &CodeError{Code: CodeFS, Msg: err.Error()}
		}
		return nil
	}
	ents, err := os.ReadDir(p)
	if err != nil {
		return &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	if len(ents) > 0 {
		return &CodeError{Code: CodeIsDir, Msg: "目录非空——先清空（递归删除留 M2.4）"}
	}
	if err := os.Remove(p); err != nil {
		return &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	return nil
}

// Move implements Backend: rename, falling back to copy+remove when the
// rename fails with EXDEV (cross-device). A cross-device directory move is
// M2.4+ — files only for now.
func (b *OSBackend) Move(from, to string) error {
	err := os.Rename(from, to)
	if err == nil {
		return nil
	}
	var linkErr *os.LinkError
	if !errors.As(err, &linkErr) || !errors.Is(linkErr.Err, os.ErrInvalid) {
		// Not EXDEV: a real failure (missing source, permissions…).
		if errors.Is(err, os.ErrNotExist) {
			return &CodeError{Code: CodeNotFound, Msg: "源不存在"}
		}
		return &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	// Cross-device: copy then remove.
	src, err := os.Open(from)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &CodeError{Code: CodeNotFound, Msg: "源不存在"}
		}
		return &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	defer src.Close()
	sfi, err := src.Stat()
	if err != nil {
		return &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	if sfi.IsDir() {
		return &CodeError{Code: CodeIsDir, Msg: "跨设备移动目录留 M2.4（先文件）"}
	}
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, sfi.Mode().Perm())
	if err != nil {
		return &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	dst.Close()
	if err := os.Remove(from); err != nil {
		return &CodeError{Code: CodeFS, Msg: "复制成功但删源失败：" + err.Error()}
	}
	return nil
}

// Copy duplicates a file or a whole directory tree from → to and returns the
// total bytes copied. The destination must not exist. Files keep their mode
// bits; directories are walked files-only (the recycle bin's copyTree
// discipline — 0755 dirs / 0644 files, symlinks not preserved).
func (b *OSBackend) Copy(from, to string) (int64, error) {
	sfi, err := os.Stat(from)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, &CodeError{Code: CodeNotFound, Msg: "源不存在"}
		}
		return 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	if _, err := os.Lstat(to); err == nil {
		return 0, &CodeError{Code: CodeExists, Msg: "目标已存在——复制不覆盖"}
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	if !sfi.IsDir() {
		return copyFile(from, to)
	}
	if err := copyTree(from, to); err != nil {
		return 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	var total int64
	_ = filepath.WalkDir(to, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if info, err := d.Info(); err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total, nil
}

// copyFile streams one file across, preserving the mode bits and refusing to
// clobber an existing destination (O_EXCL — the caller already checked, this
// closes the race).
func copyFile(from, to string) (int64, error) {
	src, err := os.Open(from)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, &CodeError{Code: CodeNotFound, Msg: "源不存在"}
		}
		return 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	defer src.Close()
	sfi, err := src.Stat()
	if err != nil {
		return 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, sfi.Mode().Perm())
	if err != nil {
		return 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	n, err := io.Copy(dst, src)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	return n, nil
}

// Chmod implements Backend.
func (b *OSBackend) Chmod(p string, mode uint32) (uint32, error) {
	if err := os.Chmod(p, fs.FileMode(mode)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, &CodeError{Code: CodeNotFound, Msg: "不存在"}
		}
		return 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	return mode, nil
}

// ---- typed errors -----------------------------------------------------------

const (
	CodeFS       = "fs_error"
	CodeNotFound = "not_found"
	CodeExists   = "exists"
	CodeIsDir    = "is_dir"
	CodeTooBig   = "too_big"
	CodeFile     = "file_error"
	CodeBinary   = "binary_file"
)

// CodeError is a typed fileops error (rootd unwraps VesperErrorCode).
type CodeError struct {
	Code string
	Msg  string
}

func (e *CodeError) Error() string           { return e.Msg }
func (e *CodeError) Unwrap() error           { return nil }
func (e *CodeError) VesperErrorCode() string { return e.Code }

// ---- chown (M2.4) -------------------------------------------------------------------

// Chown changes owner/group. User/group are names or numeric strings;
// "" keeps the current value.
func (b *OSBackend) Chown(p, user, group string) (string, string, error) {
	uid := -1
	gid := -1
	if user != "" {
		u, err := resolveUID(user)
		if err != nil {
			return "", "", err
		}
		uid = u
	}
	if group != "" {
		g, err := resolveGID(group)
		if err != nil {
			return "", "", err
		}
		gid = g
	}
	if err := os.Chown(p, uid, gid); err != nil {
		return "", "", err
	}
	return userName(uid), groupName(gid), nil
}

// ---- compress / decompress (M2.4) ------------------------------------------------------

// Compress archives a file or directory. gz = tar.gz of the tree (or a
// single file); zip = zip archive. Returns the archive path.
func (b *OSBackend) Compress(p, format string) (string, int64, error) {
	st, err := os.Stat(p)
	if err != nil {
		return "", 0, err
	}
	base := strings.TrimRight(p, "/")
	if format == "" || format == "gz" {
		out := base + ".tar.gz"
		if err := tarGz(base, out, st.IsDir()); err != nil {
			return "", 0, err
		}
		fi, _ := os.Stat(out)
		return out, fi.Size(), nil
	}
	// zip
	out := base + ".zip"
	if st.IsDir() {
		if err := zipDir(base, out); err != nil {
			return "", 0, err
		}
	} else {
		if err := zipFile(base, out); err != nil {
			return "", 0, err
		}
	}
	fi, _ := os.Stat(out)
	return out, fi.Size(), nil
}

// Decompress extracts a .tar.gz or .zip archive into dest.
func (b *OSBackend) Decompress(p, dest string) (string, error) {
	if dest == "" {
		dest = filepath.Dir(p)
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return "", err
	}
	if strings.HasSuffix(p, ".zip") {
		return dest, unzip(p, dest)
	}
	return dest, untarGz(p, dest)
}

// ---- upload / download (M2.5) ------------------------------------------------------

// MaxUploadBytes caps one upload (16MB through the task pipeline).
const MaxUploadBytes = 16 * 1024 * 1024

// MaxDownloadBytes caps one download (64MB).
const MaxDownloadBytes = 64 * 1024 * 1024

// Upload decodes base64 content and writes it to p (parent must exist).
func (b *OSBackend) Upload(p, contentB64 string) (int64, error) {
	data, err := base64.StdEncoding.DecodeString(contentB64)
	if err != nil {
		return 0, &CodeError{Code: CodeFile, Msg: "base64 解码：" + err.Error()}
	}
	if len(data) > MaxUploadBytes {
		return 0, &CodeError{Code: CodeTooBig, Msg: fmt.Sprintf("上传超过 %d 字节", MaxUploadBytes)}
	}
	snapshotHistory(p) // M2.14: pre-upload snapshot (best effort)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return 0, err
	}
	return int64(len(data)), nil
}

// Download reads a file: raw text + base64 (for binary) + size.
func (b *OSBackend) Download(p string) (string, string, int64, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return "", "", 0, err
	}
	if fi.Size() > MaxDownloadBytes {
		return "", "", 0, &CodeError{Code: CodeTooBig, Msg: fmt.Sprintf("下载超过 %d 字节", MaxDownloadBytes)}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", "", 0, err
	}
	b64 := base64.StdEncoding.EncodeToString(raw)
	// text content when the file is valid UTF-8 and has no NUL
	text := ""
	if !bytes.ContainsRune(raw, 0) && utf8.Valid(raw) {
		text = string(raw)
	}
	return text, b64, fi.Size(), nil
}

// ---- recursive remove (M2.5) ----------------------------------------------------------

// RemoveRecursive removes a file or a directory tree; returns the byte
// count freed.
func (b *OSBackend) RemoveRecursive(p string) (int64, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return 0, err
	}
	if !fi.IsDir() {
		if err := os.Remove(p); err != nil {
			return 0, err
		}
		return fi.Size(), nil
	}
	var freed int64
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				freed += info.Size()
			}
		}
		return nil
	})
	if err := os.RemoveAll(p); err != nil {
		return 0, err
	}
	return freed, nil
}

// ---- file recycle bin (M2.6) --------------------------------------------------------

// RecycleDir is the file bin root.
func RecycleDir() string {
	return "/var/lib/vesper/rootd/recycle"
}

// Recycle moves a file or directory into the bin (recursive for dirs).
func (b *OSBackend) Recycle(p string) (string, error) {
	if _, err := os.Stat(p); err != nil {
		return "", err
	}
	dir := RecycleDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	name := stamp + "-" + strings.TrimLeft(filepath.Base(p), "/")
	// collision
	cand := filepath.Join(dir, name)
	for i := 2; i < 100; i++ {
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			break
		}
		cand = filepath.Join(dir, fmt.Sprintf("%s-%d-%s", stamp, i, strings.TrimLeft(filepath.Base(p), "/")))
		name = filepath.Base(cand)
	}
	// /opt and /var/lib/vesper can be different mounts — rename fails with
	// EXDEV, so fall back to copy+remove (the same discipline file.move
	// uses).
	if err := os.Rename(p, cand); err != nil {
		if !errors.Is(err, syscall.EXDEV) {
			return "", err
		}
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			if err := copyTree(p, cand); err != nil {
				return "", err
			}
		} else {
			data, err := os.ReadFile(p)
			if err != nil {
				return "", err
			}
			if err := os.WriteFile(cand, data, 0o644); err != nil {
				return "", err
			}
		}
		if err := os.RemoveAll(p); err != nil {
			return "", err
		}
	}
	return name, nil
}

// copyTree copies a directory tree (files only — the bin doesn't need
// symlinks/sockets preserved).
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// RecycleList enumerates the bin.
func (b *OSBackend) RecycleList() ([]RecycleEntry, error) {
	dir := RecycleDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	var out []RecycleEntry
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil {
			continue
		}
		size := int64(0)
		if !e.IsDir() {
			size = fi.Size()
		}
		out = append(out, RecycleEntry{
			Name: e.Name(), Created: fi.ModTime().UTC().Format(time.RFC3339),
			IsDir: e.IsDir(), Size: size,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// RecyclePurge removes one entry or the whole bin.
func (b *OSBackend) RecyclePurge(name string) (int64, error) {
	dir := RecycleDir()
	if name == "" {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return 0, nil
		}
		var n int64
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
			n++
		}
		return n, nil
	}
	if strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return 0, &CodeError{Code: CodeFile, Msg: "回收站条目名无效"}
	}
	target := filepath.Join(dir, name)
	if _, err := os.Stat(target); err != nil {
		return 0, &CodeError{Code: CodeNotFound, Msg: "回收站条目不存在：" + name}
	}
	_ = os.RemoveAll(target)
	return 1, nil
}
