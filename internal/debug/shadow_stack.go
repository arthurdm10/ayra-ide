package debug

import (
	"slices"
	"strconv"
	"strings"
)

type shadowFrame struct {
	returnAddr uint64
	entryRSP   uint64
	callAddr   uint64    // address of the call instruction
	callText   string    // its disassembly text
	saved      [6]uint64 // callee-saved registers at the call, in calleeSaved order
	misaligned bool      // rsp % 16 != 0 immediately before the call
	over       bool      // the callee ran inside one command, so calls it made may be missing above
}

// shadowStack tracks call/ret transitions across single-steps so Step Out can
// return cleanly from frameless x86-64 callees (such as mid-body push without
// CFI) where GDB's frame unwinder fails.
type shadowStack struct {
	frames             []shadowFrame
	valid              bool
	pending            *shadowFrame
	invalidationReason string
}

type stackFrame struct {
	Level int
	Addr  uint64
	Func  string
}

// isCallInstruction reports whether the x86-64 machine code bytes encode a CALL
// instruction (`E8` rel32 or `FF /2` r/m64), skipping legacy and REX prefixes.
func isCallInstruction(code []byte) bool {
	i := 0
	for i < len(code) {
		switch code[i] {
		case 0x66, 0x67, 0x26, 0x2e, 0x36, 0x3e, 0x64, 0x65, 0xf0, 0xf2, 0xf3:
			i++
		default:
			goto doneLegacy
		}
	}
doneLegacy:
	if i < len(code) && code[i] >= 0x40 && code[i] <= 0x4f {
		i++ // optional REX prefix
	}
	if i >= len(code) {
		return false
	}
	switch code[i] {
	case 0xe8:
		return true
	case 0xff:
		if i+1 >= len(code) {
			return false
		}
		modrmReg := (code[i+1] >> 3) & 7
		return modrmReg == 2
	default:
		return false
	}
}

func (ss *shadowStack) clone() shadowStack {
	out := *ss
	out.frames = slices.Clone(ss.frames)
	if ss.pending != nil {
		p := *ss.pending
		out.pending = &p
	}
	return out
}

// armBeforeStep records the call at rip, if any, so the next stop can push
// its frame (step into) or check it at once (step over). saved holds the
// callee-saved registers at rip. A cleared stack starts again here: the frames
// it lost stay unchecked, but this call can be checked.
func (ss *shadowStack) armBeforeStep(disasm []DisasmLine, rip, rsp uint64, saved [6]uint64, over bool) {
	ss.pending = nil
	if rip == 0 || rsp == 0 {
		return
	}
	for _, dl := range disasm {
		if dl.Address == rip && len(dl.Bytes) > 0 && isCallInstruction(dl.Bytes) {
			ss.valid, ss.invalidationReason = true, ""
			ss.pending = &shadowFrame{
				returnAddr: rip + uint64(len(dl.Bytes)),
				entryRSP:   rsp - 8,
				callAddr:   rip,
				callText:   dl.Text,
				saved:      saved,
				misaligned: rsp%16 != 0,
				over:       over,
			}
			return
		}
	}
}

func (ss *shadowStack) invalidate(reason string) {
	ss.frames = nil
	ss.pending = nil
	ss.valid = false
	ss.invalidationReason = reason
}

// returned reports whether a stop at rip/rsp is the return of f.
func (f shadowFrame) returned(rip, rsp uint64) bool {
	return rip == f.returnAddr && rsp == f.entryRSP+8
}

// onStop advances the shadow stack for a stop and reports ABI findings. The
// order matters: the pending frame resolves first, returned frames pop and are
// checked next, and only then does the outermost-frame reset clear the stack,
// so the return into _start is still checked.
func (ss *shadowStack) onStop(rip, rsp uint64, now [6]uint64, readQword func(uint64) (uint64, bool), outermost bool) ABIReport {
	var violations []ABIViolation
	if pending := ss.pending; pending != nil {
		ss.pending = nil
		if ss.valid {
			switch {
			case pending.over && pending.returned(rip, rsp):
				violations = append(violations, checkABIReturn(*pending, now)...)
			case pending.over && rsp <= pending.entryRSP:
				// Stopped inside the callee (breakpoint, signal): keep the frame.
				if val, ok := readQword(pending.entryRSP); ok && val == pending.returnAddr {
					ss.frames = append(ss.frames, *pending)
				}
			case !pending.over && rsp == pending.entryRSP:
				if val, ok := readQword(rsp); ok && val == pending.returnAddr {
					ss.frames = append(ss.frames, *pending)
				}
			}
		}
	}
	if ss.valid && rsp != 0 {
		// Pop any frames whose return slot was already popped by ret.
		for len(ss.frames) > 0 {
			top := ss.frames[len(ss.frames)-1]
			if rsp <= top.entryRSP {
				break
			}
			ss.frames = ss.frames[:len(ss.frames)-1]
			if top.returned(rip, rsp) {
				violations = append(violations, checkABIReturn(top, now)...)
			}
		}
	}
	if outermost {
		ss.frames = nil
		ss.valid = true
		ss.invalidationReason = ""
	}
	return ss.report(violations)
}

// report builds the ABIReport for the current validity.
func (ss *shadowStack) report(violations []ABIViolation) ABIReport {
	if !ss.valid {
		return ABIReport{Reason: ss.invalidationReason}
	}
	return ABIReport{Checked: true, Violations: violations}
}

// misalignedFrames returns the live frames whose call was made with a
// misaligned stack, innermost first. A fatal signal inside such a callee
// (movaps in libc) is reported through them because no ret ever happens.
func (ss *shadowStack) misalignedFrames() []ABIViolation {
	if !ss.valid {
		return nil
	}
	var out []ABIViolation
	for _, f := range slices.Backward(ss.frames) {
		if f.misaligned {
			out = append(out, misalignedViolation(f))
		}
	}
	return out
}

// parseStackFrames parses GDB/MI3 `-stack-list-frames 0 1` output.
func parseStackFrames(line string) []stackFrame {
	body, ok := extractMIList(line, "stack")
	if !ok || strings.TrimSpace(body) == "" {
		return nil
	}
	var out []stackFrame
	for _, tuple := range extractMITuples(body) {
		level, _ := strconv.Atoi(extractField(tuple, "level"))
		addr, _ := parseHexUint64(extractField(tuple, "addr"))
		fn := extractField(tuple, "func")
		out = append(out, stackFrame{
			Level: level,
			Addr:  addr,
			Func:  fn,
		})
	}
	return out
}

func isOutermostFrame(frames []stackFrame) bool {
	if len(frames) == 0 {
		return false
	}
	f0 := frames[0]
	return (f0.Func == "_start" || f0.Func == "main") && len(frames) == 1
}

// corrects reports whether the shadow stack knows that caller, the frame GDB
// unwound to, is not the caller. Without unwind info GDB guesses, and takes a
// code address that the function pushed for the return address. GDB is right
// where calls may be missing from the shadow stack, and in a signal handler,
// which no call entered.
func (ss *shadowStack) corrects(caller stackFrame, readQword func(uint64) (uint64, bool)) bool {
	if ss == nil || !ss.valid || len(ss.frames) == 0 || caller.Func == "<signal handler called>" {
		return false
	}
	top := ss.frames[len(ss.frames)-1]
	if top.over || top.returnAddr == caller.Addr {
		return false
	}
	val, ok := readQword(top.entryRSP)
	return ok && val == top.returnAddr
}

// decideStepOut selects -exec-finish when GDB can unwind cleanly, falls back to
// the verified shadow call stack on frameless callees, and otherwise returns
// StepOutDisabled with a plain-language reason.
func decideStepOut(frames []stackFrame, ss *shadowStack, readQword func(uint64) (uint64, bool)) StepOutState {
	if len(frames) > 0 && frames[0].Func == "_start" {
		return StepOutState{
			Method: StepOutDisabled,
			Reason: "at entry point (_start)",
		}
	}

	if len(frames) >= 2 && frames[1].Addr != 0 && frames[1].Func != "" && frames[1].Func != "??" && !ss.corrects(frames[1], readQword) {
		return StepOutState{
			Method:     StepOutFinish,
			Reason:     "unwind",
			ReturnAddr: frames[1].Addr,
		}
	}

	if ss != nil && ss.valid && len(ss.frames) > 0 {
		top := ss.frames[len(ss.frames)-1]
		val, ok := readQword(top.entryRSP)
		if !ok {
			return StepOutState{
				Method: StepOutDisabled,
				Reason: "cannot read return address on stack",
			}
		}
		if val != top.returnAddr {
			return StepOutState{
				Method: StepOutDisabled,
				Reason: "return address on stack was modified",
			}
		}
		return StepOutState{
			Method:     StepOutShadow,
			Reason:     "shadow stack",
			ReturnAddr: top.returnAddr,
			entryRSP:   top.entryRSP,
		}
	}

	if ss != nil && !ss.valid && ss.invalidationReason != "" {
		return StepOutState{
			Method: StepOutDisabled,
			Reason: ss.invalidationReason + " (no frame unwind info)",
		}
	}
	return StepOutState{
		Method: StepOutDisabled,
		Reason: "no caller frame available",
	}
}
