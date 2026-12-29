package debug

import (
	"fmt"
	"strings"
)

const (
	segvMapErr     = 1
	segvAccErr     = 2
	siKernel       = 0x80 // general protection fault; si_addr is always 0
	fpeIntDiv      = 1
	fpeIntOvf      = 2
	nullPageEnd    = 4096
	stackGuardSpan = 1 << 20 // 1 MiB below [stack]
)

// isFatalSignal reports whether sig is a crash signal explained by ExplainCrash.
func isFatalSignal(sig string) bool {
	switch strings.ToUpper(sig) {
	case "SIGSEGV", "SIGFPE", "SIGILL", "SIGBUS", "SIGABRT":
		return true
	default:
		return false
	}
}

// findMapping returns the ProcMap containing addr, if any.
func findMapping(maps []ProcMap, addr uint64) (ProcMap, bool) {
	for _, m := range maps {
		if addr >= m.Start && addr < m.End {
			return m, true
		}
	}
	return ProcMap{}, false
}

func formatMappingLabel(m ProcMap) string {
	path := m.Path
	if path == "" {
		path = "[anonymous]"
	}
	return fmt.Sprintf("0x%x-0x%x %s %s", m.Start, m.End, m.Perms, path)
}

// ExplainCrash converts a fatal Linux signal, its siginfo si_code/si_addr, the
// faulting disassembly line, and /proc/<pid>/maps entries into a plain-language
// CrashInfo. rip is the program counter at the fault: faultAddr == rip means
// the CPU failed to fetch an instruction rather than touch data. Returns nil
// for non-fatal signals.
func ExplainCrash(sig string, siCode int, faultAddr, rip uint64, insn string, maps []ProcMap) *CrashInfo {
	sig = strings.ToUpper(sig)
	if !isFatalSignal(sig) {
		return nil
	}
	info := &CrashInfo{
		Signal:    sig,
		Code:      siCode,
		FaultAddr: faultAddr,
		Insn:      strings.TrimSpace(insn),
	}
	m, hasMap := findMapping(maps, faultAddr)
	if hasMap {
		info.Mapping = formatMappingLabel(m)
	}

	execFault := faultAddr == rip
	switch sig {
	case "SIGSEGV":
		switch siCode {
		case segvMapErr:
			info.CodeName = "SEGV_MAPERR"
			if faultAddr < nullPageEnd && execFault {
				info.Summary = fmt.Sprintf("Jump or return to null/low address 0x%x", faultAddr)
				info.Hint = "Check the call/jmp target or the return address on the stack; it is 0 or a small value."
				return info
			}
			if faultAddr < nullPageEnd {
				info.Summary = fmt.Sprintf("Null pointer dereference at 0x%x", faultAddr)
				info.Hint = "Check the base/index register holding the address before dereferencing; it is 0 or a small offset from NULL."
				return info
			}
			for _, sm := range maps {
				if sm.Path == "[stack]" && faultAddr < sm.Start && sm.Start-faultAddr <= stackGuardSpan {
					info.Summary = fmt.Sprintf("Unmapped access at 0x%x just below [stack]", faultAddr)
					info.Hint = "Likely stack overflow or guard-page hit; check recursion depth or large stack allocations."
					return info
				}
			}
			info.Summary = fmt.Sprintf("Memory access to unmapped address 0x%x", faultAddr)
			info.Hint = "The pointer does not belong to any mapped region in /proc/<pid>/maps."
		case segvAccErr:
			info.CodeName = "SEGV_ACCERR"
			if hasMap {
				label := m.Path
				if label == "" {
					label = "[anonymous]"
				}
				hasR, hasW, hasX := strings.ContainsRune(m.Perms, 'r'), strings.ContainsRune(m.Perms, 'w'), strings.ContainsRune(m.Perms, 'x')
				switch {
				case execFault && !hasX:
					info.Summary = fmt.Sprintf("Permission fault executing non-executable mapping (%s %s) at 0x%x", m.Perms, label, faultAddr)
					info.Hint = "Verify jump/call target or return address; the page lacks execute permission."
				case !hasR && !hasW && !hasX:
					info.Summary = fmt.Sprintf("Access to inaccessible mapping (%s %s) at 0x%x", m.Perms, label, faultAddr)
					info.Hint = "The page has no permissions (guard page or PROT_NONE); check pointer bounds."
				case !hasW && hasR:
					info.Summary = fmt.Sprintf("Permission fault writing read-only mapping (%s %s) at 0x%x", m.Perms, label, faultAddr)
					info.Hint = "Move mutable buffers from .rodata/.text to .data or .bss."
				default:
					info.Summary = fmt.Sprintf("Permission fault accessing mapping (%s %s) at 0x%x", m.Perms, label, faultAddr)
					info.Hint = "Check mapping permissions in /proc/<pid>/maps."
				}
			} else {
				info.Summary = fmt.Sprintf("Memory permission fault at 0x%x", faultAddr)
				info.Hint = "The operation is not permitted for the target memory page."
			}
		case siKernel:
			info.CodeName = "SI_KERNEL"
			info.Summary = "Memory access the CPU does not allow (it reports no address)"
			info.Hint = "Check the memory operand: movdqa, movaps and SSE arithmetic need an address that is a multiple of 16. A 64-bit address outside the valid range, or a privileged instruction, also ends here."
		default:
			info.Summary = fmt.Sprintf("Segmentation fault (si_code=%d) at 0x%x", siCode, faultAddr)
			info.Hint = "Inspect registers and memory operands on the faulting instruction."
		}

	case "SIGFPE":
		switch siCode {
		case fpeIntDiv:
			info.CodeName = "FPE_INTDIV"
			// Linux reports every failed div and idiv with this code.
			info.Summary = "Integer division by zero, or a quotient too large for its register"
			info.Hint = "Check the divisor, and set rdx before dividing: 0 for div, cqo for idiv (edx and cdq for 32-bit operands)."
		case fpeIntOvf:
			info.CodeName = "FPE_INTOVF"
			info.Summary = "Signed integer division overflow"
			info.Hint = "Check for INT_MIN / -1 or a quotient that does not fit in the destination register."
		default:
			info.Summary = fmt.Sprintf("Arithmetic exception (si_code=%d)", siCode)
			info.Hint = "Inspect the operands of the faulting arithmetic instruction."
		}

	case "SIGILL":
		low := strings.ToLower(info.Insn)
		if strings.HasPrefix(low, "ud2") {
			info.Summary = "Illegal/undefined instruction trap (ud2)"
			info.Hint = "Execution reached an explicit ud2 trap instruction."
		} else {
			info.Summary = "Illegal or undefined instruction"
			info.Hint = "Ensure RIP points to valid x86-64 code supported by this CPU."
		}

	case "SIGBUS":
		if siCode == siKernel { // the CPU's stack fault
			info.CodeName = "SI_KERNEL"
			info.Summary = "Memory access through rsp or rbp with an address the CPU does not allow (it reports no address)"
			info.Hint = "rsp or rbp, or an address computed from it, is outside the valid 64-bit range. Check what last wrote the register: a wrong pop, leave or mov, or a saved rbp that was overwritten on the stack."
			return info
		}
		info.Summary = fmt.Sprintf("Bus error at 0x%x (misaligned or invalid backing store)", faultAddr)
		info.Hint = "Check pointer alignment or truncated memory-mapped files."

	case "SIGABRT":
		info.Summary = "Process aborted (SIGABRT)"
		info.Hint = "The process or runtime library raised abort()."
	}
	return info
}
