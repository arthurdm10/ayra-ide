package debug

import (
	"context"
	"encoding/binary"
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

// GuardHit is one change of a guarded slot. Old is the value before it and New the
// one after it, whichever way the program runs.
type GuardHit struct {
	Guard StackGuard
	// Unproven is set when the call frames do not tell whether the guarded call is
	// still running, as in code without symbols. The function may have returned and
	// the slot may be in use for something else, so do not claim then that its
	// return address or saved register was overwritten.
	Unproven bool
	// Insn is the instruction that wrote, "" if not certain. It is empty when it
	// cannot have made all of the change from Old to New.
	Insn string
	File string // where Insn is; "" and 0 without it or without source
	Line int
	// Old is the slot as it was last seen, not always as it was just before Insn:
	// what the kernel wrote in between, as in a read, was not seen.
	Old uint64
	New uint64
	// FromLastStop is set when GDB did not report this change, as with a breakpoint
	// at the same instruction. Old, or New when going backward, is then the slot at
	// the last stop, and can belong to an earlier call of the function (a later one
	// going backward), so word it as "at the last stop".
	FromLastStop bool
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

// watchChange is a change that a watchpoint is there for.
type watchChange struct {
	old, new uint64
	unseen   bool // GDB did not report it, so one value is from the last stop
}

// watchChanges returns the changes that a stop record reports, by GDB number.
// One stop can report several watchpoints, each with fields of the same names.
func watchChanges(stoppedLine string) map[string]watchChange {
	changes := map[string]watchChange{}
	reports := strings.Split(stoppedLine, "wpt={")
	for _, r := range reports[1:] {
		before, err := strconv.ParseUint(extractField(r, "old"), 0, 64)
		after, err2 := strconv.ParseUint(extractField(r, "new"), 0, 64)
		if err == nil && err2 == nil {
			changes[extractField(r, "number")] = watchChange{old: before, new: after}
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
	s.bpMu.Lock()
	defer s.bpMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	s.recordMu.Lock()
	backward := s.lastExecReverse
	s.recordMu.Unlock()
	snap.Backward = backward
	if republish {
		if snap.RIP == s.guardHitRIP { // else the user moved it
			snap.GuardHit = s.lastGuardHit
		}
		for i := range s.watchpoints { // the user may have edited a slot
			s.lookAtGuard(ctx, &s.watchpoints[i])
		}
		return
	}
	defer func() { s.lastGuardHit, s.guardHitRIP = snap.GuardHit, snap.RIP }()
	changes := watchChanges(stoppedLine)
	over := map[int]bool{} // by ID
	for i := range s.watchpoints {
		w := &s.watchpoints[i]
		g := w.Spec.Guard
		if g == (StackGuard{}) {
			continue
		}
		frames := snap.Frames
		seen := w.seen
		fired := s.lookAtGuard(ctx, w)
		change, hit := changes[w.GDBNum]
		fired = fired || hit
		// A breakpoint at the same instruction can be all that the record names, and
		// in a recording all that GDB looked at. Going backward the instruction at rip
		// is then known to be the last one undone, so it can still prove the hit.
		if !hit && seen != w.seen && (fired || backward) {
			change, hit = watchChange{old: seen, new: w.seen, unseen: true}, true
		}
		if hit {
			if backward { // GDB's old value is the one it saw first
				change.old, change.new = change.new, change.old
			}
			frames = s.framesWith(ctx, snap, g.Slot, change.old)
		}
		f, returned := g.find(frames)
		switch {
		case returned || snap.RSP > g.ReturnSlot:
			if s.deleteWatchpoint(w.GDBNum) == nil { // else the next stop tries again
				snap.GuardsReleased = append(snap.GuardsReleased, g)
				over[w.ID] = true
			}
		case hit && snap.GuardHit == nil:
			snap.GuardHit = s.guardHit(ctx, snap, g, f, change, fired, backward)
		}
	}
	s.watchpoints = slices.DeleteFunc(s.watchpoints, func(w Watchpoint) bool { return over[w.ID] })
}

// lookAtGuard notes the value of the slot that w guards and how often GDB has
// stopped for w. It reports whether that was again since the last look: writes
// that the condition ignores, and those of the kernel, do not count. It does
// nothing for an ordinary watchpoint. Caller must hold s.bpMu.
func (s *gdbSession) lookAtGuard(ctx context.Context, w *Watchpoint) (fired bool) {
	if w.Spec.Guard == (StackGuard{}) {
		return false
	}
	if b, err := s.readMemory(ctx, fmt.Sprintf("0x%x", w.Spec.Guard.Slot), 8); err == nil && len(b) == 8 {
		w.seen = binary.LittleEndian.Uint64(b)
	}
	rec, err := s.conn.command(ctx, "-break-info "+w.GDBNum)
	if err != nil {
		return false
	}
	hits, _ := strconv.Atoi(extractField(rec.Line, "times"))
	fired = hits != w.hits && hits > 0 // a new run counts from 0 again
	w.hits = hits
	return fired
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
// that the slot no longer holds the register saved there, or when GDB did not count
// the change (fired) and the instruction at the stop does not explain it.
func (s *gdbSession) guardHit(ctx context.Context, snap *Snapshot, g StackGuard, f *CallFrame, change watchChange, fired, backward bool) *GuardHit {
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
	to, made := s.writtenBy(insn, backward)
	made = made && change.within(g.Slot, to)
	if !fired {
		// The store at rip may have left the slot as it was, and a later write that
		// nobody saw have changed it.
		value, known := s.storedValue(insn)
		if !made || known && holds(change.old, g.Slot, to, value) {
			return nil
		}
	}
	if !made || change.unseen && !s.madeStaleChange(insn, to, snap, g, f, change, backward) {
		insn = DisasmLine{}
	}
	return &GuardHit{
		Guard: g, Unproven: unproven, Insn: insn.Text, File: insn.File, Line: insn.Line,
		Old: change.old, New: change.new, OldText: s.syms.resolve(change.old), FromLastStop: change.unseen,
	}
}

// writtenBy returns the memory that insn stored to last. The registers are those
// of the stop, so going forward a string instruction has already moved on from it.
func (s *gdbSession) writtenBy(insn DisasmLine, backward bool) (to memAccess, ok bool) {
	inst, ok := decodeInsn(insn.Bytes)
	if !ok {
		return memAccess{}, false
	}
	accesses, ok := memAccesses(inst, insn.Address, s.prevRegs)
	if !ok || len(accesses) == 0 {
		return memAccess{}, false
	}
	to = accesses[len(accesses)-1] // what an instruction reads comes first
	switch inst.Op {
	case x86asm.MOVSB, x86asm.MOVSW, x86asm.MOVSD, x86asm.MOVSQ, x86asm.STOSB, x86asm.STOSW, x86asm.STOSD, x86asm.STOSQ:
		const directionFlag = 1 << 10
		switch {
		case backward:
		case s.prevRegs["eflags"]&directionFlag != 0:
			to.addr += uint64(to.size)
		default:
			to.addr -= uint64(to.size)
		}
	}
	return to, true
}

// within reports whether every byte of slot that c alters lies in to.
func (c watchChange) within(slot uint64, to memAccess) bool {
	for i := range uint64(8) {
		if byte(c.old>>(8*i)) != byte(c.new>>(8*i)) && slot+i-to.addr >= uint64(to.size) {
			return false
		}
	}
	return true
}

// madeStaleChange reports whether insn, which stored to the memory to, certainly
// made all of a change of which one value is from the last stop. By chance the
// bytes that something else wrote since can be the same as they were then.
func (s *gdbSession) madeStaleChange(insn DisasmLine, to memAccess, snap *Snapshot, g StackGuard, f *CallFrame, change watchChange, backward bool) bool {
	if !backward {
		return to.addr <= g.Slot && g.Slot+8 <= to.addr+uint64(to.size) ||
			f != nil && f.RIP == snap.RIP && s.onlySeenWrites(g)
	}
	// The registers are those from before insn, so they tell what it stored.
	value, ok := s.storedValue(insn)
	return ok && holds(change.new, g.Slot, to, value)
}

// holds reports whether content, the eight bytes at slot, has in it what a store
// of value to the memory to leaves there.
func holds(content, slot uint64, to memAccess, value uint64) bool {
	for i := range uint64(8) {
		if at := slot + i - to.addr; at < uint64(to.size) && byte(value>>(8*at)) != byte(content>>(8*i)) {
			return false
		}
	}
	return true
}

// storedValue returns what a mov of a register or a constant, or a stos, is about
// to store.
func (s *gdbSession) storedValue(insn DisasmLine) (uint64, bool) {
	inst, _ := decodeInsn(insn.Bytes)
	switch inst.Op {
	case x86asm.STOSB, x86asm.STOSW, x86asm.STOSD, x86asm.STOSQ:
		return s.prevRegs["rax"], true
	case x86asm.MOV:
		switch src := inst.Args[1].(type) {
		case x86asm.Imm:
			return uint64(src), true
		case x86asm.Reg:
			full, ok := reg64(src)
			value := s.prevRegs[strings.ToLower(full.String())]
			if src >= x86asm.AH && src <= x86asm.BH {
				value >>= 8
			}
			return value, ok
		}
	}
	return 0, false
}

// onlySeenWrites reports whether GDB sees every write that the guarded function
// can make to its slot: all its code was followed, it has no system call, calls
// nothing that could have one, and does not store while rsp is where the condition
// ignores it.
func (s *gdbSession) onlySeenWrites(g StackGuard) bool {
	eff := s.frames.effects[g.Entry]
	if eff.Indirect || len(eff.Points) == 0 {
		return false
	}
	off := int64(g.Slot - g.ReturnSlot)
	for addr, p := range eff.Points {
		code := s.frames.insns[addr].Bytes
		inst, ok := decodeInsn(code)
		switch inst.Op {
		case x86asm.SYSCALL, x86asm.SYSENTER, x86asm.INT, x86asm.CALL, x86asm.LCALL:
			return false
		case x86asm.PUSH: // the push that saves a register is what fills its slot
			if !p.RSPKnown || p.RSP > 0 {
				return false
			}
		case x86asm.RET:
			if !p.RSPKnown || p.RSP != 0 { // a jump to what was pushed
				return false
			}
		}
		// The walk gives up on a jump that goes far, without a word.
		to, _ := successors(inst, addr+uint64(len(code)))
		if slices.ContainsFunc(to, func(a uint64) bool { _, seen := eff.Points[a]; return !seen }) {
			return false
		}
		if (!ok || canStore(code)) && (!p.RSPKnown || p.RSP >= off) {
			return false
		}
	}
	return true
}

// writerAt returns the only instruction that can have stored to memory just before
// the stop, or the zero line when there is none or more than one. Going forward it
// has already run, so it ends at rip, except for a rep instruction with more to
// do, which rip is still at. Going backward it is the one at rip. Whether it wrote
// to the slot is for guardHit to say.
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
	if !isRepString(here.Bytes) {
		return before
	}
	if _, known := decodeInsn(lines[i].Bytes); known && before.Address == 0 {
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
