// Package safepath is the jail resolver + atomic writer (PHASE2_DOCKER_DESIGN
// B.5, M2.0 base landed with M2.2). Consumers: compose file write (jail root
// = project working_dir) and future docker bind validation.
//
// The symlink lesson is borrowed from mini-panel internal/safedir/ — a
// prefix check on the cleaned path alone is bypassable by one symlink
// pointing out of the jail, so Resolve re-runs the prefix check AFTER
// EvalSymlinks on the longest existing parent and splices the tail back.
package safepath

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Resolve jail-resolves p against allowedRoots (symlink-safe).
//
// Rules:
//   - p may be absolute (cleaned + prefix-checked) or relative (joined onto
//     the FIRST jail root that contains it as a directory — callers pass
//     exactly one root for compose, so join semantics are unambiguous);
//   - every jail root is cleaned to an absolute path first;
//   - after the lexical check, the longest existing ancestor is
//     EvalSymlinks'd and the prefix check re-runs on the real path with the
//     remaining tail spliced back (a symlinked dir inside the jail pointing
//     outside now fails; a symlinked file inside the jail stays inside);
//   - the result is the cleaned (lexically) resolved absolute path.
func Resolve(jailRoots []string, p string) (string, error) {
	if len(jailRoots) == 0 {
		return "", fmt.Errorf("safepath: no jail roots")
	}
	if p == "" {
		return "", fmt.Errorf("safepath: empty path")
	}

	roots := make([]string, 0, len(jailRoots))
	for _, r := range jailRoots {
		abs, err := filepath.Abs(filepath.Clean(r))
		if err != nil {
			return "", fmt.Errorf("safepath: jail root %q: %w", r, err)
		}
		roots = append(roots, abs)
	}

	candidate := p
	if !filepath.IsAbs(candidate) {
		// Relative: resolve against the first root.
		candidate = filepath.Join(roots[0], candidate)
	}
	candidate = filepath.Clean(candidate)

	if !withinAny(candidate, roots) {
		return "", fmt.Errorf("safepath: %q escapes jail", p)
	}

	// Symlink-safe re-check: resolve the longest existing parent, splice the
	// tail back, re-run the prefix check.
	real, err := resolveSymlinksTail(candidate)
	if err != nil {
		return "", err
	}
	if !withinAny(real, roots) {
		return "", fmt.Errorf("safepath: %q resolves outside jail via symlinks", p)
	}
	return candidate, nil
}

// withinAny reports whether path is root or under any root (path-segment
// aware: "/opt/vesper" must contain "/opt/vesper-x" nowhere).
func withinAny(path string, roots []string) bool {
	for _, r := range roots {
		if path == r {
			return true
		}
		if strings.HasPrefix(path, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// resolveSymlinksTail walks up to the longest existing ancestor, evaluates
// symlinks on it, and appends the missing tail segments.
func resolveSymlinksTail(p string) (string, error) {
	existing := p
	var tail []string
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break // filesystem root reached; nothing exists
		}
		tail = append([]string{filepath.Base(existing)}, tail...)
		existing = parent
	}
	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		// Nothing resolvable (e.g. dangling): fall back to the lexical path.
		return p, nil
	}
	return filepath.Join(append([]string{resolved}, tail...)...), nil
}

// WriteAtomic writes data to path (absolute, already jail-resolved) via
// create-tmp-in-same-dir → write → fsync → chmod 0644 → rename. No half
// written file ever lands at path.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	if perm == 0 {
		perm = 0o644
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("safepath: mkdir %q: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".vesper-tmp-*")
	if err != nil {
		return fmt.Errorf("safepath: createTemp %q: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("safepath: write %q: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("safepath: fsync %q: %w", tmpName, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return fmt.Errorf("safepath: chmod %q: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("safepath: close %q: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("safepath: rename %q -> %q: %w", tmpName, path, err)
	}
	return nil
}
