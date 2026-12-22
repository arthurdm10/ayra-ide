package toolchain

import (
	"os/exec"
	"syscall"
)

// attachTTY makes the child a session leader whose controlling terminal is
// its stdin (the pty slave), so terminal signals such as ^C reach it. A session
// leader already leads its own process group, so this replaces ownProcessGroup.
func attachTTY(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	return nil
}
