//go:build linux

package procops

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// uidOf resolves the uid of a /proc/pid directory owner.
func uidOf(fi os.FileInfo) (string, bool) {
	st, ok := fi.Sys().(*unix.Stat_t)
	if !ok {
		return "", false
	}
	return strconv.Itoa(int(st.Uid)), true
}

// errProcNotFound is the platform's "no such process" sentinel.
var errProcNotFound error = unix.ESRCH

// killProc sends sig to pid (linux syscall).
func killProc(pid int, sig int) error {
	return unix.Kill(pid, unix.Signal(sig))
}
