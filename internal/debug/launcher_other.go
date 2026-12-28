//go:build !linux

package debug

import (
	"errors"
	"os"
)

// writeLauncher is only implemented for Linux.
func writeLauncher(string) (*os.File, string, error) {
	return nil, "", errors.ErrUnsupported
}
