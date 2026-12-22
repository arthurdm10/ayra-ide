package debug

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const maxTempCallBPs = 32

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

// collectCallTargets returns up to limit unique instruction start addresses
// in lines whose lowercase mnemonic is "call" or "callq", excluding rip.
func collectCallTargets(lines []DisasmLine, rip uint64, limit int) []uint64 {
	if limit <= 0 {
		limit = maxTempCallBPs
	}
	var out []uint64
	seen := make(map[uint64]struct{}, min(len(lines), limit))
	for _, dl := range lines {
		if dl.Address == 0 || dl.Address == rip {
			continue
		}
		if _, dup := seen[dl.Address]; dup {
			continue
		}
		fields := strings.Fields(dl.Text)
		if len(fields) == 0 {
			continue
		}
		mnem := strings.ToLower(fields[0])
		if mnem != "call" && mnem != "callq" {
			continue
		}
		seen[dl.Address] = struct{}{}
		out = append(out, dl.Address)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (s *gdbSession) takeLastCreatedBP() string {
	s.recordMu.Lock()
	num := s.lastCreatedBP
	s.lastCreatedBP = ""
	s.recordMu.Unlock()
	return num
}

func (s *gdbSession) clearTempCallBPs(ctx context.Context) {
	s.bpMu.Lock()
	nums := s.tempCallBPs
	s.tempCallBPs = nil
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
	s.bpMu.Lock()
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
		s.bpMu.Lock()
		hasPersistent := s.syscallCatchNum != ""
		if !hasPersistent {
			if _, err := s.tempSyscallCatchLocked(""); err != nil {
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

// tempSyscallCatchLocked adds a temporary catchpoint for the space-separated
// syscall numbers (all syscalls when empty), removed at the next stop, and
// returns its number, or "" when GDB did not report one. The caller holds bpMu.
func (s *gdbSession) tempSyscallCatchLocked(syscalls string) (string, error) {
	_ = s.takeLastCreatedBP()
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, "-interpreter-exec console "+miQuote(strings.TrimSpace("tcatch syscall "+syscalls)))
	if err != nil {
		return "", err
	}
	num := s.takeLastCreatedBP()
	if num == "" {
		num = extractField(rec.Line, "number")
	}
	if num != "" {
		s.tempCallBPs = append(s.tempCallBPs, num)
	}
	return num, nil
}

// exitCatch is one way for a program to exit: the syscall numbers, and the
// condition that tells them from the same numbers in another syscall ABI.
type exitCatch struct{ syscalls, cond string }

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
		if err := s.catchExits(); err != nil {
			s.clearTempCallBPs(context.Background())
			return "", "", fmt.Errorf("continue until exit: %w", err)
		}
		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by Continue until Exit")
		s.gatherMu.Unlock()
		return "-exec-continue", "", nil
	})
}

func (s *gdbSession) catchExits() error {
	s.bpMu.Lock()
	defer s.bpMu.Unlock()
	for _, c := range exitCatches {
		num, err := s.tempSyscallCatchLocked(c.syscalls)
		if err != nil {
			return err
		}
		if num == "" {
			return errors.New("GDB reported no catchpoint number")
		}
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		_, err = s.conn.command(ctx, "-break-condition "+num+" "+c.cond)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

// ContinueUntilCall sets temporary breakpoints on call/callq instructions in
// the current function (capped at 32) and continues. Remaining temp
// breakpoints are removed on the next stop or error.
func (e *GDBEngine) ContinueUntilCall() error {
	return e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		s.gatherMu.Lock()
		rip := s.lastRIP
		fallback := s.lastDisasm
		s.gatherMu.Unlock()

		var lines []DisasmLine
		if rip != 0 {
			ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
			rec, err := s.conn.command(ctx, "-data-disassemble -a 0x"+strconv.FormatUint(rip, 16)+" -- 2")
			cancel()
			if err == nil {
				lines = parseDisasm(rec.Line)
			}
		}
		if len(lines) == 0 {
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
		s.bpMu.Lock()
		s.tempCallBPs = inserted
		s.bpMu.Unlock()

		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by Continue until Call")
		s.gatherMu.Unlock()
		return "-exec-continue", "", nil
	})
}
