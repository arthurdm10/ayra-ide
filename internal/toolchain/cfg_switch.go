package toolchain

import (
	"debug/elf"
	"encoding/binary"
	"math"
	"slices"
	"strings"

	"golang.org/x/arch/x86/x86asm"
)

// A switch table is read only when it has a shape compilers give one and
// everything about it checks out: a wrong edge is worse than none.
const (
	maxSwitchCases = 4096
	// switchScan bounds the instructions followed back from the jump.
	switchScan = 48
)

// swKind says what a value on the way to a table jump is.
type swKind uint8

const (
	swNumber   swKind = iota
	swEntry           // a register's contents where the followed code starts
	swTable           // address of a table
	swScaled          // number times 4
	swOffset32        // a 4-byte entry of a table of offsets, not sign-extended
	swOffset          // the same, sign-extended
	swTarget          // the address an entry stands for
)

// swValue is one value the code before a table jump computes. A register or
// memory operand that receives a copy holds the same value, so a check of one
// also bounds the others.
type swValue struct {
	kind  swKind
	max   uint64 // the largest it can be, for a number
	since int    // position in the path of the check that set max, or -1
	reg   int    // for swEntry
	table uint64
	index int // the number that selected the entry
	size  int // of an entry in bytes
}

// swSlot is a memory operand, named by the values of its registers.
type swSlot struct {
	base, index int
	scale       uint8
	disp        int64
	bits        int
}

// swMask is a number cut to some of its bits.
type swMask struct {
	of   int
	mask uint64
}

// swStep is an instruction on the only way to a table jump.
type swStep struct {
	insn  int
	taken bool // the way follows the jump rather than the next instruction
}

// swEval follows values along that way.
type swEval struct {
	b      *cfgBuilder
	path   []swStep
	at     int // position in path
	values []swValue
	regs   [16]int
	slots  map[swSlot]int
	masks  map[swMask]int
	// The flags are those of comparing number cmp with bound, unless cmp is -1.
	cmp   int
	bound uint64
}

// gpr returns the number of the general register r is part of, and r's width.
func gpr(r x86asm.Arg) (int, int, bool) {
	reg, ok := r.(x86asm.Reg)
	switch {
	case !ok:
		return 0, 0, false
	case reg >= x86asm.AL && reg <= x86asm.BL:
		return int(reg - x86asm.AL), 8, true
	case reg >= x86asm.AH && reg <= x86asm.BH:
		return int(reg - x86asm.AH), 8, true
	case reg >= x86asm.SPB && reg <= x86asm.DIB:
		return int(reg-x86asm.SPB) + 4, 8, true
	case reg >= x86asm.R8B && reg <= x86asm.R15B:
		return int(reg-x86asm.R8B) + 8, 8, true
	case reg >= x86asm.AX && reg <= x86asm.R15W:
		return int(reg - x86asm.AX), 16, true
	case reg >= x86asm.EAX && reg <= x86asm.R15L:
		return int(reg - x86asm.EAX), 32, true
	case reg >= x86asm.RAX && reg <= x86asm.R15:
		return int(reg - x86asm.RAX), 64, true
	}
	return 0, 0, false
}

// switchTargets returns the instructions the indirect jump at i can go to, when
// it is a switch: a jump through a table of addresses, or of 4-byte offsets from
// the table, whose index is checked first. It returns nil for any other jump, and when a case is not an instruction of the jump's own
// function.
func (b *cfgBuilder) switchTargets(i int) []int {
	to, ok := b.switches[i]
	if !ok {
		to = b.readSwitch(i)
		b.switches[i] = to
	}
	return to
}

// writesFirst reports the operations that write no general register but their
// first operand (or the stack pointer), and no memory but that operand.
func writesFirst(op x86asm.Op) bool {
	switch op {
	case x86asm.ADD, x86asm.SUB, x86asm.XOR, x86asm.AND, x86asm.OR, x86asm.SHL, x86asm.SHR, x86asm.SAR,
		x86asm.NEG, x86asm.NOT, x86asm.INC, x86asm.DEC, x86asm.CMP, x86asm.TEST, x86asm.BT, x86asm.CDQE:
		return true
	}
	return keepsFlags(op)
}

// keepsFlags reports those of them that leave the flags alone.
func keepsFlags(op x86asm.Op) bool {
	switch op {
	case x86asm.MOV, x86asm.MOVZX, x86asm.MOVSX, x86asm.MOVSXD, x86asm.LEA, x86asm.PUSH, x86asm.NOP, x86asm.CDQE,
		x86asm.MOVD, x86asm.MOVQ, x86asm.MOVAPS, x86asm.MOVUPS, x86asm.MOVDQA, x86asm.MOVDQU, x86asm.PXOR, x86asm.XORPS:
		return true
	}
	return false
}

// comesFrom returns the instructions that lead to instruction i: the one before
// it, unless control does not fall through that, and the jumps to it. It is false
// when i is a function start or referred to in another way than by jumps.
func (b *cfgBuilder) comesFrom(i int) ([]swStep, bool) {
	in := &b.d.Insns[i]
	if b.isStart(i) {
		return nil, false
	}
	// A relocated jump, as from the function's cold part, is not in the
	// references.
	if b.info.Type == "REL" {
		if r := b.relocated(in.Section); r.anywhere || slices.Contains(r.targets, i) {
			return nil, false
		}
	}
	var from []swStep
	if i > 0 {
		p := &b.d.Insns[i-1]
		kind, inst := classify(p, b.mode)
		ends := kind == flowJump || kind == flowReturn || kind == flowStop ||
			kind == flowCall && slices.Contains(noReturn, b.calleeName(p, inst))
		if p.Section == in.Section && p.Addr+uint64(p.Size) == in.Addr && !ends {
			from = append(from, swStep{insn: i - 1})
		}
	}
	for _, x := range b.d.XrefsTo(in.Addr, in.Section) {
		if x.Kind != XrefJump {
			return nil, false
		}
		from = append(from, swStep{x.From, true})
	}
	return from, true
}

// pathTo returns the instructions every way to jmp runs through last, in order.
// It starts after the first one whose effect swEval does not follow.
func (b *cfgBuilder) pathTo(jmp int) []swStep {
	path := []swStep{{insn: jmp}}
	for len(path) < switchScan {
		from, ok := b.comesFrom(path[len(path)-1].insn)
		if !ok || len(from) != 1 {
			break
		}
		kind, inst := classify(&b.d.Insns[from[0].insn], b.mode)
		if kind != flowBranch && kind != flowJump && !writesFirst(inst.Op) {
			break
		}
		path = append(path, from[0])
	}
	slices.Reverse(path)
	return path
}

func (b *cfgBuilder) readSwitch(jmp int) []int {
	if b.info.Type == "REL" && b.mode != 64 {
		return nil
	}
	fn, ok := b.funcRange(jmp)
	if !ok {
		return nil
	}
	e := &swEval{b: b, path: b.pathTo(jmp), slots: map[swSlot]int{}, masks: map[swMask]int{}, cmp: -1}
	for r := range e.regs {
		e.regs[r] = e.add(swValue{kind: swEntry, max: math.MaxUint32, since: -1, reg: r})
	}
	for ; e.at < len(e.path)-1; e.at++ {
		e.step()
	}
	inst, _ := decode(&b.d.Insns[jmp], b.mode)
	var target swValue
	switch dst := inst.Args[0].(type) {
	case x86asm.Reg:
		f, w, ok := gpr(dst)
		if !ok || w != b.mode {
			return nil
		}
		target = e.values[e.regs[f]]
	case x86asm.Mem:
		target = e.entry(dst)
	}
	if target.kind != swTarget {
		return nil
	}
	index := e.values[target.index]
	// A mask or a narrow type is no proof of the table's length: with a default
	// that cannot happen, compilers leave out the check and the unused entries.
	if index.since < 0 || index.max >= maxSwitchCases {
		return nil
	}
	return b.cases(jmp, fn, e.path[index.since+1:], target.table, int(index.max)+1, target.size)
}

func (e *swEval) add(v swValue) int {
	e.values = append(e.values, v)
	return len(e.values) - 1
}

// number adds a number that no check has bounded yet.
func (e *swEval) number(limit uint64) int { return e.add(swValue{max: limit, since: -1}) }

// masked returns number n cut to the bits of mask.
func (e *swEval) masked(n int, mask uint64) int {
	if mask&(mask+1) == 0 && e.values[n].max <= mask {
		return n
	}
	key := swMask{n, mask}
	m, ok := e.masks[key]
	if !ok {
		m = e.number(mask)
		e.masks[key] = m
	}
	return m
}

// limit notes that number n is at most limit from here on.
func (e *swEval) limit(n int, limit uint64) {
	if v := &e.values[n]; limit <= v.max {
		v.max, v.since = limit, e.at
	}
}

// lowBits is the mask of a register or memory operand of that width. A 64-bit
// one is trusted to hold no more than 32 bits, as compilers ensure for the index
// of a 32-bit check.
func lowBits(width int) uint64 { return 1<<min(width, 32) - 1 }

func (e *swEval) slot(m x86asm.Mem, bits int) (swSlot, bool) {
	s := swSlot{base: -1, index: -1, scale: m.Scale, disp: m.Disp, bits: bits}
	// A relocation leaves the displacement unknown: two such operands may differ.
	if m.Segment != 0 || e.b.dispRelocated(e.insn(), m) {
		return s, false
	}
	for reg, to := range map[x86asm.Reg]*int{m.Base: &s.base, m.Index: &s.index} {
		if reg == 0 {
			continue
		}
		r, w, ok := gpr(reg)
		if !ok || w != e.b.mode {
			return s, false // relative to rip, or an address of another width
		}
		*to = e.regs[r]
	}
	return s, true
}

// insn is the instruction at e.at.
func (e *swEval) insn() int { return e.path[e.at].insn }

// read returns the value of operand a and its width. The value of a part of a
// register or of a new memory operand is a number.
func (e *swEval) read(a x86asm.Arg, memBits int) (int, int) {
	if r, w, ok := gpr(a); ok {
		if reg := a.(x86asm.Reg); reg >= x86asm.AH && reg <= x86asm.BH {
			return e.number(lowBits(8)), 8
		}
		if n := e.regs[r]; w == e.b.mode || e.values[n].kind == swOffset32 && w == 32 {
			return n, w
		} else {
			return e.masked(n, lowBits(w)), w
		}
	}
	if m, ok := a.(x86asm.Mem); ok && memBits > 0 {
		s, ok := e.slot(m, memBits)
		if !ok {
			return e.number(lowBits(memBits)), memBits
		}
		n, ok := e.slots[s]
		if !ok {
			n = e.number(lowBits(memBits))
			e.slots[s] = n
		}
		return n, memBits
	}
	return e.number(math.MaxUint32), 64
}

// store forgets what the memory that m may overlap held.
func (e *swEval) store(m x86asm.Mem, bits int) {
	to, ok := e.slot(m, bits)
	for s := range e.slots {
		apart := ok && bits > 0 && s.base == to.base && s.index < 0 && to.index < 0 &&
			(s.disp+int64(s.bits/8) <= to.disp || to.disp+int64(bits/8) <= s.disp)
		if !apart {
			delete(e.slots, s)
		}
	}
}

// entry returns what is read from memory operand m when that is an address in a
// table: "[index*8+table]", or index*4 in 32-bit code.
func (e *swEval) entry(m x86asm.Mem) swValue {
	size := e.b.mode / 8
	r, w, ok := gpr(m.Index)
	// Absolute entries are only final in a program linked at its address.
	unknown := swValue{max: math.MaxUint32, since: -1}
	if !ok || w != e.b.mode || m.Base != 0 || m.Segment != 0 || int(m.Scale) != size {
		return unknown
	}
	table := uint64(m.Disp) & (1<<(e.b.mode-1)<<1 - 1)
	switch e.b.info.Type {
	case "EXEC":
	case "REL":
		if table, ok = e.b.ref(e.insn()); !ok {
			return unknown
		}
	default:
		return unknown
	}
	return swValue{kind: swTarget, table: table, index: e.regs[r], size: size}
}

// tableOf returns the address of the table value n is, looking for where a
// register was set when that was before the path.
func (e *swEval) tableOf(n int) (uint64, bool) {
	v := &e.values[n]
	if v.kind == swEntry {
		if table, ok := e.b.heldTable(e.path[0].insn, v.reg); ok {
			v.kind, v.table = swTable, table
		}
	}
	return v.table, v.kind == swTable
}

// offset returns what is read from m when that is a 4-byte offset in a table:
// "[table+index*4]", or the sum of the two in registers.
func (e *swEval) offset(m x86asm.Mem, kind swKind) (swValue, bool) {
	base, w, ok := gpr(m.Base)
	index, iw, okIndex := gpr(m.Index)
	if !ok || !okIndex || w != 64 || iw != 64 || m.Disp != 0 || m.Segment != 0 || e.b.dispRelocated(e.insn(), m) {
		return swValue{}, false
	}
	b, i := e.regs[base], e.regs[index]
	if m.Scale == 1 {
		if e.values[i].kind != swScaled {
			b, i = i, b
		}
		if e.values[i].kind != swScaled {
			return swValue{}, false
		}
		i = e.values[i].index
	} else if m.Scale != 4 {
		return swValue{}, false
	}
	table, ok := e.tableOf(b)
	return swValue{kind: kind, table: table, index: i, size: 4}, ok
}

// step applies the instruction at e.at.
func (e *swEval) step() {
	in := &e.b.d.Insns[e.insn()]
	kind, inst := classify(in, e.b.mode)
	if kind == flowBranch || kind == flowJump {
		e.branch(inst.Op, e.path[e.at].taken)
		return
	}
	dst, src := inst.Args[0], inst.Args[1]
	memBits := inst.MemBytes * 8
	imm, isImm := src.(x86asm.Imm)
	mem, isMem := src.(x86asm.Mem)
	r, w, isReg := gpr(dst)

	cmp := -1
	// A relocated immediate is a placeholder, and no bound.
	if isImm && (inst.Op == x86asm.CMP || inst.Op == x86asm.SUB) && len(e.b.patches(e.insn())) == 0 {
		n, width := e.read(dst, memBits)
		cmp, e.bound = n, uint64(imm)&(1<<(width-1)<<1-1)
	}
	if cmp >= 0 || !keepsFlags(inst.Op) {
		e.cmp = cmp
	}

	switch inst.Op {
	case x86asm.CMP, x86asm.TEST, x86asm.BT, x86asm.NOP:
		return
	case x86asm.PUSH:
		clear(e.slots)
		e.regs[4] = e.number(math.MaxUint32)
		return
	case x86asm.CDQE:
		r, w, isReg = 0, 64, true
	}
	if to, ok := dst.(x86asm.Mem); ok {
		e.store(to, memBits)
		if _, sw, ok := gpr(src); ok && inst.Op == x86asm.MOV {
			if s, ok := e.slot(to, sw); ok {
				e.slots[s], _ = e.read(src, 0)
			}
		}
		return
	}
	if !isReg {
		return // a vector register
	}

	out := -1
	switch {
	case w < 32: // the rest of the register stays
	case inst.Op == x86asm.CDQE:
		if v := e.values[e.regs[0]]; v.kind == swOffset32 {
			v.kind = swOffset
			out = e.add(v)
		}
	case inst.Op == x86asm.MOV && isMem && w == e.b.mode && mem.Base == 0 && mem.Index != 0:
		out = e.add(e.entry(mem))
	case inst.Op == x86asm.MOV && isMem && w == 32 && mem.Index != 0:
		if v, ok := e.offset(mem, swOffset32); ok {
			out = e.add(v)
		}
	case (inst.Op == x86asm.MOV || inst.Op == x86asm.MOVZX) && !isImm:
		out, _ = e.read(src, memBits)
	case inst.Op == x86asm.MOVSXD && isMem && w == 64:
		if v, ok := e.offset(mem, swOffset); ok {
			out = e.add(v)
		}
	case inst.Op == x86asm.MOVSXD:
		if n, _ := e.read(src, 0); e.values[n].max <= math.MaxInt32 {
			out = n
		}
	case inst.Op == x86asm.LEA && w == 64 && mem.Base == x86asm.RIP:
		if table, ok := e.b.ref(e.insn()); ok {
			out = e.add(swValue{kind: swTable, table: table})
		}
	case inst.Op == x86asm.LEA && w == 64 && mem.Base == 0 && mem.Scale == 4 && mem.Disp == 0 && !e.b.dispRelocated(e.insn(), mem):
		if i, iw, ok := gpr(mem.Index); ok && iw == 64 {
			out = e.add(swValue{kind: swScaled, index: e.regs[i]})
		}
	case inst.Op == x86asm.AND && isImm && imm >= 0:
		n, _ := e.read(dst, 0)
		out = e.masked(n, uint64(imm))
	case inst.Op == x86asm.ADD && w == 64:
		if from, sw, ok := gpr(src); ok && sw == 64 {
			off, base := e.regs[r], e.regs[from]
			if e.values[off].kind != swOffset {
				off, base = base, off
			}
			v := e.values[off]
			if table, ok := e.tableOf(base); ok && v.kind == swOffset && table == v.table {
				v.kind = swTarget
				out = e.add(v)
			}
		}
	}
	if out < 0 {
		out = e.number(math.MaxUint32)
	}
	e.regs[r] = out
}

// branch notes what a conditional jump that was or was not taken says about the
// number compared last.
func (e *swEval) branch(op x86asm.Op, taken bool) {
	if e.cmp < 0 {
		return
	}
	switch {
	case op == x86asm.JA && !taken, op == x86asm.JBE && taken:
		e.limit(e.cmp, e.bound)
	case op == x86asm.JAE && !taken, op == x86asm.JB && taken:
		if e.bound > 0 {
			e.limit(e.cmp, e.bound-1)
		}
	}
}

// heldTable returns the address that every way to instruction i leaves in
// register reg, when each of them last sets it with "lea reg,[rip+…]". Compilers
// do that once, before a loop with a switch in it.
func (b *cfgBuilder) heldTable(i, reg int) (uint64, bool) {
	fn, ok := b.funcRange(i)
	if !ok || b.mode != 64 {
		return 0, false
	}
	var table uint64
	found := false
	seen := map[int]bool{i: true}
	for todo := []int{i}; len(todo) > 0; {
		i := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if r, ok := b.funcRange(i); !ok || r != fn {
			return 0, false
		}
		from, ok := b.comesFrom(i)
		if !ok {
			return 0, false
		}
		if len(from) == 0 {
			if inst, ok := decode(&b.d.Insns[i], b.mode); ok && isPadding(inst) {
				continue
			}
			// A case of some switch.
			for _, j := range b.scan(fn, b.d.Insns[i].Section).jumps {
				from = append(from, swStep{insn: j})
			}
		}
		for _, f := range from {
			if seen[f.insn] {
				continue
			}
			seen[f.insn] = true
			in := &b.d.Insns[f.insn]
			inst, _ := decode(in, b.mode)
			if mem, _ := inst.Args[1].(x86asm.Mem); inst.Op == x86asm.LEA && mem.Base == x86asm.RIP {
				ref, ok := b.ref(f.insn)
				if r, w, _ := gpr(inst.Args[0]); ok && r == reg {
					if w != 64 || found && table != ref {
						return 0, false
					}
					table, found = ref, true
					continue
				}
			}
			if b.mayWrite(in, reg) {
				return 0, false
			}
			todo = append(todo, f.insn)
		}
	}
	return table, found
}

// mayWrite reports whether an instruction may change general register reg.
func (b *cfgBuilder) mayWrite(in *Insn, reg int) bool {
	saved := reg == 3 || reg == 5 || reg >= 12 // rbx, rbp, r12 to r15: kept by calls
	kind, inst := classify(in, b.mode)
	switch kind {
	case flowCall, flowSyscall, flowInt80:
		return !saved
	case flowBranch, flowJump:
		return reg == 1 // loop counts in rcx
	}
	if inst.Op == 0 {
		// Mostly vector instructions, which name every register they write.
		return in.Opcodes != "f3 0f 1e fa" && !saved || strings.Contains(in.Text, regStems[reg])
	}
	known := writesFirst(inst.Op) && inst.Op != x86asm.CDQE || inst.Op == x86asm.POP
	for i, a := range inst.Args {
		if r, _, ok := gpr(a); ok && r == reg && (i == 0 || !known) {
			return inst.Op != x86asm.CMP && inst.Op != x86asm.TEST && inst.Op != x86asm.BT && inst.Op != x86asm.PUSH
		}
	}
	// The others may write a register they do not name, but none of r8 to r15,
	// nor rbp.
	return !known && reg < 8 && reg != 5
}

// regStems are the letters all names of a register share.
var regStems = [16]string{"a", "c", "d", "b", "sp", "bp", "si", "di", "r8", "r9", "r10", "r11", "r12", "r13", "r14", "r15"}

// swScan is what reading the tables of one function needs from all of it.
type swScan struct {
	fn      ELFRange
	section int32
	refs    []uint64 // the addresses its instructions name, sorted
	jumps   []int    // indirect jumps that may be switches
}

func (b *cfgBuilder) scan(fn ELFRange, section int32) *swScan {
	if b.scanned != nil && b.scanned.fn == fn && b.scanned.section == section {
		return b.scanned
	}
	s := &swScan{fn: fn, section: section}
	first, _ := b.d.Find(fn.Start, section)
	popped := false // since the last branch: the jump leaves the function
	// In an object file the next section starts over at address 0.
	for i := first; i < len(b.d.Insns) && b.d.Insns[i].Section == section && b.d.Insns[i].Addr < fn.End; i++ {
		in := &b.d.Insns[i]
		if in.HasRef {
			s.refs = append(s.refs, in.Ref)
		}
		for _, r := range b.patches(i) {
			if ref, ok := b.dataPlace(i, r); ok {
				s.refs = append(s.refs, ref)
			}
		}
		kind, inst := classify(in, b.mode)
		for _, a := range inst.Args {
			if m, ok := a.(x86asm.Mem); ok && m.Base == 0 {
				s.refs = append(s.refs, uint64(m.Disp)&(1<<(b.mode-1)<<1-1))
			}
		}
		switch {
		case inst.Op == x86asm.POP:
			popped = true
		case kind == flowJump && !isRel(inst) && !popped:
			s.jumps = append(s.jumps, i)
		}
		if kind != flowOther {
			popped = false
		}
	}
	slices.Sort(s.refs)
	b.scanned = s
	return s
}

// coldPart reports whether r is the part of function fn that compilers move away
// from the rest, as only their symbols tell.
func (b *cfgBuilder) coldPart(fn, r ELFRange, section int32) bool {
	i, ok := b.d.Find(fn.Start, section)
	j, okCold := b.d.Find(r.Start, section)
	if !ok || !okCold {
		return false
	}
	return slices.ContainsFunc(b.symbolsAt(i), func(f ELFSymbol) bool {
		return f.Func && slices.ContainsFunc(b.symbolsAt(j), func(c ELFSymbol) bool { return c.Func && c.Name == f.Name+".cold" })
	})
}

// cases reads the n entries of size bytes at table and returns the instructions
// they name, each once, in listing order; nil when one is not a case of fn, the
// function holding the jump. No case leads to an instruction of after, which
// follow the check of the index. In an object file a case in fn's .cold part is
// not among them: it is noted in coldExits.
func (b *cfgBuilder) cases(jmp int, fn ELFRange, after []swStep, table uint64, n, size int) []int {
	// A bound may be wider than the table when the compiler knew more about the
	// index. The entries past its end are then those of the function's next table.
	section := b.d.Insns[jmp].Section
	refs := b.scan(fn, section).refs
	if i, _ := slices.BinarySearch(refs, table+1); i < len(refs) && refs[i] < table+uint64(n*size) {
		return nil
	}
	addrs, ok := b.tableEntries(section, table, n, size)
	if !ok {
		return nil
	}
	var out []int
	var cold string
	for _, addr := range addrs {
		// The .cold part has a section of its own there, which the listing may
		// not hold.
		if b.info.Type == "REL" && addr >= 1<<objectOffsetBits {
			if cold, ok = b.objectColdPart(b.d.Header(section), fn, addr); !ok {
				return nil
			}
			continue
		}
		i, ok := b.at(addr, section)
		if !ok || b.d.Insns[i].Section != section || b.inPLT(addr) || slices.ContainsFunc(after, func(s swStep) bool { return s.insn == i }) {
			return nil
		}
		if r, ok := b.funcRange(i); !ok || r != fn && !b.coldPart(fn, r, section) {
			return nil
		}
		out = append(out, i)
	}
	if cold != "" {
		b.coldExits[jmp] = "continues in " + cold
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// tableEntries returns the addresses the n entries of size bytes at table stand
// for, to be looked up in the code section; see relocatedTable for an object
// file.
func (b *cfgBuilder) tableEntries(section int32, table uint64, n, size int) ([]uint64, bool) {
	if b.info.Type == "REL" {
		return b.relocatedTable(b.d.Header(section), table, n, size)
	}
	data, ok := b.constData(table, n*size)
	if !ok {
		return nil, false
	}
	out := make([]uint64, 0, n)
	for ; len(data) >= size; data = data[size:] {
		switch entry := binary.LittleEndian.Uint32(data); {
		case size == 8:
			out = append(out, binary.LittleEndian.Uint64(data))
		case b.mode == 32:
			out = append(out, uint64(entry))
		default:
			out = append(out, table+uint64(int64(int32(entry))))
		}
	}
	return out, true
}

// constData reads n bytes at addr from a read-only section of the listed file.
func (b *cfgBuilder) constData(addr uint64, n int) ([]byte, bool) {
	return b.sectionData(elf.SHF_ALLOC, addr, n)
}

// sectionData reads n bytes at addr from a section of the listed file that has
// exactly the flags want, of those for loading, writing and running.
func (b *cfgBuilder) sectionData(want elf.SectionFlag, addr uint64, n int) ([]byte, bool) {
	f, ok := b.elfFile()
	if !ok {
		return nil, false
	}
	const kind = elf.SHF_ALLOC | elf.SHF_WRITE | elf.SHF_EXECINSTR
	for _, s := range f.Sections {
		if s.Type != elf.SHT_PROGBITS || s.Flags&kind != want || addr < s.Addr || addr-s.Addr > s.Size || s.Size-(addr-s.Addr) < uint64(n) {
			continue
		}
		data := make([]byte, n)
		// The header may claim more than the file has.
		if _, err := s.ReadAt(data, int64(addr-s.Addr)); err != nil {
			return nil, false
		}
		return data, true
	}
	return nil, false
}

// elfFile opens the listed file on the first call. It stays open until close.
func (b *cfgBuilder) elfFile() (*elf.File, bool) {
	if b.file == nil {
		if checkELF(b.d.Path) != nil {
			return nil, false
		}
		f, err := openELF(b.d.Path)
		if err != nil {
			return nil, false
		}
		b.file = f
	}
	return b.file, true
}

func (b *cfgBuilder) close() {
	if b.file != nil {
		_ = b.file.Close() // read-only
	}
}
