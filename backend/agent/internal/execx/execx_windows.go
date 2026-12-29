//go:build windows

package execx

import (
	"os/exec"
)

// setProcAttr: windows has no POSIX process groups — CreateNewProcessGroup
// would need golang.org/x/sys/windows; the dev-host build keeps the plain
// form (compose itself only runs on linux rootd).
func setProcAttr(_ *exec.Cmd) {}

// killGroup terminates the child (no group semantics on windows).
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
