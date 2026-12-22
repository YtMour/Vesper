//go:build windows

package ops

import (
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func time_now() int64 { return time.Now().Unix() }

// DiskUsage returns total and free bytes for a path via GetDiskFreeSpaceExW.
// API order: (dir, freeBytesAvailableToCaller, totalNumberOfBytes,
// totalNumberOfFreeBytes).
func DiskUsage(path string) (total, free int64, err error) {
	root := volumeRoot(path)
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	proc := kernel32.NewProc("GetDiskFreeSpaceExW")
	var freeAvail, totalBytes, totalFree int64
	rootPtr, _ := syscall.UTF16PtrFromString(root)
	r1, _, e := proc.Call(
		uintptr(unsafe.Pointer(rootPtr)),
		uintptr(unsafe.Pointer(&freeAvail)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if r1 == 0 {
		return 0, 0, errWin32(root, e)
	}
	return totalBytes, freeAvail, nil
}

func volumeRoot(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	vol := abs[:2]
	if len(vol) == 2 && strings.HasSuffix(vol, ":") {
		return vol + `\`
	}
	return abs
}

func errWin32(root string, e error) error {
	if e == nil {
		e = syscall.GetLastError()
	}
	return &win32Error{root: root, err: e}
}

type win32Error struct {
	root string
	err  error
}

func (e *win32Error) Error() string {
	return "GetDiskFreeSpaceExW " + e.root + ": " + e.err.Error()
}
