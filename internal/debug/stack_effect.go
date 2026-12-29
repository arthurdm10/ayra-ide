package debug

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/arch/x86/x86asm"
)

// The walk of one function stays this close to its entry, on either side, and
// visits at most this many instructions.
const (
	stackWalkBytes = 16 << 10
	stackWalkInsns = 4096
)

// calleeSavedName matches a callee-saved register, at any width, in the text of
// an instruction of either syntax.
var calleeSavedName = regexp.MustCompile(`(?i)\b([re]?bx|bl|bh|[re]?bp|bpl|r1[2-5][dwbl]?)\b`)

// memOperand matches the address of a memory operand, in Intel or AT&T syntax.
var memOperand = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)`)

// frameAddr matches an address that is rsp or rbp plus a constant, as written
// between the brackets in Intel syntax or at the end of an AT&T operand.
var (
	intelFrameAddr = regexp.MustCompile(`\[(rsp|rbp)([+-](?:0x[0-9a-f]+|\d+))?\]`)
	attFrameAddr   = regexp.MustCompile(`([+-]?(?:0x[0-9a-f]+|\d+))?\(%(rsp|rbp)\)$`)
	// attVectorStore finds the vector register that an AT&T store writes to memory.
	attVectorStore = regexp.MustCompile(`%([xyz])mm\d+,[^,]*$`)
	evexSuffix     = regexp.MustCompile(`(\{[^}]*\}\s*)+$`)
)

// slotPush is a register push still on the stack. Off is relative to rsp at entry
// (the return address is at 0, the first push at -8).
type slotPush struct {
	Off   int64
	Reg   string // "rbx"
	Saved bool   // callee-saved, unwritten before the push, restored from Off
}

// stackPoint is the stack before one instruction runs. A value that is not the
// same on every path to it is unknown and left at zero.
type stackPoint struct {
	RSP, RBP           int64 // distance from rsp at entry
	RSPKnown, RBPKnown bool
	Pushes             []slotPush // sorted by Off, highest first
}

// stackEffect is how one function moves rsp and rbp.
type stackEffect struct {
	Entry  uint64
	Points map[uint64]stackPoint // by instruction address; unreached ones are absent
	// Indirect is set when an indirect jump was met, when the byte or
	// instruction limit stopped the walk, or when an instruction on a path was
	// not there to read, except right after a syscall, which may be the exit
	// that ends the code. A path that was not followed could
	// still change any point, so callers must then trust only the return address.
	Indirect bool
}

// stackState is a stackPoint during the walk, where a push's Saved only says that
// its register still had the caller's value when it was pushed.
type stackState struct {
	stackPoint
	written uint16 // registers that may differ from their value at entry; bit 0 is rax
}

// join keeps what both paths agree on. It only ever forgets, which is what ends
// the walk of a loop.
func (s stackState) join(o stackState) stackState {
	if !o.RSPKnown || s.RSP != o.RSP {
		s.RSP, s.RSPKnown = 0, false
	}
	if !o.RBPKnown || s.RBP != o.RBP {
		s.RBP, s.RBPKnown = 0, false
	}
	var pushes []slotPush
	for _, p := range s.Pushes {
		if i := slices.IndexFunc(o.Pushes, func(q slotPush) bool { return q.Off == p.Off && q.Reg == p.Reg }); i >= 0 {
			p.Saved = p.Saved && o.Pushes[i].Saved
			pushes = append(pushes, p)
		}
	}
	s.Pushes = pushes
	s.written |= o.written
	return s
}

func (s stackState) equal(o stackState) bool {
	return s.RSP == o.RSP && s.RSPKnown == o.RSPKnown && s.RBP == o.RBP && s.RBPKnown == o.RBPKnown &&
		s.written == o.written && slices.Equal(s.Pushes, o.Pushes)
}

// setRSP moves rsp to v and drops the pushes left below it. When v is unknown
// nothing says which pushes are still there, so all are dropped.
func (s *stackState) setRSP(v int64, known bool) {
	if !known {
		s.RSP, s.RSPKnown, s.Pushes = 0, false, nil
		return
	}
	s.RSP, s.RSPKnown = v, true
	s.Pushes = slices.DeleteFunc(slices.Clone(s.Pushes), func(p slotPush) bool { return p.Off < v })
}

// move adds delta to rsp. An unknown rsp that only goes down keeps every push.
func (s *stackState) move(delta int64) {
	switch {
	case s.RSPKnown:
		s.setRSP(s.RSP+delta, true)
	case delta > 0:
		s.Pushes = nil
	}
}

func (s *stackState) setRBP(v int64, known bool) {
	if !known {
		v = 0
	}
	s.RBP, s.RBPKnown = v, known
}

// depth returns where rsp or rbp is.
func (s *stackState) depth(r x86asm.Arg) (int64, bool) {
	switch r {
	case x86asm.RSP:
		return s.RSP, s.RSPKnown
	case x86asm.RBP:
		return s.RBP, s.RBPKnown
	}
	return 0, false
}

// store drops the pushes that a write of n bytes at base+disp overlaps; n is 0
// when the size is not known, and the write may then reach any distance up.
// Only rsp and rbp are followed: a store through another pointer is not tracked.
func (s *stackState) store(base x86asm.Reg, disp, n int64) {
	v, known := s.depth(base)
	if !known {
		return
	}
	a := v + disp
	s.Pushes = slices.DeleteFunc(slices.Clone(s.Pushes), func(p slotPush) bool {
		return a < p.Off+8 && (n == 0 || p.Off < a+n)
	})
}

// stores applies the memory that a decoded instruction writes. An operand with
// an index is not tracked, and one that is only maybe written counts.
func (s *stackState) stores(inst x86asm.Inst) {
	switch inst.Op {
	case x86asm.CMP, x86asm.TEST, x86asm.BT, x86asm.PUSH, x86asm.CALL, x86asm.JMP, x86asm.NOP,
		x86asm.MUL, x86asm.IMUL, x86asm.DIV, x86asm.IDIV:
		return
	}
	for i, arg := range inst.Args {
		mem, ok := arg.(x86asm.Mem)
		if !ok || i > 0 && inst.Op != x86asm.XCHG || mem.Index != 0 || mem.Segment == x86asm.FS || mem.Segment == x86asm.GS {
			continue
		}
		n := int64(inst.MemBytes)
		switch inst.Op {
		case x86asm.BTS, x86asm.BTR, x86asm.BTC:
			// A bit number in a register reaches beyond the operand, either way.
			if _, isReg := inst.Args[1].(x86asm.Reg); isReg {
				if _, known := s.depth(mem.Base); known {
					s.Pushes = nil
				}
				continue
			}
		}
		s.store(mem.Base, int64(int32(mem.Disp)), n)
	}
}

// refusedStore applies the memory write of an instruction that was not decoded,
// as far as its text shows one: the first operand in Intel syntax, the last in
// AT&T syntax.
func (s *stackState) refusedStore(text string) {
	text, _, _ = strings.Cut(strings.ToLower(text), "#")
	text = strings.TrimSpace(evexSuffix.ReplaceAllString(strings.TrimSpace(text), ""))
	mnemonic, _, _ := strings.Cut(text, " ")
	var reg, disp string
	// A scalar store has a known size; of the others Intel syntax names it.
	n := map[string]int64{"vmovss": 4, "vmovd": 4, "vmovsd": 8, "vmovq": 8}[mnemonic]
	if strings.Contains(text, "%") {
		m := attFrameAddr.FindStringSubmatch(text)
		if m == nil {
			return
		}
		disp, reg = m[1], m[2]
		if v := attVectorStore.FindStringSubmatch(text); v != nil && n == 0 {
			// The store may be narrower than the register, never wider.
			n = map[string]int64{"x": 16, "y": 32, "z": 64}[v[1]]
		}
	} else {
		dst, _, _ := strings.Cut(text, ",")
		m := intelFrameAddr.FindStringSubmatch(dst)
		if m == nil {
			return
		}
		reg, disp = m[1], m[2]
		for i, size := range []string{" byte ", " word ", " dword ", " qword ", " xmmword ", " ymmword ", " zmmword "} {
			if strings.Contains(dst, size) {
				n = 1 << i
			}
		}
	}
	base := x86asm.RSP
	if reg == "rbp" {
		base = x86asm.RBP
	}
	d, _ := strconv.ParseInt(disp, 0, 64) // no displacement parses as 0
	s.store(base, d, n)
}

// write records that r, or a part of it, takes a value the walk does not follow.
func (s *stackState) write(r x86asm.Reg) {
	full, ok := reg64(r)
	if !ok {
		return
	}
	s.written |= 1 << (full - x86asm.RAX)
	switch full {
	case x86asm.RSP:
		s.setRSP(0, false)
	case x86asm.RBP:
		s.setRBP(0, false)
	}
}

// reg64 returns the 64-bit register that holds the general-purpose register r.
func reg64(r x86asm.Reg) (x86asm.Reg, bool) {
	switch {
	case r >= x86asm.AL && r <= x86asm.BL:
		return r - x86asm.AL + x86asm.RAX, true
	case r >= x86asm.AH && r <= x86asm.BH:
		return r - x86asm.AH + x86asm.RAX, true
	case r >= x86asm.SPB && r <= x86asm.R15B:
		return r - x86asm.SPB + x86asm.RSP, true
	case r >= x86asm.AX && r <= x86asm.R15W:
		return r - x86asm.AX + x86asm.RAX, true
	case r >= x86asm.EAX && r <= x86asm.R15L:
		return r - x86asm.EAX + x86asm.RAX, true
	case r >= x86asm.RAX && r <= x86asm.R15:
		return r, true
	}
	return 0, false
}

// frameValue returns what inst puts in rsp or rbp when it follows from one of
// the two.
func (s *stackState) frameValue(inst x86asm.Inst) (int64, bool) {
	switch src := inst.Args[1].(type) {
	case x86asm.Reg:
		if inst.Op == x86asm.MOV {
			return s.depth(src)
		}
	case x86asm.Mem:
		if inst.Op == x86asm.LEA && src.Index == 0 {
			v, ok := s.depth(src.Base)
			return v + int64(int32(src.Disp)), ok // x86asm leaves a 32-bit displacement unsigned
		}
	case x86asm.Imm:
		v, ok := s.depth(inst.Args[0])
		switch inst.Op {
		case x86asm.ADD:
			return v + int64(src), ok
		case x86asm.SUB:
			return v - int64(src), ok
		}
	}
	return 0, false
}

// savedSlot is a register that some path restores from an offset.
type savedSlot struct {
	off int64
	reg string
}

// pop accounts for r being loaded from the slot at off. Loading a register from
// its own push gives it the caller's value back.
func (s *stackState) pop(r x86asm.Reg, off int64, known bool, restored map[savedSlot]bool) {
	name := strings.ToLower(r.String())
	if known && slices.ContainsFunc(s.Pushes, func(p slotPush) bool { return p.Off == off && p.Reg == name && p.Saved }) {
		restored[savedSlot{off, name}] = true
		s.written &^= 1 << (r - x86asm.RAX)
		if r == x86asm.RBP {
			s.setRBP(0, false)
		}
		return
	}
	s.write(r)
}

// push moves rsp down by size for a push of r, and records the slot when it
// holds the whole register.
func (s *stackState) push(r x86asm.Reg, size int64) {
	s.move(-size)
	if full, ok := reg64(r); !ok || full != r || !s.RSPKnown {
		return
	}
	name := strings.ToLower(r.String())
	s.Pushes = append(slices.Clip(s.Pushes), slotPush{
		Off: s.RSP, Reg: name,
		Saved: slices.Contains(calleeSaved[:], name) && s.written&(1<<(r-x86asm.RAX)) == 0,
	})
}

// step applies one instruction. A call elsewhere is taken to return with rsp, rbp and the
// callee-saved registers unchanged.
func (s *stackState) step(inst x86asm.Inst, restored map[savedSlot]bool) {
	size := int64(8)
	if inst.DataSize == 16 {
		size = 2
	}
	dst, isReg := inst.Args[0].(x86asm.Reg)
	if inst.Op != x86asm.POP { // pop addresses memory with rsp already moved
		s.stores(inst)
	}
	switch inst.Op {
	case x86asm.PUSH, x86asm.PUSHF, x86asm.PUSHFQ:
		s.push(dst, size) // dst is 0, no register, when the operand is not one
	case x86asm.POP, x86asm.POPF, x86asm.POPFQ:
		if full, ok := reg64(dst); isReg && ok && full == dst {
			// The load comes first: moving rsp drops the push.
			s.pop(dst, s.RSP, s.RSPKnown, restored)
			if dst == x86asm.RSP {
				return
			}
		} else if isReg {
			s.write(dst)
		}
		s.move(size)
		if !isReg {
			s.stores(inst)
		}
	case x86asm.LEAVE:
		s.setRSP(s.RBP, s.RBPKnown)
		s.pop(x86asm.RBP, s.RBP, s.RBPKnown, restored)
		s.move(size)
	case x86asm.ENTER:
		frame, fok := inst.Args[0].(x86asm.Imm)
		level, lok := inst.Args[1].(x86asm.Imm)
		if !fok || !lok || level != 0 || size != 8 {
			s.write(x86asm.RSP)
			s.write(x86asm.RBP)
			return
		}
		s.push(x86asm.RBP, size)
		s.setRBP(s.RSP, s.RSPKnown)
		s.written |= 1 << (x86asm.RBP - x86asm.RAX)
		s.move(-int64(uint16(frame)))
	case x86asm.CPUID:
		s.write(x86asm.RBX)
	case x86asm.CALL:
		// A call to the next instruction, to read rip, leaves its address there.
		if rel, ok := inst.Args[0].(x86asm.Rel); ok && rel == 0 {
			s.move(-8)
		}
	case x86asm.CMP, x86asm.TEST, x86asm.BT, x86asm.JMP: // read their operands
	default:
		if inst.Op == x86asm.XCHG || inst.Op == x86asm.XADD {
			if src, ok := inst.Args[1].(x86asm.Reg); ok {
				s.write(src)
			}
		}
		if !isReg {
			return
		}
		if dst != x86asm.RSP && dst != x86asm.RBP {
			s.write(dst)
			return
		}
		v, known := s.frameValue(inst)
		imm, isImm := inst.Args[1].(x86asm.Imm)
		s.written |= 1 << (dst - x86asm.RAX)
		switch {
		case dst == x86asm.RBP:
			s.setRBP(v, known)
		case known:
			s.setRSP(v, true)
		case isImm && inst.Op == x86asm.ADD:
			s.move(int64(imm))
		case isImm && inst.Op == x86asm.SUB:
			s.move(-int64(imm))
		case isImm && inst.Op == x86asm.AND && imm < 0: // aligning only goes down
			s.RSP, s.RSPKnown = 0, false
		default:
			s.setRSP(0, false)
		}
	}
}

// refused accounts for an instruction that was not decoded. What it writes is
// unknown, so every callee-saved register its text names counts as written. One
// that is only part of a memory address is read, not written. rsp and the pushes
// are taken to stay as they are.
func (s *stackState) refused(text string) {
	for _, name := range calleeSavedName.FindAllString(memOperand.ReplaceAllString(text, " "), -1) {
		var r x86asm.Reg
		switch name = strings.ToLower(name); {
		case strings.Contains(name, "bp"):
			r = x86asm.RBP
			s.setRBP(0, false)
		case name[0] == 'r' && name[1] == '1':
			r = x86asm.R12 + x86asm.Reg(name[2]-'2')
		default:
			r = x86asm.RBX
		}
		s.written |= 1 << (r - x86asm.RAX)
	}
}

// successors returns where control can go after inst, which ends at next. It
// reports an indirect jump, whose targets cannot be told.
func successors(inst x86asm.Inst, next uint64) (to []uint64, indirect bool) {
	switch inst.Op {
	case x86asm.RET, x86asm.LRET, x86asm.IRET, x86asm.IRETD, x86asm.IRETQ, x86asm.UD1, x86asm.UD2, x86asm.HLT:
		return nil, false
	}
	if rel, ok := inst.Args[0].(x86asm.Rel); ok && inst.Op != x86asm.CALL {
		target := next + uint64(int64(rel))
		if inst.Op == x86asm.JMP {
			return []uint64{target}, false
		}
		return []uint64{next, target}, false
	}
	if inst.Op == x86asm.JMP || inst.Op == x86asm.LJMP {
		return nil, true
	}
	return []uint64{next}, false
}

// analyzeStack follows every path of the function at entry, taking its
// instructions from insnAt, and says where the stack is before each one.
func analyzeStack(entry uint64, insnAt func(uint64) (DisasmLine, bool)) stackEffect {
	eff := stackEffect{Entry: entry, Points: map[uint64]stackPoint{}}
	states := map[uint64]stackState{}
	restored := map[savedSlot]bool{}
	var work []uint64
	// reach brings s to addr. A jump that leaves the window only ends its path;
	// running or counting out of it means the walk was cut short.
	reach := func(addr uint64, s stackState, jumped bool) {
		if old, seen := states[addr]; seen {
			if s = old.join(s); s.equal(old) {
				return
			}
		} else {
			if d := int64(addr - entry); d < -stackWalkBytes || d >= stackWalkBytes {
				eff.Indirect = eff.Indirect || !jumped
				return
			}
			if line, ok := insnAt(addr); !ok || len(line.Bytes) == 0 {
				eff.Indirect = true
				return
			}
			if len(states) == stackWalkInsns {
				eff.Indirect = true
				return
			}
		}
		states[addr] = s
		work = append(work, addr)
	}
	reach(entry, stackState{stackPoint: stackPoint{RSPKnown: true}}, false)
	for len(work) > 0 {
		addr := work[len(work)-1]
		work = work[:len(work)-1]
		s := states[addr]
		line, _ := insnAt(addr)
		next := addr + uint64(len(line.Bytes))
		inst, ok := decodeInsn(line.Bytes)
		if !ok {
			s.refused(line.Text)
			s.refusedStore(line.Text)
			reach(next, s, false)
			continue
		}
		s.step(inst, restored)
		if inst.Op == x86asm.SYSCALL {
			if line, ok := insnAt(next); !ok || len(line.Bytes) == 0 {
				continue
			}
		}
		to, indirect := successors(inst, next)
		eff.Indirect = eff.Indirect || indirect
		for _, a := range to {
			reach(a, s, a != next)
		}
	}
	for addr, s := range states {
		s.Pushes = slices.Clone(s.Pushes)
		for i, p := range s.Pushes {
			s.Pushes[i].Saved = p.Saved && restored[savedSlot{p.Off, p.Reg}]
		}
		eff.Points[addr] = s.stackPoint
	}
	return eff
}
