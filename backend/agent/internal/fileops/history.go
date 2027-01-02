package fileops

// history.go — pre-write snapshots (M2.14, 1Panel file history 吸纳).
//
// Every Write/Upload that would clobber an existing file copies it into the
// history directory first; the files page lists and restores those
// snapshots. Best effort by design: a full or flaky history disk shouldn't
// fail the user's save — the snapshot helper logs and moves on. Restore is
// itself destructive, so it snapshots the current content before copying
// back.
//
// Layout: /var/lib/vesper/rootd/history/<id>/{file,meta.json}. Ids are
// h-<unixnano>-<4 hex>; restore validates the charset (path-traversal
// guard, the family's discipline).

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// MaxHistoryBytes: snapshots above this skip (text writes cap at 1MB,
	// uploads at 16MB — snapshot what matters).
	MaxHistoryBytes = 8 * 1024 * 1024
	// MaxHistoryEntries caps the whole history; the oldest get pruned.
	MaxHistoryEntries = 500
)

// HistoryDir is the snapshot root.
func HistoryDir() string { return "/var/lib/vesper/rootd/history" }

// HistoryMeta is one snapshot's record.
type HistoryMeta struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mode uint32 `json:"mode"`
	Ts   string `json:"ts"` // RFC3339 UTC
}

// snapshotHistory copies p into the history dir before it gets clobbered.
// Best effort: every failure path returns quietly.
func snapshotHistory(p string) {
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() || fi.Size() == 0 || fi.Size() > MaxHistoryBytes {
		return
	}
	id := fmt.Sprintf("h-%d-%s", time.Now().UnixNano(), randHex(4))
	dir := filepath.Join(HistoryDir(), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	src, err := os.Open(p)
	if err != nil {
		return
	}
	defer src.Close()
	dst, err := os.OpenFile(filepath.Join(dir, "file"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return
	}
	_, _ = io.Copy(dst, src)
	_ = dst.Close()
	meta := HistoryMeta{
		ID: id, Path: p, Size: fi.Size(), Mode: uint32(fi.Mode().Perm()),
		Ts: time.Now().UTC().Format(time.RFC3339),
	}
	if mb, err := json.Marshal(meta); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "meta.json"), mb, 0o644)
	}
	pruneHistory()
}

// HistoryList returns snapshots, newest first. pathFilter narrows to one
// file's history (exact path match); limit <= 0 means 20.
func (b *OSBackend) HistoryList(pathFilter string, limit int) ([]HistoryMeta, error) {
	if limit <= 0 {
		limit = 20
	}
	entries, err := os.ReadDir(HistoryDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // no history yet
		}
		return nil, err
	}
	var out []HistoryMeta
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(HistoryDir(), e.Name(), "meta.json"))
		if err != nil {
			continue
		}
		var m HistoryMeta
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if pathFilter != "" && m.Path != pathFilter {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ts > out[j].Ts })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// HistoryRestore copies snapshot id back onto its original path. The
// current content gets snapshotted first (restore is destructive too).
func (b *OSBackend) HistoryRestore(id string) (string, int64, error) {
	if !validHistoryID(id) {
		return "", 0, &CodeError{Code: CodeNotFound, Msg: "id 格式无效"}
	}
	dir := filepath.Join(HistoryDir(), id)
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return "", 0, &CodeError{Code: CodeNotFound, Msg: "快照不存在"}
	}
	var m HistoryMeta
	if json.Unmarshal(raw, &m) != nil || m.Path == "" {
		return "", 0, &CodeError{Code: CodeFS, Msg: "meta.json 损坏"}
	}
	src, err := os.Open(filepath.Join(dir, "file"))
	if err != nil {
		return "", 0, &CodeError{Code: CodeNotFound, Msg: "快照文件不存在"}
	}
	defer src.Close()

	snapshotHistory(m.Path) // the pre-restore safety net

	tmp := m.Path + ".vesper-restore"
	dst, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, os.FileMode(m.Mode)&0o777)
	if err != nil {
		return "", 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	n, err := io.Copy(dst, src)
	_ = dst.Close()
	if err != nil {
		_ = os.Remove(tmp)
		return "", 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	if err := os.Rename(tmp, m.Path); err != nil {
		_ = os.Remove(tmp)
		return "", 0, &CodeError{Code: CodeFS, Msg: err.Error()}
	}
	return m.Path, n, nil
}

// pruneHistory keeps the newest MaxHistoryEntries snapshots.
func pruneHistory() {
	entries, err := os.ReadDir(HistoryDir())
	if err != nil {
		return
	}
	type entry struct {
		name string
		mod  time.Time
	}
	var dirs []entry
	for _, e := range entries {
		if e.IsDir() {
			if info, err := e.Info(); err == nil {
				dirs = append(dirs, entry{name: e.Name(), mod: info.ModTime()})
			}
		}
	}
	if len(dirs) <= MaxHistoryEntries {
		return
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].mod.Before(dirs[j].mod) })
	for _, d := range dirs[:len(dirs)-MaxHistoryEntries] {
		_ = os.RemoveAll(filepath.Join(HistoryDir(), d.name))
	}
}

func validHistoryID(id string) bool {
	if !strings.HasPrefix(id, "h-") {
		return false
	}
	parts := strings.Split(id, "-")
	if len(parts) != 3 {
		return false
	}
	for _, r := range parts[2] {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	for _, r := range parts[1] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(parts[2]) >= 1
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "0000"
	}
	return hex.EncodeToString(b)
}