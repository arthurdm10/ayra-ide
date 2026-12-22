package toolchain

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// ownProcessGroup starts the child in a new process group so that
// killProcessGroup reaches the processes it forks.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcessGroup kills a started child and everything left in its group. It
// returns os.ErrProcessDone when nothing is left.
func killProcessGroup(cmd *exec.Cmd) error {
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}
