// Package snapshotops is the M2.3 snapshot engine: stamp directories under
// the backup root, each holding files.tar.gz and a MANIFEST written LAST —
// a directory without a manifest is an unfinished snapshot, never a
// candidate for delete or (future) restore.
//
// The skeleton is the mini-panel school. The manifest carries a SHA-256 per
// file and ends with an HMAC-SHA256 line keyed by a snapshot key file: a
// snapshot coming back from off-site storage is only trusted when the MAC
// is right, so whoever can write to the storage cannot hand the server a
// snapshot of their own. Remote upload and recover/rollback are M2.4+ (the
// storage-provider side of ADR-0015).
//
// Pure parts (unit-tested): stamp shape, manifest render/parse, MAC verify,
// stamp-dir enumeration. The side-effecting half (tar walk, key file) lives
// in backend.go.
package snapshotops

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// ManifestHeader is the first line of every manifest.
	ManifestHeader = "vesper snapshot 1"
	// TarName is the tarball inside a stamp dir.
	TarName = "files.tar.gz"
	// ManifestName is the manifest inside a stamp dir.
	ManifestName = "MANIFEST"
	// KeyName is the HMAC key file (32 random bytes, 0600).
	KeyName = "snapshot.key"
)

// stampRe: 20261230-131500 (UTC), the name of one snapshot.
var stampRe = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}$`)

// ValidStamp reports whether s looks like a snapshot stamp.
func ValidStamp(s string) bool { return stampRe.MatchString(s) }

// Stamp renders the current UTC time as a stamp.
func Stamp(t time.Time) string { return t.UTC().Format("20060102-150405") }

// Manifest is one snapshot's manifest.
type Manifest struct {
	Stamp   string
	Name    string
	Created string            // RFC3339
	Dirs    []string          // include set (absolute)
	Sums    map[string]string // tar path → sha256 hex (sorted at render)
	Size    int64             // tarball bytes
	Files   int64
	Signed  bool // mac line present and correct (set by Parse)
}

// body renders the manifest without the mac line.
func (m Manifest) body() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nstamp=%s\nname=%s\ncreated=%s\ndirs=%s\n",
		ManifestHeader, m.Stamp, m.Name, m.Created, strings.Join(m.Dirs, ","))
	fmt.Fprintf(&b, "size=%d\nfiles=%d\n", m.Size, m.Files)
	keys := make([]string, 0, len(m.Sums))
	for k := range m.Sums {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "sum=%s:%s\n", k, m.Sums[k])
	}
	return b.String()
}

// Render renders the full manifest including the mac line.
func Render(m Manifest, key []byte) string {
	body := m.body()
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(body))
	return body + "mac=" + hex.EncodeToString(mac.Sum(nil)) + "\n"
}

// Parse parses a manifest and verifies its MAC against the key.
func Parse(text string, key []byte) (Manifest, error) {
	var m Manifest
	m.Sums = map[string]string{}
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || lines[0] != ManifestHeader {
		return m, fmt.Errorf("manifest 头不是 %q", ManifestHeader)
	}
	macLine := ""
	for _, line := range lines[1:] {
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return m, fmt.Errorf("manifest 行无效: %q", line)
		}
		switch k {
		case "stamp":
			m.Stamp = v
		case "name":
			m.Name = v
		case "created":
			m.Created = v
		case "dirs":
			m.Dirs = strings.Split(v, ",")
			if v == "" {
				m.Dirs = nil
			}
		case "size":
			fmt.Sscanf(v, "%d", &m.Size)
		case "files":
			fmt.Sscanf(v, "%d", &m.Files)
		case "sum":
			tarPath, sum, ok := strings.Cut(v, ":")
			if !ok {
				return m, fmt.Errorf("sum 行无效: %q", v)
			}
			m.Sums[tarPath] = sum
		case "mac":
			macLine = v
		}
	}
	if macLine == "" || key == nil {
		return m, nil // unsigned manifest: parseable but untrusted
	}
	body := strings.TrimRight(text, "\n")
	idx := strings.LastIndex(body, "\nmac=")
	if idx < 0 {
		return m, nil
	}
	bodyOnly := body[:idx+1]
	want := hmac.New(sha256.New, key)
	want.Write([]byte(bodyOnly))
	got, err := hex.DecodeString(macLine)
	if err != nil {
		return m, nil
	}
	m.Signed = hmac.Equal(want.Sum(nil), got)
	return m, nil
}

// Item is one row of snapshot.list.
type Item struct {
	Stamp       string
	Name        string
	Created     string
	Size        int64
	Files       int64
	HasManifest bool
	MacValid    bool
}

// ValidStampDir guards a stamp coming from the wire before it touches the
// filesystem: shape first, so no traversal can reach.
func ValidStampDir(root string, stamp string) (string, error) {
	if !ValidStamp(stamp) {
		return "", fmt.Errorf("stamp %q 不是 8 位日期-6 位时间格式", stamp)
	}
	p := filepath.Join(root, stamp)
	if filepath.Dir(p) != filepath.Clean(root) {
		return "", fmt.Errorf("stamp %q 逃出备份根", stamp)
	}
	return p, nil
}
