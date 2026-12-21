//go:build !linux

package toolchain

import (
	"errors"
	"os/exec"
)

// attachTTY is not implemented on this OS yet.
func attachTTY(*exec.Cmd) error {
	return errors.ErrUnsupported
}
