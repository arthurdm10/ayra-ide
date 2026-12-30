// Package pty opens pseudo-terminals that give a run or debug session an
// interactive stdin/stdout. Headless; no UI imports.
package pty

import (
	"fmt"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// Open allocates a pseudo-terminal pair. The program under test gets the
// slave (slave.Name() is "/dev/pts/N", the path GDB's -inferior-tty-set
// needs); the IDE reads output from and writes input to the master.
//
// The master is pollable, so Close unblocks a pending Read. Neither side
// becomes the caller's controlling terminal. Terminal modes stay at kernel
// defaults: ICANON and ECHO (the pty echoes typed input), ONLCR (output lines
// end in "\r\n"), and ISIG (writing 0x03 sends SIGINT to the foreground
// process group).
func Open() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open pty master: %w", err)
	}
	// Fd() would switch the master to blocking mode and break Close-unblocks-
	// Read, so the ioctls go through SyscallConn.
	rc, err := master.SyscallConn()
	if err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("pty master conn: %w", err)
	}
	var n int
	var ioErr error
	if err := rc.Control(func(fd uintptr) {
		if ioErr = unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); ioErr != nil {
			return
		}
		n, ioErr = unix.IoctlGetInt(int(fd), unix.TIOCGPTN)
	}); err != nil {
		ioErr = err
	}
	if ioErr != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("unlock pty: %w", ioErr)
	}
	slave, err = os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("open pty slave: %w", err)
	}
	return master, slave, nil
}

// FlushEcho waits until input already written to the master has been echoed.
// Call it before closing the last slave: the kernel wakes a program that reads
// a line before it echoes that line, so if the program exits at once, closing
// the slave can discard the echo. If the program left a whole line unread, it
// returns without waiting.
func FlushEcho(slave *os.File) {
	rc, err := slave.SyscallConn()
	if err != nil {
		return
	}
	// Polling a terminal that has nothing to read makes the kernel finish the
	// input work it has queued, which includes the echo.
	_ = rc.Control(func(fd uintptr) {
		_, _ = unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 0)
	})
}
