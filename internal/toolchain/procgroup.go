package toolchain

import "os/exec"

// KillGroupOnCancel puts cmd in its own process group, makes cancellation kill
// the group, and returns a function that kills what is left of it after Wait.
// cmd must come from exec.CommandContext and not be started yet. Wait is also
// bounded, so it can return exec.ErrWaitDelay when a process that exited 0 left
// a child holding its output open. Outside Linux only the started process is
// killed.
func KillGroupOnCancel(cmd *exec.Cmd) (kill func()) {
	ownProcessGroup(cmd)
	cmd.Cancel = func() error { return killProcessGroup(cmd) }
	cmd.WaitDelay = runWaitDelay
	return func() {
		if cmd.Process != nil {
			_ = killProcessGroup(cmd)
		}
	}
}
