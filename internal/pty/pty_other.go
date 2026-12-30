//go:build !linux

package pty

import (
	"errors"
	"os"
)

// Open is not implemented on this OS yet; it always fails with
// errors.ErrUnsupported so callers can report it.
func Open() (master, slave *os.File, err error) {
	return nil, nil, errors.ErrUnsupported
}

// FlushEcho does nothing on this OS, where Open never returns a terminal.
func FlushEcho(*os.File) {}
