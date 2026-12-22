//go:build !linux

package toolchain

import "os/exec"

// ownProcessGroup is not implemented on this OS yet.
func ownProcessGroup(*exec.Cmd) {}

// killProcessGroup kills only the started child on this OS.
func killProcessGroup(cmd *exec.Cmd) error { return cmd.Process.Kill() }
