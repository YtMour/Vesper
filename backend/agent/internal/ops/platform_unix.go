//go:build !windows

package ops

import (
	"fmt"
	"syscall"
	"time"
)

func time_now() int64 { return time.Now().Unix() }

// DiskUsage returns total and free bytes for a path via statfs.
func DiskUsage(path string) (total, free int64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, fmt.Errorf("statfs %s: %w", path, err)
	}
	bs := int64(st.Bsize)
	// Bfree = total free blocks (Bavail = unprivileged; Bfree is fine for a
	// read-only usage report).
	return int64(st.Blocks) * bs, int64(st.Bfree) * bs, nil
}
