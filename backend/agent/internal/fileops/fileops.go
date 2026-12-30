// Package fileops is the M2.3 file manager engine. The panel manages the
// whole filesystem as root — the 1Panel mechanism — but a web-supplied path
// is refused loudly, never silently tidied: ".." elements, backslashes and
// control characters fail validation instead of being cleaned away (the
// mini-panel school). A request that tries to escape a directory fails; it
// does not sneak.
//
// Pure parts (unit-tested): ValidatePath, ValidName, ParseMode, Entry mapping
// helpers. The side-effecting half lives in backend.go.
package fileops

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// MaxPath is the path length cap (linux PATH_MAX is 4096; we take it).
	MaxPath = 4096
	// MaxEntries caps one directory listing (mini-panel's number).
	MaxEntries = 5000
	// MaxReadBytes is the text read cap (the response goes through protojson).
	MaxReadBytes = 64 * 1024
	// MaxWriteBytes is the write cap.
	MaxWriteBytes = 1024 * 1024
	// BinaryProbe is how many leading bytes are inspected for a NUL.
	BinaryProbe = 512
)

// Entry is one directory entry or a single-path stat result.
type Entry struct {
	Name    string    `json:"name"`
	IsDir   bool      `json:"isDir"`
	IsLink  bool      `json:"isLink"`
	Size    int64     `json:"size"`
	Mode    uint32    `json:"mode"` // permission bits
	ModTime time.Time `json:"modTime"`
}

// Result is file.list's output.
type Result struct {
	Path      string
	Parent    string
	Entries   []Entry
	Truncated bool
}

// ReadResult is file.read's output.
type ReadResult struct {
	Content   string
	Size      int64
	Truncated bool
	ModTime   time.Time
}

var (
	// ErrBadPath means the path string itself is malformed (not "missing").
	ErrBadPath = errors.New("路径无效")
	// ErrBadName means one name element is not usable.
	ErrBadName = errors.New("名称无效")
)

// badChars reports a control character or DEL.
func badChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// ValidatePath normalizes a web-supplied path. Rules (all fail loudly):
//   - absolute ("/..." or empty meaning "/"),
//   - ≤ MaxPath bytes, no backslash, no control characters,
//   - no ".." element (a request that tries to escape fails, never sneaks),
//   - no trailing slash (except the root itself).
//
// Returns the normalized absolute path. Symlinks are NOT resolved here —
// the filesystem is the filesystem; the discipline is on the request shape.
func ValidatePath(p string) (string, error) {
	if len(p) > MaxPath {
		return "", fmt.Errorf("%w: 超过 %d 字节", ErrBadPath, MaxPath)
	}
	p = strings.TrimSpace(p)
	if p == "" {
		return "/", nil
	}
	if !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("%w: 必须是绝对路径", ErrBadPath)
	}
	if strings.ContainsRune(p, '\\') || badChars(p) {
		return "", fmt.Errorf("%w: 含反斜杠或控制字符", ErrBadPath)
	}
	for _, el := range strings.Split(p, "/") {
		if el == ".." {
			return "", fmt.Errorf("%w: 含 .. 段", ErrBadPath)
		}
		if el == "\x00" {
			return "", fmt.Errorf("%w: 含 NUL", ErrBadPath)
		}
	}
	clean := path.Clean(p)
	if clean != p && !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	// Collapse doubled slashes and "." elements; trailing slash already gone
	// unless the path is the root.
	if clean == "." {
		clean = "/"
	}
	return clean, nil
}

// ValidName reports whether s can be the name of one file or directory.
func ValidName(s string) bool {
	return s != "" && s != "." && s != ".." && len(s) <= 255 &&
		!strings.ContainsAny(s, "/\\") && !badChars(s) && utf8.ValidString(s)
}

// ParseMode parses an octal mode string ("755", "0755", "0644") into
// permission bits.
func ParseMode(s string) (uint32, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "0o")
	if len(s) > 1 {
		s = strings.TrimPrefix(s, "0")
	}
	if s == "" {
		return 0, fmt.Errorf("mode 为空")
	}
	if len(s) > 4 {
		return 0, fmt.Errorf("mode %q 超过四位", s)
	}
	n, err := strconv.ParseUint(s, 8, 32)
	if err != nil {
		return 0, fmt.Errorf("mode %q 不是八进制", s)
	}
	if n > 0o7777 {
		return 0, fmt.Errorf("mode %q 超出 0-07777", s)
	}
	return uint32(n), nil
}

// DirParent returns the parent directory of an absolute path ("" at root).
func DirParent(p string) string {
	if p == "/" {
		return ""
	}
	return path.Dir(p)
}

// ModeString formats permission bits as the ls-style rwxrwxrwx string with
// setuid/setgid/sticky markers.
func ModeString(m fs.FileMode) string {
	s := []byte("---------")
	perm := m.Perm()
	for i := range 9 {
		if perm&(1<<uint(8-i)) != 0 {
			s[i] = "rwx"[i%3]
		}
	}
	if m&fs.ModeSetuid != 0 {
		if s[2] == 'x' || s[2] == 't' {
			s[2] = 's'
		} else {
			s[2] = 'S'
		}
	}
	if m&fs.ModeSetgid != 0 {
		if s[5] == 'x' || s[5] == 't' {
			s[5] = 's'
		} else {
			s[5] = 'S'
		}
	}
	if m&fs.ModeSticky != 0 {
		if s[8] == 'x' || s[8] == 't' {
			s[8] = 't'
		} else {
			s[8] = 'T'
		}
	}
	return string(s)
}
