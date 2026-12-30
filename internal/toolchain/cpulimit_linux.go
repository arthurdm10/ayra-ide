package toolchain

import (
	"errors"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// limitCPU makes the kernel kill process pid once it has used limit of
// processor time. Children it starts later get the same limit, each for itself.
// The call fails only when a lower limit already holds, which then stays.
func limitCPU(pid int, limit time.Duration) {
	sec := uint64(limit / time.Second)
	// With both limits equal the kernel sends SIGKILL. A lower soft limit would
	// send SIGXCPU, which leaves a core dump.
	_ = unix.Prlimit(pid, unix.RLIMIT_CPU, &unix.Rlimit{Cur: sec, Max: sec}, nil)
}

// waitCPUTime waits until process pid ends, leaving it for Wait to reap, and
// returns its processor time on the clock that limitCPU's limit is checked
// against. The times in os.ProcessState come from another clock, which can be
// well below the limit on a busy machine. It returns 0 if the clock cannot be
// read.
func waitCPUTime(pid int) time.Duration {
	for {
		err := unix.Waitid(unix.P_PID, pid, nil, unix.WEXITED|unix.WNOWAIT, nil)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.EINTR) {
			return 0
		}
	}
	// The kernel's MAKE_PROCESS_CPUCLOCK(pid, CPUCLOCK_PROF).
	clock := int32(^pid << 3)
	var ts unix.Timespec
	if err := unix.ClockGettime(clock, &ts); err != nil {
		return 0
	}
	return time.Duration(ts.Nano())
}

// hitCPULimit reports whether limitCPU's limit ended the process, which used
// the processor time waitCPUTime returned.
func hitCPULimit(ps *os.ProcessState, used, limit time.Duration) bool {
	if ps == nil || limit <= 0 {
		return false
	}
	ws, ok := ps.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled() && ws.Signal() == syscall.SIGKILL && used >= limit
}
