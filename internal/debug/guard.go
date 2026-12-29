package debug

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/arch/x86/x86asm"
)

// StackGuard marks a watchpoint that guards one slot of a running function. The
// engine removes it at the first stop where that call is known to be over.
type StackGuard struct {
	Slot, Entry, ReturnSlot uint64 // Entry and ReturnSlot are those of the CallFrame
	Func, What              string // "copy", "return address" or "saved rbx"
}

// GuardHit is one write to a guarded slot. Old is the value before the write and
// New the one after it, whichever way the program runs.
type GuardHit struct {
	Guard StackGuard
	// Unproven is set when the call frames do not tell whether the guarded call is
	// still running, as in code without symbols. The function may have returned and
	// the slot may be in use for something else, so do not claim then that its
	// return address or saved register was overwritten.
	Unproven bool
	Insn     string // the instruction that wrote, "" if not certain
	File     string // where Insn is; "" and 0 without it or without source
	Line     int
	Old      uint64
	New      uint64
	// OldText is Old as "main+0x12", "" if not an address in the program.
	OldText string
}

// condition keeps the watchpoint quiet when a later call pushes its return
// address into the slot, which leaves rsp at the slot.
func (g StackGuard) condition() string {
	return fmt.Sprintf("(unsigned long)$rsp < 0x%x", g.Slot)
}

// find returns the frame of the guarded call, or whether frames show that it is
// over. Neither is known when they do not reach far enough up the stack.
func (g StackGuard) find(frames []CallFrame) (f *CallFrame, over bool) {
	i := slices.IndexFunc(frames, func(f CallFrame) bool { return f.ReturnSlot >= g.ReturnSlot })
	if i < 0 {
		return nil, false
	}
	f = &frames[i]
	if f.ReturnSlot == g.ReturnSlot {
		switch f.Entry {
		case g.Entry:
			return f, false
		case 0: // a function that was not identified
			return nil, false
		}
	}
	return nil, true
}

// watchChange is what GDB says a watchpoint saw.
type watchChange struct{ old, new uint64 }

// watchChanges returns the changes that a stop record reports, by GDB number.
// One stop can report several watchpoints, each with fields of the same names.
func watchChanges(stoppedLine string) map[string]watchChange {
	changes := map[string]watchChange{}
	reports := strings.Split(stoppedLine, "wpt={")
	for _, r := range reports[1:] {
		before, err := strconv.ParseUint(extractField(r, "old"), 0, 64)
		after, err2 := strconv.ParseUint(extractField(r, "new"), 0, 64)
		if err == nil && err2 == nil {
			changes[extractField(r, "number")] = watchChange{before, after}
		}
	}
	return changes
}

// checkGuards sets the GuardHit of snap and removes the guards whose function has
// returned. republish says that the program did not run since the last stop, whose
// record stoppedLine then is. snap must have its frames.
func (s *gdbSession) checkGuards(snap *Snapshot, stoppedLine string, republish bool) {
	s.gatherMu.Lock()
	defer s.gatherMu.Unlock()
	if republish {
		if snap.RIP == s.guardHitRIP { // else the user moved it
			snap.GuardHit = s.lastGuardHit
		}
		return
	}
	defer func() { s.lastGuardHit, s.guardHitRIP = snap.GuardHit, snap.RIP }()
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	s.recordMu.Lock()
	backward := s.lastExecReverse
	s.recordMu.Unlock()
	changes := watchChanges(stoppedLine)

	s.bpMu.Lock()
	defer s.bpMu.Unlock()
	s.watchpoints = slices.DeleteFunc(s.watchpoints, func(w Watchpoint) bool {
		g := w.Spec.Guard
		if g == (StackGuard{}) {
			return false
		}
		frames := snap.Frames
		change, hit := changes[w.GDBNum]
		if hit {
			if backward { // GDB's old value is the one it saw first
				change.old, change.new = change.new, change.old
			}
			frames = s.framesWith(ctx, snap, g.Slot, change.old)
		}
		f, over := g.find(frames)
		if over || snap.RSP > g.ReturnSlot {
			if s.deleteWatchpoint(w.GDBNum) != nil {
				return false // the next stop tries again
			}
			snap.GuardsReleased = append(snap.GuardsReleased, g)
			return true
		}
		if hit && snap.GuardHit == nil {
			snap.GuardHit = s.guardHit(ctx, snap, g, f, change, backward)
		}
		return false
	})
}

// framesWith returns the call frames as they were with value in slot. What
// overwrote a return address can hide the very frame that it damaged.
func (s *gdbSession) framesWith(ctx context.Context, snap *Snapshot, slot, value uint64) []CallFrame {
	r := s.frameReader(ctx, snap)
	qword := r.qword
	r.qword = func(addr uint64) (uint64, bool) {
		if addr == slot {
			return value, true
		}
		return qword(addr)
	}
	frames, _ := unwindFrames(r, snap.RIP, snap.RSP, snap.RBP, s.frames.last)
	return frames
}

// guardHit describes a change of the slot that g guards. f is the frame of the
// guarded call, nil if it was not found. It returns nil when the code of f shows
// that the slot no longer holds the register saved there.
func (s *gdbSession) guardHit(ctx context.Context, snap *Snapshot, g StackGuard, f *CallFrame, change watchChange, backward bool) *GuardHit {
	insn := s.writerAt(ctx, snap, backward)
	unproven := f == nil
	if f != nil && g.Slot != g.ReturnSlot {
		at := f.RIP
		if at == snap.RIP && insn.Address != 0 {
			at = insn.Address // the write itself can end what the code says of the slot
		}
		p := s.frames.effects[g.Entry].Points[at] // rsp is unknown in the zero point too
		if !slices.ContainsFunc(p.Pushes, func(p slotPush) bool { return p.Saved && g.ReturnSlot+uint64(p.Off) == g.Slot }) {
			if p.RSPKnown {
				return nil
			}
			unproven = true
		}
	}
	return &GuardHit{
		Guard: g, Unproven: unproven, Insn: insn.Text, File: insn.File, Line: insn.Line,
		Old: change.old, New: change.new, OldText: s.syms.resolve(change.old),
	}
}

// writerAt returns the instruction whose write stopped the program, or the zero
// line when that is not certain. Going forward it has already run, so it ends at
// rip, except for a rep instruction with more to do, which rip is still at.
func (s *gdbSession) writerAt(ctx context.Context, snap *Snapshot, backward bool) DisasmLine {
	var here, before DisasmLine
	if i := slices.IndexFunc(snap.Disasm, func(l DisasmLine) bool { return l.Address == snap.RIP }); i >= 0 && canStore(snap.Disasm[i].Bytes) {
		here = snap.Disasm[i]
	}
	if backward {
		return here
	}
	// A label at rip hides the instruction before it from the window of the stop.
	lines := s.disasmQuery(ctx, "-a", snap.RIP-1, 0)
	i := slices.IndexFunc(lines, func(l DisasmLine) bool { return l.Address+uint64(len(l.Bytes)) == snap.RIP })
	if i < 0 {
		return DisasmLine{}
	}
	if canStore(lines[i].Bytes) {
		before = lines[i]
	}
	switch {
	case !isRepString(here.Bytes):
		return before
	case before.Address == 0:
		return here
	}
	return DisasmLine{} // either of the two
}

// canStore reports whether the instruction has a memory operand that it can
// write. It is false for one that decodeInsn refuses.
func canStore(code []byte) bool {
	inst, ok := decodeInsn(code)
	if !ok || !mayStore(inst.Op) {
		return false
	}
	_, first := inst.Args[0].(x86asm.Mem)
	_, second := inst.Args[1].(x86asm.Mem)
	return first || second && inst.Op == x86asm.XCHG
}
