//go:build linux

package debug

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// writeLauncher writes script to an executable file that exists only in memory,
// and returns the path by which GDB, a child of this process, can run it while
// the file stays open. So no file is left when the IDE is killed, and a
// temporary directory that forbids execution does not matter.
func writeLauncher(script string) (f *os.File, path string, err error) {
	// GDB treats a shell whose name ends in "csh" differently; this one's ends in
	// a number.
	fd, err := unix.MemfdCreate("ayra-ide-launcher", unix.MFD_CLOEXEC|unix.MFD_EXEC)
	if errors.Is(err, unix.EINVAL) { // before Linux 6.3, where every such file is executable
		fd, err = unix.MemfdCreate("ayra-ide-launcher", unix.MFD_CLOEXEC)
	}
	if err != nil {
		return nil, "", os.NewSyscallError("memfd_create", err)
	}
	f = os.NewFile(uintptr(fd), "launcher")
	if _, err := f.WriteString(script); err != nil {
		_ = f.Close()
		return nil, "", err
	}
	return f, fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), fd), nil
}
