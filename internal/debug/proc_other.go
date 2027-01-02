//go:build !linux

package debug

import "os/exec"

func configureProcessGroup(_ *exec.Cmd) {}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

func startWithParent(cmd *exec.Cmd, _ <-chan struct{}) error { return cmd.Start() }
