//go:build !linux

package procops

// platform seams for non-linux builds (dev/test): the backend only runs on
// linux; these keep the module compiling on a Windows dev box.

import (
	"errors"
	"os"
)

func uidOf(fi os.FileInfo) (string, bool) { return "", false }

var errProcNotFound = errors.New("进程不存在")

func killProc(pid int, sig int) error {
	return errProcNotFound
}
