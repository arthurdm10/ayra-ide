package debug

import (
	"slices"
	"strconv"
	"strings"
)

type shadowFrame struct {
	returnAddr uint64
	entryRSP   uint64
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

func (ss *shadowStack) armBeforeStepInto(disasm []DisasmLine, rip, rsp uint64) {
	ss.pending = nil
	if !ss.valid || rip == 0 || rsp == 0 {
		return
	}
	for _, dl := range disasm {
		if dl.Address == rip && len(dl.Bytes) > 0 && isCallInstruction(dl.Bytes) {
			ss.pending = &shadowFrame{
				returnAddr: rip + uint64(len(dl.Bytes)),
				entryRSP:   rsp - 8,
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

func (ss *shadowStack) onStop(rip, rsp uint64, readQword func(uint64) (uint64, bool), outermost bool) {
	if pending := ss.pending; pending != nil {
		ss.pending = nil
		if ss.valid && rsp == pending.entryRSP {
			if val, ok := readQword(rsp); ok && val == pending.returnAddr {
				ss.frames = append(ss.frames, *pending)
			}
		}
	}
	if outermost {
		ss.frames = nil
		ss.valid = true
		ss.invalidationReason = ""
		return
	}
	if !ss.valid || rsp == 0 {
		return
	}
	// Pop any frames whose return slot was already popped by ret.
	for len(ss.frames) > 0 {
		top := ss.frames[len(ss.frames)-1]
		if rsp > top.entryRSP {
			ss.frames = ss.frames[:len(ss.frames)-1]
			continue
		}
		break
	}
	_ = rip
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

	if len(frames) >= 2 && frames[1].Addr != 0 && frames[1].Func != "" && frames[1].Func != "??" {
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
