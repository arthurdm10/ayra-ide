package toolchain

import (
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

// hitCPULimit reports whether limitCPU's limit ended the process.
func hitCPULimit(ps *os.ProcessState, limit time.Duration) bool {
	if ps == nil || limit <= 0 {
		return false
	}
	ws, ok := ps.Sys().(syscall.WaitStatus)
	// The kernel counts the limit in clock ticks, so the exact time can be a
	// little lower.
	return ok && ws.Signaled() && ws.Signal() == syscall.SIGKILL && ps.UserTime()+ps.SystemTime() >= limit*9/10
}
