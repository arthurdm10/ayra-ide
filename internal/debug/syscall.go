package debug

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
)

const (
	maxTempCallBPs = 32
	// syscallArgBytes is how much of the memory at a syscall argument a stop reads.
	syscallArgBytes = 64
)

var linuxErrnos = map[int64]string{
	1: "EPERM", 2: "ENOENT", 3: "ESRCH", 4: "EINTR", 5: "EIO",
	6: "ENXIO", 7: "E2BIG", 8: "ENOEXEC", 9: "EBADF", 10: "ECHILD",
	11: "EAGAIN", 12: "ENOMEM", 13: "EACCES", 14: "EFAULT", 16: "EBUSY",
	17: "EEXIST", 19: "ENODEV", 20: "ENOTDIR", 21: "EISDIR", 22: "EINVAL",
	23: "ENFILE", 24: "EMFILE", 25: "ENOTTY", 27: "EFBIG", 28: "ENOSPC",
	29: "ESPIPE", 30: "EROFS", 31: "EMLINK", 32: "EPIPE", 33: "EDOM",
	34: "ERANGE", 36: "ENAMETOOLONG", 38: "ENOSYS", 39: "ENOTEMPTY",
	40: "ELOOP", 75: "EOVERFLOW", 88: "ENOTSOCK", 95: "EOPNOTSUPP",
	98: "EADDRINUSE", 99: "EADDRNOTAVAIL", 104: "ECONNRESET", 110: "ETIMEDOUT",
	111: "ECONNREFUSED", 115: "EINPROGRESS", 125: "ECANCELED", 133: "EHWPOISON",
}

// linuxErrnoName maps negative Linux syscall return values in [-4095, -1] to
// standard errno names. Non-negative values return "".
func linuxErrnoName(ret int64) string {
	if ret >= 0 || ret < -4095 {
		return ""
	}
	if name, ok := linuxErrnos[-ret]; ok {
		return name
	}
	return fmt.Sprintf("ERRNO_%d", -ret)
}

// parseSyscallEvent extracts a SyscallEvent from a GDB/MI3 syscall-entry or
// syscall-return *stopped record combined with the current register values.
func parseSyscallEvent(stoppedLine string, regs map[string]uint64) *SyscallEvent {
	reason := extractField(stoppedLine, "reason")
	var phase string
	switch reason {
	case "syscall-entry":
		phase = "entry"
	case "syscall-return":
		phase = "return"
	default:
		return nil
	}
	num, _ := strconv.Atoi(extractField(stoppedLine, "syscall-number"))
	ret := int64(regs["rax"])
	ev := &SyscallEvent{
		Phase:  phase,
		Number: num,
		Name:   extractField(stoppedLine, "syscall-name"),
		Args:   [6]uint64{regs["rdi"], regs["rsi"], regs["rdx"], regs["r10"], regs["r8"], regs["r9"]},
		RetVal: ret,
	}
	if phase == "return" {
		ev.Errno = linuxErrnoName(ret)
	}
	return ev
}

// collectCallTargets returns the addresses of up to limit calls in lines other
// than the one at rip: first those after it, then those before it, which a loop
// can come back to.
func collectCallTargets(lines []DisasmLine, rip uint64, limit int) []uint64 {
	var ahead, behind []uint64
	for _, dl := range lines {
		switch {
		case !isCall(dl.Bytes) || dl.Address == rip || slices.Contains(ahead, dl.Address) || slices.Contains(behind, dl.Address):
		case dl.Address > rip:
			ahead = append(ahead, dl.Address)
		default:
			behind = append(behind, dl.Address)
		}
	}
	out := slices.Concat(ahead, behind)
	return out[:min(limit, len(out))]
}

// callsNear returns calls of the function that holds rip, enough for
// collectCallTargets to choose limit from. ok is false when GDB knows no
// function there.
func (s *gdbSession) callsNear(rip uint64, limit int) (calls []DisasmLine, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	start, err := s.funcStart(ctx, rip)
	if err != nil {
		return nil, false
	}
	visit := func(dl DisasmLine) bool {
		if dl.Address-dl.Offset != start {
			return false // the next function
		}
		if dl.Address != rip && isCall(dl.Bytes) {
			calls = append(calls, dl)
		}
		return len(calls) < limit
	}
	// An error ends the walk where the code does.
	_ = s.walkInsns(ctx, rip, math.MaxUint64, visit)
	if len(calls) < limit {
		_ = s.walkInsns(ctx, start, rip, visit)
	}
	return calls, true
}

func (s *gdbSession) takeLastCreatedBP() string {
	s.recordMu.Lock()
	num := s.lastCreatedBP
	s.lastCreatedBP = ""
	s.recordMu.Unlock()
	return num
}

// syscallCall returns the call for Snapshot.SyscallCall, or nil. ev is the
// syscall event of the stop, if any, and insn the current instruction. read
// reports false for memory that cannot be read.
func syscallCall(ev *SyscallEvent, insn []byte, rip uint64, regs map[string]uint64, maps []ProcMap, read func(addr uint64, n int) ([]byte, bool)) *SyscallCall {
	call := &SyscallCall{
		Number: int(int32(regs["rax"])), // the kernel ignores the upper half
		Args:   [6]uint64{regs["rdi"], regs["rsi"], regs["rdx"], regs["r10"], regs["r8"], regs["r9"]},
	}
	switch {
	case ev == nil:
		if !isSyscall(insn) {
			return nil
		}
	case ev.Phase == "entry":
		// rip is past the instruction, and rax no longer holds the number.
		if made, ok := read(rip-2, 2); !ok || !isSyscall(made) {
			return nil
		}
		call.Number = ev.Number
	default:
		return nil
	}
	for i, arg := range call.Args {
		if ClassifyPointer(arg, maps) != "" {
			call.Mem[i], _ = read(arg, syscallArgBytes)
		}
	}
	return call
}

func (s *gdbSession) clearTempBPs(ctx context.Context) {
	s.lockBPs()
	nums := s.tempBPs
	s.tempBPs, s.exitCatchNums = nil, nil
	s.bpMu.Unlock()
	for _, num := range nums {
		if num == "" {
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, commandTimeout)
		_, _ = s.conn.command(dctx, "-break-delete "+num)
		cancel()
	}
}

// SetSyscallCatch enables or disables persistent syscall catchpoints via
// GDB console "catch syscall" (MI3 has no native syscall-catch command).
func (e *GDBEngine) SetSyscallCatch(enabled bool) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if s.replay {
		return errReplaySyscalls
	}
	if enabled && s.machineDir != "" {
		return notInMachine("catch syscalls")
	}
	s.lockBPs()
	defer s.bpMu.Unlock()
	if enabled {
		if s.syscallCatchNum != "" {
			return nil
		}
		_ = s.takeLastCreatedBP()
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		rec, err := s.conn.command(ctx, `-interpreter-exec console "catch syscall"`)
		cancel()
		if err != nil {
			return fmt.Errorf("enable syscall catchpoint: %w", err)
		}
		num := s.takeLastCreatedBP()
		if num == "" {
			num = extractField(rec.Line, "number")
		}
		s.syscallCatchNum = num
		return nil
	}
	if s.syscallCatchNum == "" {
		return nil
	}
	num := s.syscallCatchNum
	s.syscallCatchNum = ""
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	_, err := s.conn.command(ctx, "-break-delete "+num)
	cancel()
	if err != nil {
		return fmt.Errorf("disable syscall catchpoint: %w", err)
	}
	return nil
}

// ContinueUntilSyscall resumes execution until the next syscall entry or
// return, installing a temporary "tcatch syscall" if persistent catchpoints
// are not currently active.
func (e *GDBEngine) ContinueUntilSyscall() error {
	if s := e.currentSession(); s != nil && s.replay {
		return errReplaySyscalls
	}
	return e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		if s.machineDir != "" {
			return "", "", notInMachine("continue until syscall")
		}
		s.lockBPs()
		hasPersistent := s.syscallCatchNum != ""
		if !hasPersistent {
			if _, err := s.tempSyscallCatchLocked("tcatch syscall"); err != nil {
				s.bpMu.Unlock()
				return "", "", fmt.Errorf("continue until syscall: %w", err)
			}
		}
		s.bpMu.Unlock()
		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by Continue until Syscall")
		s.gatherMu.Unlock()
		return "-exec-continue", "", nil
	})
}

// tempSyscallCatchLocked adds a catchpoint with the console command cmd, removed
// at the next published stop, and returns its number, or "" when GDB did not
// report one. The caller holds bpMu.
func (s *gdbSession) tempSyscallCatchLocked(cmd string) (string, error) {
	_ = s.takeLastCreatedBP()
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, "-interpreter-exec console "+miQuote(cmd))
	if err != nil {
		return "", err
	}
	num := s.takeLastCreatedBP()
	if num == "" {
		num = extractField(rec.Line, "number")
	}
	if num != "" {
		s.tempBPs = append(s.tempBPs, num)
	}
	return num, nil
}

// exitCatch is one way for a program to exit: the number of the syscall that
// ends the calling thread, that of the one that ends them all, and the condition
// that tells them from the same numbers in another syscall ABI.
type exitCatch struct{ thread, group, cond string }

// ContinueUntilExit resumes execution until the entry of a syscall that ends
// the program, letting GDB skip every other syscall by itself.
func (e *GDBEngine) ContinueUntilExit() error {
	if len(exitCatches) == 0 {
		return errors.ErrUnsupported
	}
	if s := e.currentSession(); s != nil && s.replay {
		return errReplaySyscalls
	}
	return e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		if s.machineDir != "" {
			return "", "", notInMachine("continue until exit")
		}
		if err := s.catchExits(); err != nil {
			s.clearTempBPs(context.Background())
			return "", "", fmt.Errorf("continue until exit: %w", err)
		}
		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by Continue until Exit")
		s.gatherMu.Unlock()
		return "-exec-continue", "", nil
	})
}

func (s *gdbSession) catchExits() error {
	s.lockBPs()
	defer s.bpMu.Unlock()
	for _, c := range exitCatches {
		// Not a tcatch, which the exit of the first thread would use up.
		num, err := s.tempSyscallCatchLocked("catch syscall " + c.thread + " " + c.group)
		if err != nil {
			return err
		}
		if num == "" {
			return errors.New("GDB reported no catchpoint number")
		}
		s.exitCatchNums = append(s.exitCatchNums, num)
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		_, err = s.conn.command(ctx, "-break-condition "+num+" "+c.cond)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

// passThreadExit resumes the program if stoppedLine is a stop of
// ContinueUntilExit where only one of its threads ends, and reports whether it did.
func (s *gdbSession) passThreadExit(stoppedLine string) bool {
	number := extractField(stoppedLine, "syscall-number")
	if !slices.ContainsFunc(exitCatches, func(c exitCatch) bool { return c.thread == number }) {
		return false
	}
	s.lockBPs()
	ours := slices.Contains(s.exitCatchNums, extractField(stoppedLine, "bkptno"))
	s.bpMu.Unlock()
	if !ours {
		return false
	}
	info, err := s.threadInfo()
	if err != nil {
		return false
	}
	// A thread that was let past its exit call can still be listed, the first
	// one until the program ends.
	key := func(id string) string { return fmt.Sprintf("%d.%s", s.inferiorPID.Load(), id) }
	if s.exiting == nil {
		s.exiting = make(map[string]bool)
	}
	s.exiting[key(extractField(stoppedLine, "thread-id"))] = true
	list, _ := extractMIList(info, "threads")
	if !slices.ContainsFunc(extractMITuples(list), func(t string) bool { return !s.exiting[key(extractField(t, "id"))] }) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	_, err = s.conn.command(ctx, "-exec-continue")
	return err == nil
}

// ContinueUntilCall sets temporary breakpoints on up to 32 call instructions in
// the current function, those ahead first, and continues. Remaining temp
// breakpoints are removed on the next stop or error.
func (e *GDBEngine) ContinueUntilCall() error {
	return e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		if err := s.need64("Continue until Call works"); err != nil {
			return "", "", err
		}
		s.gatherMu.Lock()
		rip := s.lastRIP
		fallback := s.lastDisasm
		s.gatherMu.Unlock()

		lines, ok := s.callsNear(rip, maxTempCallBPs)
		if !ok {
			lines = fallback
		}
		targets := collectCallTargets(lines, rip, maxTempCallBPs)
		if len(targets) == 0 {
			return "", "", errors.New("no call instruction in current function")
		}

		inserted := make([]string, 0, len(targets))
		for _, addr := range targets {
			ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
			rec, err := s.conn.command(ctx, fmt.Sprintf("-break-insert -t *0x%x", addr))
			cancel()
			if err != nil {
				for _, num := range inserted {
					dctx, dcancel := context.WithTimeout(context.Background(), commandTimeout)
					_, _ = s.conn.command(dctx, "-break-delete "+num)
					dcancel()
				}
				return "", "", fmt.Errorf("continue until call (0x%x): %w", addr, err)
			}
			if num := extractField(rec.Line, "number"); num != "" {
				inserted = append(inserted, num)
			}
		}
		s.lockBPs()
		s.tempBPs = inserted
		s.bpMu.Unlock()

		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by Continue until Call")
		s.gatherMu.Unlock()
		return "-exec-continue", "", nil
	})
}
