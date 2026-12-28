package toolchain

import (
	"debug/elf"
	"encoding/binary"
	"slices"

	"golang.org/x/arch/x86/x86asm"
)

// A switch table is read only when it has the shape gcc gives one on x86-64 and
// everything about it checks out: a wrong edge is worse than none.
const (
	maxSwitchCases = 4096
	// switchScan bounds the instructions between the bounds check and the jump.
	switchScan = 16
)

// regState is what a register holds between a bounds check and a table jump.
type regState struct {
	kind  regKind
	table uint64 // the table's address, for all but regIndex
}

type regKind uint8

const (
	regUnknown regKind = iota
	regNarrow          // the checked value is in its low 8 or 16 bits only
	regIndex           // the whole register is the checked index
	regTable           // address of the table
	regOffset          // an entry of the table
	regTarget          // table plus entry
)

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
// it is a switch: "cmp reg,N; ja default" followed by a jump through N+1
// entries of 8-byte addresses, or of 4-byte offsets from the table. It returns
// nil for any other jump, and when a case is not an instruction of the jump's
// own function.
func (b *cfgBuilder) switchTargets(i int) []int {
	to, ok := b.switches[i]
	if !ok {
		to = b.readSwitch(i)
		b.switches[i] = to
	}
	return to
}

// prev returns the instruction that ends where instruction i starts.
func (b *cfgBuilder) prev(i int) (int, x86asm.Inst, bool) {
	if i == 0 {
		return 0, x86asm.Inst{}, false
	}
	p, in := &b.d.Insns[i-1], &b.d.Insns[i]
	if p.Section != in.Section || p.Addr+uint64(p.Size) != in.Addr {
		return 0, x86asm.Inst{}, false
	}
	inst, ok := decode(p, b.mode)
	return i - 1, inst, ok
}

// keepsFlags reports the operations allowed between the check and its ja.
func keepsFlags(op x86asm.Op) bool {
	switch op {
	case x86asm.MOV, x86asm.MOVZX, x86asm.MOVSX, x86asm.MOVSXD, x86asm.LEA, x86asm.PUSH, x86asm.NOP:
		return true
	}
	return false
}

// writesFirst reports the operations allowed after the ja: each writes no
// register but its first operand (or the stack pointer).
func writesFirst(op x86asm.Op) bool {
	switch op {
	case x86asm.ADD, x86asm.SUB, x86asm.XOR, x86asm.AND, x86asm.OR, x86asm.SHL, x86asm.SHR, x86asm.SAR,
		x86asm.CMP, x86asm.TEST:
		return true
	}
	return keepsFlags(op)
}

func (b *cfgBuilder) readSwitch(jmp int) []int {
	if b.mode != 64 || b.info.Type == "REL" {
		return nil
	}
	// Back from the jump to the ja, then to the cmp.
	ja, cmp := -1, -1
	for i, n := jmp, 0; cmp < 0; n++ {
		j, inst, ok := b.prev(i)
		switch i = j; {
		case !ok || n == switchScan:
			return nil
		case ja < 0 && inst.Op == x86asm.JA:
			ja = i
		case ja < 0 && !writesFirst(inst.Op):
			return nil
		case ja >= 0 && inst.Op == x86asm.CMP:
			cmp = i
		case ja >= 0 && !keepsFlags(inst.Op):
			return nil
		}
	}
	check, _ := decode(&b.d.Insns[cmp], b.mode)
	fam, width, ok := gpr(check.Args[0])
	bound, isImm := check.Args[1].(x86asm.Imm)
	if !ok || !isImm || bound < 0 || bound >= maxSwitchCases {
		return nil
	}
	// Another way in would skip the check.
	for i := cmp + 1; i <= jmp; i++ {
		in := &b.d.Insns[i]
		if b.isStart(i) || len(b.d.XrefsTo(in.Addr, in.Section)) > 0 {
			return nil
		}
	}

	var regs [16]regState
	regs[fam].kind = regNarrow
	if width >= 32 {
		regs[fam].kind = regIndex
	}
	for i := cmp + 1; i < jmp; i++ {
		if i != ja {
			stepSwitch(&regs, &b.d.Insns[i], check.Args[0], b.mode)
		}
	}

	inst, _ := decode(&b.d.Insns[jmp], b.mode)
	var table uint64
	var size int
	switch dst := inst.Args[0].(type) {
	case x86asm.Reg:
		f, w, ok := gpr(dst)
		if !ok || w != 64 || regs[f].kind != regTarget {
			return nil
		}
		table, size = regs[f].table, 4
	case x86asm.Mem:
		// Absolute entries are only final in a program linked at its address.
		f, w, ok := gpr(dst.Index)
		if !ok || w != 64 || regs[f].kind != regIndex || dst.Base != 0 || dst.Segment != 0 || dst.Scale != 8 || b.info.Type != "EXEC" {
			return nil
		}
		table, size = uint64(dst.Disp), 8
	default:
		return nil
	}
	return b.cases(jmp, cmp, table, int(bound)+1, size)
}

// stepSwitch applies one of the instructions readSwitch allows. checked is the
// register the bounds check compared.
func stepSwitch(regs *[16]regState, in *Insn, checked x86asm.Arg, mode int) {
	inst, _ := decode(in, mode)
	f, w, ok := gpr(inst.Args[0])
	if !ok || inst.Op == x86asm.PUSH || inst.Op == x86asm.CMP || inst.Op == x86asm.TEST || inst.Op == x86asm.NOP {
		return
	}
	var out regState
	src, sw, isReg := gpr(inst.Args[1])
	mem, isMem := inst.Args[1].(x86asm.Mem)
	switch {
	case inst.Op == x86asm.MOVZX && isReg && inst.Args[1] == checked && regs[src].kind == regNarrow && w >= 32:
		out.kind = regIndex
	case (inst.Op == x86asm.MOV || inst.Op == x86asm.MOVZX) && isReg && w >= 32:
		if s := regs[src]; s.kind == regIndex || s.kind != regNarrow && sw == 64 {
			out = s
		}
	case inst.Op == x86asm.LEA && isMem && mem.Base == x86asm.RIP && in.HasRef && w == 64:
		out = regState{regTable, in.Ref}
	case inst.Op == x86asm.MOVSXD && isMem && w == 64 && mem.Scale == 4 && mem.Disp == 0 && mem.Segment == 0:
		base, _, okBase := gpr(mem.Base)
		index, _, okIndex := gpr(mem.Index)
		if okBase && okIndex && regs[base].kind == regTable && regs[index].kind == regIndex {
			out = regState{regOffset, regs[base].table}
		}
	case inst.Op == x86asm.ADD && isReg && w == 64 && sw == 64:
		a, b := regs[f], regs[src]
		if a.table == b.table && (a.kind == regOffset && b.kind == regTable || a.kind == regTable && b.kind == regOffset) {
			out = regState{regTarget, a.table}
		}
	}
	regs[f] = out
}

// cases reads the n entries of size bytes at table and returns the instructions
// they name, each once, in listing order; nil when one is not a case of the
// function holding the jump.
func (b *cfgBuilder) cases(jmp, cmp int, table uint64, n, size int) []int {
	fn, ok := b.funcRange(jmp)
	if !ok {
		return nil
	}
	data, ok := b.constData(table, n*size)
	if !ok {
		return nil
	}
	section := b.d.Insns[jmp].Section
	var out []int
	for ; len(data) >= size; data = data[size:] {
		var addr uint64
		if size == 8 {
			addr = binary.LittleEndian.Uint64(data)
		} else {
			addr = table + uint64(int64(int32(binary.LittleEndian.Uint32(data))))
		}
		i, ok := b.at(addr, section)
		if !ok || addr < fn.Start || addr >= fn.End || b.d.Insns[i].Section != section || i > cmp && i <= jmp || b.inPLT(addr) {
			return nil
		}
		if r, ok := b.funcRange(i); !ok || r != fn {
			return nil
		}
		out = append(out, i)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// constData reads n bytes at addr from a read-only section of the listed file.
// The file is opened on the first call and stays open until close.
func (b *cfgBuilder) constData(addr uint64, n int) ([]byte, bool) {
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
	const kind = elf.SHF_ALLOC | elf.SHF_WRITE | elf.SHF_EXECINSTR
	for _, s := range b.file.Sections {
		if s.Type != elf.SHT_PROGBITS || s.Flags&kind != elf.SHF_ALLOC || addr < s.Addr || addr-s.Addr > s.Size || s.Size-(addr-s.Addr) < uint64(n) {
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

func (b *cfgBuilder) close() {
	if b.file != nil {
		_ = b.file.Close() // read-only
	}
}
