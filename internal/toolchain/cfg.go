package toolchain

import (
	"cmp"
	"context"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/arch/x86/x86asm"
)

// ErrCFGUnsupported reports a file of another architecture than x86: control flow
// is read from the instruction bytes, which only an x86 decoder is here for.
var ErrCFGUnsupported = errors.New("control-flow graphs need x86 code")

// EdgeKind says when control follows an edge.
type EdgeKind uint8

const (
	// EdgeJump is an unconditional jump.
	EdgeJump EdgeKind = iota
	// EdgeTaken is a conditional jump whose condition holds.
	EdgeTaken
	// EdgeNext is a fall-through to the following instruction.
	EdgeNext
)

// CFGBlock is a run of instructions entered only at First and left only after
// Last, as far as the listing tells: an address that only data holds is not seen.
//
// A block is H lines high, as CFG.LineCount and CFG.Line yield them: a label
// line (the Label of Insns[First], else its address as "0x%x"), one line for each
// instruction First to Last (its Text, then " <Symbol>" when it has a Symbol that
// Text does not already end a "<…>" with), and Exit when it is not "". Each line
// is cut at maxCFGBlockCols runes and starts CFGPadCols columns right of X.
type CFGBlock struct {
	First, Last int    // inclusive indexes into Disassembly.Insns
	Exit        string // why control leaves the graph here, "" when it does not
	Detached    bool   // not reachable from the entry along edges: code behind an indirect jump
	X, Y, W, H  int    // position and size in character cells
}

// CFGEdge is one way from a block to another of the same graph.
type CFGEdge struct {
	From, To int // indexes into CFG.Blocks
	Kind     EdgeKind
	Back     bool       // closes a loop
	Points   []CFGPoint // orthogonal polyline, From's bottom edge to To's top edge
}

// CFGPoint is a position in character cells.
type CFGPoint struct{ X, Y int }

// CFG is the control-flow graph of one function. It is immutable once returned,
// so it can be shared across goroutines without copying. Blocks[0] is the entry;
// the rest are in address order.
type CFG struct {
	Name    string // "f"; "0x401000" when no symbol is there; "main (inferred)"; "f+0x1a4" when rooted at the selection
	Blocks  []CFGBlock
	Edges   []CFGEdge
	W, H    int
	Partial bool // stopped at maxCFGBlocks

	insns []Insn // the listing's, shared, to size the blocks
}

const (
	// maxCFGBlocks is above the largest functions of gdb (4,068 blocks), node and
	// sqlite. Laying one of that size out takes some 20 ms.
	maxCFGBlocks    = 5000
	maxCFGBlockCols = 56 // longer lines are cut; blocks show every instruction
)

// ctxCheckInsns is how many instructions of one block are walked between two
// looks at the context.
const ctxCheckInsns = 4096

// startupInsns is how far from the entry point InferredMain looks for the call
// to __libc_start_main.
const startupInsns = 32

// noReturn lists the library functions whose calls end a path.
var noReturn = []string{
	"exit", "_exit", "_Exit", "quick_exit", "abort",
	"__stack_chk_fail", "__assert_fail", "__cxa_throw", "_Unwind_Resume",
}

const (
	exitNotShown = "not shown"
	exitUnknown  = "indirect jump: targets unknown"
)

// flow is what an instruction does to the order of execution.
type flow uint8

const (
	flowOther flow = iota
	flowCall
	flowBranch // conditional jump
	flowJump
	flowReturn
	flowStop
	flowSyscall
	flowInt80
)

// decode reads in's bytes. It reports false for bytes that are not an
// instruction the decoder knows, endbr64 among them.
func decode(in *Insn, mode int) (x86asm.Inst, bool) {
	b, err := hex.DecodeString(strings.ReplaceAll(in.Opcodes, " ", ""))
	if err != nil {
		return x86asm.Inst{}, false
	}
	inst, err := x86asm.Decode(b, mode)
	return inst, err == nil && inst.Op != 0
}

// classify goes by the bytes, so that syntax, prefixes and binutils spellings do
// not matter; only "(bad)" comes from the text.
func classify(in *Insn, mode int) (flow, x86asm.Inst) {
	if strings.Contains(in.Text, "(bad)") {
		return flowStop, x86asm.Inst{}
	}
	inst, ok := decode(in, mode)
	if !ok {
		return flowOther, x86asm.Inst{}
	}
	switch inst.Op {
	case x86asm.CALL, x86asm.LCALL:
		return flowCall, inst
	case x86asm.JMP, x86asm.LJMP:
		return flowJump, inst
	case x86asm.JA, x86asm.JAE, x86asm.JB, x86asm.JBE, x86asm.JCXZ, x86asm.JE, x86asm.JECXZ,
		x86asm.JG, x86asm.JGE, x86asm.JL, x86asm.JLE, x86asm.JNE, x86asm.JNO, x86asm.JNP,
		x86asm.JNS, x86asm.JO, x86asm.JP, x86asm.JRCXZ, x86asm.JS,
		x86asm.LOOP, x86asm.LOOPE, x86asm.LOOPNE, x86asm.XBEGIN:
		return flowBranch, inst
	case x86asm.RET, x86asm.LRET, x86asm.IRET, x86asm.IRETD, x86asm.IRETQ, x86asm.SYSRET, x86asm.SYSEXIT:
		return flowReturn, inst
	case x86asm.HLT, x86asm.UD2:
		return flowStop, inst
	case x86asm.SYSCALL:
		if mode == 64 {
			return flowSyscall, inst
		}
	case x86asm.INT:
		if inst.Args[0] == x86asm.Imm(0x80) {
			return flowInt80, inst
		}
	}
	return flowOther, inst
}

// isRel reports a direct branch or call, as opposed to one through a register or
// memory.
func isRel(inst x86asm.Inst) bool {
	_, ok := inst.Args[0].(x86asm.Rel)
	return ok
}

// gotSlot returns the address an indirect call or jump reads its destination
// from, when the instruction alone says which.
func gotSlot(in *Insn, inst x86asm.Inst) (uint64, bool) {
	mem, ok := inst.Args[0].(x86asm.Mem)
	switch {
	case !ok:
		return 0, false
	case mem.Base == x86asm.RIP || mem.Base == x86asm.EIP:
		return in.Ref, in.HasRef
	case mem.Base != 0 || mem.Index != 0:
		return 0, false
	case inst.Mode == 32:
		return uint64(uint32(mem.Disp)), true
	}
	return uint64(mem.Disp), true
}

// cfgBuilder holds what every graph of one ControlFlow call shares.
type cfgBuilder struct {
	ctx  context.Context
	d    *Disassembly
	info *ELFInfo
	mode int
	main int // instruction index of the inferred main, or -1
	// switches remembers what each indirect jump's table holds; file is the
	// listed file, opened to read one.
	switches map[int][]int
	// coldExits says, for such a jump in an object file, where its cases in the
	// function's .cold part lead: in another section, they get no edge.
	coldExits   map[int]string
	relocations map[int32]relocation // by section, of an object file
	scanned     *swScan              // of the function a table was last read for
	file        *elf.File
	obj         objectRelocs // of an object file, read for its tables
}

// sectionName is the name of the section of instruction i.
func (b *cfgBuilder) sectionName(i int) string { return b.d.Sections[b.d.Insns[i].Section] }

// at returns the instruction starting at addr. In an object file every section
// has its own addresses, so only section is searched there.
func (b *cfgBuilder) at(addr uint64, section int32) (int, bool) {
	var i int
	var ok bool
	if b.info.Type == "REL" {
		i, ok = b.d.findIn(addr, section)
	} else {
		i, ok = b.d.Find(addr, section)
	}
	return i, ok && b.d.Insns[i].Addr == addr
}

// symbolsAt returns the symbols at the address of instruction i, in its section.
func (b *cfgBuilder) symbolsAt(i int) []ELFSymbol {
	in, name := &b.d.Insns[i], b.sectionName(i)
	lo, _ := slices.BinarySearchFunc(b.info.Symbols, in.Addr, func(s ELFSymbol, a uint64) int { return cmp.Compare(s.Addr, a) })
	var out []ELFSymbol
	for _, s := range b.info.Symbols[lo:] {
		if s.Addr != in.Addr {
			break
		}
		if s.Section == name {
			out = append(out, s)
		}
	}
	return out
}

// isStart reports whether a function starts at instruction i. A plain label does
// not make one: in hand-written code it looks the same inside a function.
func (b *cfgBuilder) isStart(i int) bool {
	in := &b.d.Insns[i]
	if i == b.main || in.Addr == b.info.Entry && b.info.Entry != 0 && b.info.Type != "REL" {
		return true
	}
	if slices.ContainsFunc(b.symbolsAt(i), func(s ELFSymbol) bool { return s.Func || s.Global }) {
		return true
	}
	if _, ok := slices.BinarySearchFunc(b.info.Funcs, in.Addr, func(r ELFRange, a uint64) int { return cmp.Compare(r.Start, a) }); ok {
		return true
	}
	name := b.sectionName(i)
	if slices.ContainsFunc(b.info.Sections, func(s ELFSection) bool { return s.Addr == in.Addr && s.Name == name }) ||
		slices.Contains(b.info.execSegments, in.Addr) {
		return true
	}
	// "call next; next: pop rbx" only reads the program counter.
	return slices.ContainsFunc(b.d.XrefsTo(in.Addr, in.Section), func(x Xref) bool {
		from := &b.d.Insns[x.From]
		return x.Kind == XrefCall && from.Addr+uint64(from.Size) != in.Addr
	})
}

// funcRange returns the extent of the function containing instruction i, when
// it is known.
func (b *cfgBuilder) funcRange(i int) (ELFRange, bool) {
	return b.info.FuncRange(b.d.Insns[i].Addr, b.d.Header(b.d.Insns[i].Section))
}

// name is what a function starting at instruction i is called.
func (b *cfgBuilder) name(i int) string {
	if syms := b.symbolsAt(i); len(syms) > 0 {
		j := max(slices.IndexFunc(syms, func(s ELFSymbol) bool { return s.Func || s.Global }), 0)
		return syms[j].Name
	}
	if i == b.main {
		return "main (inferred)"
	}
	if label := b.d.Insns[i].Label; label != "" {
		return label
	}
	return fmt.Sprintf("0x%x", b.d.Insns[i].Addr)
}

// inPLT reports an address in a procedure linkage table, whose stubs are other
// functions even when nothing in the listing makes them a function start.
func (b *cfgBuilder) inPLT(addr uint64) bool {
	return b.info.Type != "REL" && slices.ContainsFunc(b.info.Sections, func(s ELFSection) bool {
		return strings.HasPrefix(s.Name, ".plt") && addr >= s.Addr && addr-s.Addr < s.Size
	})
}

// after returns the instruction control falls into past instruction i, or why
// there is none.
func (b *cfgBuilder) after(i int) (int, string) {
	in := &b.d.Insns[i]
	end := in.Addr + uint64(in.Size)
	notLoaded := fmt.Sprintf("continues at 0x%x, not loaded", end)
	if j := i + 1; j < len(b.d.Insns) && b.d.Insns[j].Section == in.Section {
		if b.d.Insns[j].Addr != end {
			return 0, "runs off the end"
		}
		return j, ""
	}
	// The listing stops here: before the section does, or at the output cap.
	name := b.sectionName(i)
	if b.d.Truncated && i == len(b.d.Insns)-1 || slices.ContainsFunc(b.info.Sections, func(s ELFSection) bool {
		return s.Name == name && in.Addr >= s.Addr && end-s.Addr < s.Size
	}) {
		return 0, notLoaded
	}
	return 0, "runs off the end"
}

// eaxConst is the constant in eax, or another register, at some point. The zero
// value is unknown.
type eaxConst struct {
	n     uint64
	known bool
}

// eaxValue follows eax through a block, one instruction at a time, to tell
// which system call it makes.
type eaxValue struct {
	eaxConst
	// pushed is the previous instruction's immediate, when that was a push.
	pushed    x86asm.Imm
	hasPushed bool
}

// step applies one instruction. The zero Inst is one that does not decode, and
// drops the value. For endbr64 that is right: it marks a place that an indirect
// jump the graph does not show may reach with another value.
func (e *eaxValue) step(inst x86asm.Inst) {
	pushed, hasPushed := e.pushed, e.hasPushed
	e.hasPushed = false
	if inst.Op == 0 {
		e.known = false
		return
	}
	dst, src := inst.Args[0], inst.Args[1]
	imm, isImm := src.(x86asm.Imm)
	full := dst == x86asm.EAX || dst == x86asm.RAX
	switch {
	case inst.Op == x86asm.MOV && isImm && full:
		e.n, e.known = uint64(imm), true
	case inst.Op == x86asm.MOV && isImm && dst == x86asm.AL:
		e.n = e.n&^0xff | uint64(imm)&0xff
	case inst.Op == x86asm.XOR && full && dst == src:
		e.n, e.known = 0, true
	case inst.Op == x86asm.PUSH:
		e.pushed, e.hasPushed = dst.(x86asm.Imm)
	case inst.Op == x86asm.POP && full && hasPushed:
		e.n, e.known = uint64(pushed), true
	case inst.Op == x86asm.INC && full:
		e.n++
	case inst.Op == x86asm.DEC && full:
		e.n--
	case inst.Op == x86asm.ADD && isImm && full:
		e.n += uint64(imm)
	case inst.Op == x86asm.SUB && isImm && full:
		e.n -= uint64(imm)
	case writesEAXUnseen(inst.Op) || slices.ContainsFunc(inst.Args[:], isEAX) && !onlyReadsEAX(inst):
		e.known = false
	}
}

// exits reports whether the system call made with this value ends the program.
func (e *eaxValue) exits(kind flow) bool {
	n := uint32(e.n)
	switch kind {
	case flowSyscall:
		return e.known && (n == 60 || n == 231)
	case flowInt80:
		return e.known && (n == 1 || n == 252)
	}
	return false
}

func isEAX(a x86asm.Arg) bool {
	return a == x86asm.RAX || a == x86asm.EAX || a == x86asm.AX || a == x86asm.AL || a == x86asm.AH
}

// onlyReadsEAX reports an instruction that names eax and leaves it as it was.
// Whatever is not listed counts as a write.
func onlyReadsEAX(inst x86asm.Inst) bool {
	switch inst.Op {
	case x86asm.CMP, x86asm.TEST, x86asm.BT, x86asm.STOSB, x86asm.STOSW, x86asm.STOSD, x86asm.STOSQ:
		return true
	case x86asm.MOV, x86asm.MOVZX, x86asm.MOVSX, x86asm.MOVSXD, x86asm.MOVD, x86asm.MOVQ,
		x86asm.ADD, x86asm.ADC, x86asm.SUB, x86asm.SBB, x86asm.AND, x86asm.OR, x86asm.XOR,
		x86asm.CMOVA, x86asm.CMOVAE, x86asm.CMOVB, x86asm.CMOVBE, x86asm.CMOVE, x86asm.CMOVG, x86asm.CMOVGE,
		x86asm.CMOVL, x86asm.CMOVLE, x86asm.CMOVNE, x86asm.CMOVNO, x86asm.CMOVNP, x86asm.CMOVNS, x86asm.CMOVO,
		x86asm.CMOVP, x86asm.CMOVS:
		return !isEAX(inst.Args[0]) // only the destination is written
	}
	return false
}

// writesEAXUnseen reports the operations that may change eax without naming it.
func writesEAXUnseen(op x86asm.Op) bool {
	switch op {
	case x86asm.CALL, x86asm.LCALL, x86asm.SYSCALL, x86asm.INT, x86asm.MUL, x86asm.IMUL, x86asm.DIV, x86asm.IDIV,
		x86asm.CPUID, x86asm.RDTSC, x86asm.RDTSCP, x86asm.RDMSR, x86asm.CMPXCHG, x86asm.CMPXCHG8B, x86asm.CMPXCHG16B,
		x86asm.LODSB, x86asm.LODSW, x86asm.LODSD, x86asm.LODSQ, x86asm.CBW, x86asm.CWDE, x86asm.CDQE,
		x86asm.XLATB, x86asm.LAHF, x86asm.IN, x86asm.XBEGIN, x86asm.XGETBV, x86asm.SYSENTER, x86asm.POPA, x86asm.POPAD,
		x86asm.AAA, x86asm.AAD, x86asm.AAM, x86asm.AAS, x86asm.DAA, x86asm.DAS,
		x86asm.RDPMC, x86asm.INTO, x86asm.ICEBP,
		// fstsw ax decodes as its fwait prefix alone.
		x86asm.FWAIT:
		return true
	}
	return false
}

// calleeName is the library function a call goes to, "" when it is not known.
func (b *cfgBuilder) calleeName(in *Insn, inst x86asm.Inst) string {
	if !isRel(inst) {
		slot, ok := gotSlot(in, inst)
		if !ok {
			return ""
		}
		name, _ := b.info.ImportAt(slot)
		return name
	}
	if strings.Contains(in.Symbol, "+0x") || strings.Contains(in.Symbol, "-0x") { // not the function's start
		return ""
	}
	name, _, _ := strings.Cut(in.Symbol, "@")
	return name
}

// cfgPass is one walk over the code of one graph.
type cfgPass struct {
	*cfgBuilder
	entry   int
	leaders map[int]bool // instructions known to start a block; only grows
	blocks  []CFGBlock   // in the order found, which is also the order walked
	edges   []CFGEdge
	owner   map[int]int // instruction to the block holding it
	walked  int         // blocks walked so far
	eax     eaxValue    // of the block being walked
	// in is eax on entry to the block starting at an instruction: the value all
	// the edges found into it agree on. It only goes from known to unknown, so
	// repeating the pass ends.
	in map[int]eaxConst
	// local keeps eax inside its block, because not every way into a block is
	// known.
	local bool
	// split is set when a jump lands inside a walked block, or an edge changes
	// what a walked block starts with: the pass is then repeated.
	split bool
	// unknown is set when some indirect jump goes nobody knows where, or to code
	// that may come back unseen: a .cold part in another section.
	unknown bool
	tables  bool // some indirect jump was read from its switch table
	partial bool
}

// block returns the block starting at instruction i, adding it if needed. It is
// false when there is no room for it, or when i is inside a block.
func (p *cfgPass) block(i int) (int, bool) {
	if n, ok := p.owner[i]; ok {
		if p.blocks[n].First != i {
			p.leaders[i], p.split = true, true
			return 0, false
		}
		return n, true
	}
	if len(p.blocks) == maxCFGBlocks {
		p.partial = true
		return 0, false
	}
	p.leaders[i] = true
	p.owner[i] = len(p.blocks)
	p.blocks = append(p.blocks, CFGBlock{First: i, Last: i})
	return len(p.blocks) - 1, true
}

// edge links block from to the block starting at instruction to, and returns why
// it cannot.
func (p *cfgPass) edge(from, to int, kind EdgeKind) string {
	n, ok := p.block(to)
	if !ok {
		return exitNotShown
	}
	p.edges = append(p.edges, CFGEdge{From: from, To: n, Kind: kind})
	if !p.local {
		p.arrive(n, p.eax.eaxConst)
	}
	return ""
}

// arrive joins the value one way into block n brings.
func (p *cfgPass) arrive(n int, v eaxConst) {
	first := p.blocks[n].First
	old, ok := p.in[first]
	if ok && (!old.known || old == v) {
		return
	}
	if ok {
		v = eaxConst{}
	}
	p.in[first] = v
	// A new value for a block not walked yet needs no second pass.
	if ok && n <= p.walked {
		p.split = true
	}
}

// relocation is where the relocations of one section of an object file say that
// code may go: its calls and jumps, and on x86-64 the addresses taken in it.
type relocation struct {
	targets []int // instruction indexes
	// anywhere is set when one of them lands somewhere in the section that is not
	// known.
	anywhere bool
}

// relocated reads the calls and jumps of an object file that reach into section
// through a relocation, which is how code gets there from another section, such
// as a function's .cold part. The listing gives the offset on x86-64 only;
// elsewhere a relocation naming a function means its start, and one naming the
// section or a plain label leaves the destination unknown. On x86-64 it also
// reads the addresses that other instructions take with a relocation; one that
// is no instruction's start is data, and is left alone.
func (b *cfgBuilder) relocated(section int32) relocation {
	if r, ok := b.relocations[section]; ok {
		return r
	}
	var r relocation
	name := b.d.Sections[section]
	// The addresses in section each name stands for: local names can repeat.
	places := map[string][]uint64{name: {0}}
	for _, s := range b.info.Symbols {
		if s.Section == name && (b.mode == 64 || !s.Func && !s.Global) {
			places[s.Name] = append(places[s.Name], s.Addr)
		}
	}
	for i := range b.d.Insns {
		in := &b.d.Insns[i]
		if in.HasTarget || in.Symbol == "" {
			continue
		}
		kind, inst := classify(in, b.mode)
		branch := kind == flowCall || kind == flowBranch || kind == flowJump
		if branch && !isRel(inst) || !branch && b.mode != 64 {
			continue
		}
		// The second relocation of "movq $label, var(%rip)" is the label.
		for _, ref := range []string{in.Symbol, in.Symbol2} {
			symbol, offset := ref, int64(0)
			var err error
			if at := addendRe.FindStringIndex(symbol); at != nil {
				symbol = ref[:at[0]]
				offset, err = strconv.ParseInt(ref[at[0]:], 0, 64)
			}
			for _, base := range places[symbol] {
				j, ok := b.at(base+uint64(offset), section)
				if b.mode != 64 || err != nil || !ok {
					r.anywhere = r.anywhere || branch
					continue
				}
				r.targets = append(r.targets, j)
			}
		}
	}
	b.relocations[section] = r
	return r
}

// takenByImmediate returns the instructions whose address another one holds as
// a constant, as "mov edi, 0x401000" or "push 0x401000" do. Only a program
// loaded where it was linked has such constants; elsewhere a number that equals
// an address is a number.
func (b *cfgBuilder) takenByImmediate() map[int]bool {
	b.d.immediatesOnce.Do(func() {
		if b.info.Type == "EXEC" {
			b.d.immediates = b.scanImmediates()
		}
	})
	return b.d.immediates
}

// scanImmediates reads the whole listing for takenByImmediate.
func (b *cfgBuilder) scanImmediates() map[int]bool {
	found := map[int]bool{}
	// The listing, not the section headers, which a file may do without.
	low, high := uint64(math.MaxUint64), uint64(0)
	for i := range b.d.Insns {
		low, high = min(low, b.d.Insns[i].Addr), max(high, b.d.Insns[i].Addr)
	}
	for i := range b.d.Insns {
		in := &b.d.Insns[i]
		// Such a constant is the last 4 bytes of its instruction, or 8 of a
		// movabs: looking there first spares decoding the whole listing.
		if v, ok := lastBytes(in.Opcodes, 4); !ok || v < low || v > high {
			if v, ok = lastBytes(in.Opcodes, 8); !ok || v < low || v > high {
				continue
			}
		}
		inst, ok := decode(in, b.mode)
		if !ok || inst.Op != x86asm.MOV && inst.Op != x86asm.PUSH && inst.Op != x86asm.LEA {
			continue
		}
		for _, arg := range inst.Args {
			var addr uint64
			switch a := arg.(type) {
			case x86asm.Imm:
				addr = uint64(a)
			case x86asm.Mem:
				if inst.Op != x86asm.LEA || a.Base != 0 || a.Index != 0 {
					continue
				}
				addr = uint64(a.Disp)
			default:
				continue
			}
			if j, ok := b.at(addr, in.Section); ok {
				found[j] = true
			}
		}
	}
	return found
}

// lastBytes reads the last n bytes of opcodes, "b8 3c 00 00 00", as a
// little-endian number. It is false when there are no more than n of them.
func lastBytes(opcodes string, n int) (uint64, bool) {
	if len(opcodes) < 3*n+2 {
		return 0, false
	}
	var v uint64
	for i := range n {
		at := len(opcodes) - 3*i - 2
		c, err := strconv.ParseUint(opcodes[at:at+2], 16, 8)
		if err != nil {
			return 0, false
		}
		v = v<<8 | c
	}
	return v, true
}

// otherWays forgets the value of a block that is entered in a way the graph has
// no edge for: a jump from code outside it, a call, or a taken address. A block
// entered so further in is split there, in the next pass, so that what comes
// before is not carried past that point.
func (p *cfgPass) otherWays() {
	unseen := func(x Xref) bool {
		_, inside := p.owner[x.From]
		return !inside || x.Kind != XrefJump
	}
	// Reading code, or calling the next instruction to learn where it is,
	// is no way in.
	entered := func(i int) bool {
		in := &p.d.Insns[i]
		return p.takenByImmediate()[i] || slices.ContainsFunc(p.d.XrefsTo(in.Addr, in.Section), func(x Xref) bool {
			from := &p.d.Insns[x.From]
			switch x.Kind {
			case XrefCall:
				return from.Addr+uint64(from.Size) != in.Addr
			case XrefData:
				inst, _ := decode(from, p.mode)
				return inst.Op == x86asm.LEA
			}
			return unseen(x)
		})
	}
	for n, b := range p.blocks {
		in := &p.d.Insns[b.First]
		if p.takenByImmediate()[b.First] || slices.ContainsFunc(p.d.XrefsTo(in.Addr, in.Section), unseen) {
			p.arrive(n, eaxConst{})
		}
		for i := b.First + 1; i <= b.Last; i++ {
			if entered(i) {
				p.leaders[i], p.in[i], p.split = true, eaxConst{}, true
			}
		}
	}
}

// leaves says why control going to instruction i leaves the graph, or "".
func (p *cfgPass) leaves(i int) string {
	if i != p.entry && p.isStart(i) {
		return "continues in " + p.name(i)
	}
	return ""
}

// fall says where control goes past instruction i when it does not stay in the
// block: the next instruction, or why it leaves the graph.
func (p *cfgPass) fall(i int) (int, string) {
	next, why := p.after(i)
	if why != "" {
		return 0, why
	}
	if to := p.d.Insns[next].Addr; p.inPLT(to) && !p.inPLT(p.d.Insns[i].Addr) {
		return 0, "continues in " + p.name(next)
	}
	return next, p.leaves(next)
}

// jump follows the direct jump at instruction i.
func (p *cfgPass) jump(from, i int, kind EdgeKind) string {
	in := &p.d.Insns[i]
	if !in.HasTarget { // a relocation names the destination
		return "continues in " + in.Symbol
	}
	if p.inPLT(in.Target) {
		if in.Symbol != "" && !strings.Contains(in.Symbol, "+0x") && !strings.Contains(in.Symbol, "-0x") {
			return "continues in " + strings.TrimSuffix(in.Symbol, "@plt")
		}
		return fmt.Sprintf("continues in 0x%x", in.Target)
	}
	j, ok := p.at(in.Target, in.Section)
	if !ok {
		var inside int
		var found bool
		if p.info.Type == "REL" {
			inside, found = p.d.findIn(in.Target, in.Section)
		} else {
			inside, found = p.d.Find(in.Target, in.Section)
		}
		if found {
			return fmt.Sprintf("jumps into the instruction at 0x%x", p.d.Insns[inside].Addr)
		}
		return fmt.Sprintf("continues at 0x%x, not loaded", in.Target)
	}
	if why := p.leaves(j); why != "" {
		return why
	}
	return p.edge(from, j, kind)
}

// indirect says where an indirect jump leads.
func (p *cfgPass) indirect(in *Insn, inst x86asm.Inst) string {
	if slot, ok := gotSlot(in, inst); ok {
		if name, ok := p.info.ImportAt(slot); ok {
			return "continues in " + name
		}
	}
	// In an object file a relocation names the slot; a switch table, which is
	// indexed, names only the data it is in.
	mem, ok := inst.Args[0].(x86asm.Mem)
	if ok && p.info.Type == "REL" && mem.Index == 0 && (mem.Base == 0 || mem.Base == x86asm.RIP) && !in.HasRef && in.Symbol != "" {
		return "continues in " + in.Symbol
	}
	p.unknown = true
	return exitUnknown
}

// walk extends block n from its first instruction to where it ends. It returns
// only ctx's error.
func (p *cfgPass) walk(n int) error {
	first := p.blocks[n].First
	exit := ""
	p.eax = eaxValue{eaxConst: p.in[first]}
	for i := first; ; i++ {
		if (i-first)%ctxCheckInsns == ctxCheckInsns-1 {
			if err := p.ctx.Err(); err != nil {
				return err
			}
		}
		p.owner[i] = n
		p.blocks[n].Last = i
		in := &p.d.Insns[i]
		kind, inst := classify(in, p.mode)
		switch kind {
		case flowReturn:
			exit = "returns"
		case flowStop:
			exit = "stops"
		case flowJump:
			if isRel(inst) {
				exit = p.jump(n, i, EdgeJump)
			} else if cases := p.switchTargets(i); cases != nil {
				p.tables = true
				exit = p.coldExits[i]
				p.unknown = p.unknown || exit != ""
				for _, c := range cases {
					why := p.leaves(c)
					if why == "" {
						why = p.edge(n, c, EdgeJump)
					}
					exit = cmp.Or(why, exit)
				}
			} else {
				exit = p.indirect(in, inst)
			}
		case flowBranch:
			p.eax.step(inst)
			taken := p.jump(n, i, EdgeTaken)
			next, why := p.fall(i)
			if why == "" {
				why = p.edge(n, next, EdgeNext)
			}
			if taken != "" {
				exit = "if taken, " + taken
			}
			if why != "" {
				if exit != "" {
					exit += "; "
				}
				exit += "otherwise, " + why
			}
		default:
			switch {
			case p.eax.exits(kind):
				exit = "exits the program"
			case kind == flowCall && slices.Contains(noReturn, p.calleeName(in, inst)):
				exit = "does not return"
			default:
				next, why := p.fall(i)
				if why == "" {
					p.eax.step(inst)
					if _, covered := p.owner[next]; !covered && !p.leaders[next] {
						continue
					}
					why = p.edge(n, next, EdgeNext)
				}
				exit = why
			}
		}
		p.blocks[n].Exit = exit
		return nil
	}
}

// explore walks every block found and not yet walked, breadth first.
func (p *cfgPass) explore() error {
	for ; p.walked < len(p.blocks); p.walked++ {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		if err := p.walk(p.walked); err != nil {
			return err
		}
	}
	return nil
}

// isPadding reports what assemblers fill the space between blocks with: nop, int3
// and, in 32-bit code, "lea esi,[esi+0]".
func isPadding(inst x86asm.Inst) bool {
	mem, _ := inst.Args[1].(x86asm.Mem)
	return inst.Op == x86asm.NOP || inst.Op == x86asm.INT && inst.Args[0] == x86asm.Imm(3) ||
		inst.Op == x86asm.LEA && inst.Mode == 32 && inst.Args[0] == mem.Base && mem.Index == 0 && mem.Disp == 0
}

// detached explores the code of the entry's function that no edge leads to, such
// as the cases of a switch whose table could not be read.
func (p *cfgPass) detached() error {
	r, ok := p.funcRange(p.entry)
	if !ok {
		return nil
	}
	section := p.d.Insns[p.entry].Section
	i, ok := p.at(r.Start, section)
	if !ok {
		return nil // the listing starts inside the function
	}
	for ; i < len(p.d.Insns) && p.d.Insns[i].Section == section && p.d.Insns[i].Addr < r.End; i++ {
		if _, covered := p.owner[i]; covered || p.inPLT(p.d.Insns[i].Addr) {
			continue
		}
		if inst, ok := decode(&p.d.Insns[i], p.mode); ok && isPadding(inst) {
			continue
		}
		if _, ok := p.block(i); !ok {
			return nil // full
		}
		if err := p.explore(); err != nil {
			return err
		}
	}
	return nil
}

// build returns the graph rooted at instruction entry, without a layout. It
// repeats the exploration until no jump lands inside a block and the value of
// eax at the start of every block holds, so that no exit is concluded from only
// some of the ways there.
func (b *cfgBuilder) build(entry int) (*CFG, map[int]int, error) {
	leaders := map[int]bool{entry: true}
	in := map[int]eaxConst{entry: {}} // the caller's eax
	// Code before a root that is no function start, or past the end of a cut
	// listing, may lead in unseen.
	local := !b.isStart(entry) || b.d.Truncated
	if b.info.Type == "REL" {
		r := b.relocated(b.d.Insns[entry].Section)
		local = local || r.anywhere
		// A block starts where such a jump lands, with nothing known.
		for _, i := range r.targets {
			leaders[i], in[i] = true, eaxConst{}
		}
	}
	for {
		p := &cfgPass{cfgBuilder: b, entry: entry, leaders: leaders, in: in, local: local, owner: map[int]int{}}
		p.block(entry)
		if err := p.explore(); err != nil {
			return nil, nil, err
		}
		// Also after a table was read: code no case leads to is still shown.
		if p.unknown || p.tables {
			if err := p.detached(); err != nil {
				return nil, nil, err
			}
		}
		// An unresolved jump, or unseen code, may reach any block, and a
		// partial graph lacks edges.
		if !local && (p.unknown || p.partial) {
			local = true
			clear(in)
			continue
		}
		p.otherWays()
		if !p.split {
			return p.graph(), p.owner, nil
		}
	}
}

// graph puts the pass's blocks in their final order and marks the detached ones.
func (p *cfgPass) graph() *CFG {
	order := make([]int, len(p.blocks)) // new position to old
	for i := range order {
		order[i] = i
	}
	insns := p.d.Insns
	slices.SortFunc(order[1:], func(a, b int) int {
		x, y := p.blocks[a].First, p.blocks[b].First
		return cmp.Or(cmp.Compare(insns[x].Addr, insns[y].Addr), cmp.Compare(x, y))
	})
	position := make([]int, len(order))
	g := &CFG{Name: p.name(p.entry), Partial: p.partial, Blocks: make([]CFGBlock, len(order)), Edges: p.edges, insns: insns}
	for to, from := range order {
		position[from], g.Blocks[to] = to, p.blocks[from]
		g.Blocks[to].Detached = true
	}
	out := make([][]int, len(order))
	for i := range g.Edges {
		e := &g.Edges[i]
		e.From, e.To = position[e.From], position[e.To]
		out[e.From] = append(out[e.From], e.To)
	}
	// A block's taken edge stays before its next edge.
	slices.SortStableFunc(g.Edges, func(a, b CFGEdge) int { return cmp.Compare(a.From, b.From) })
	g.Blocks[0].Detached = false
	for queue := []int{0}; len(queue) > 0; queue = queue[1:] {
		for _, to := range out[queue[0]] {
			if g.Blocks[to].Detached {
				g.Blocks[to].Detached = false
				queue = append(queue, to)
			}
		}
	}
	return g
}

// graphFor picks the root of the graph containing instruction insn: the start of
// its function when that is known, else the nearest function start before it,
// else a label between the two, else insn itself.
func (b *cfgBuilder) graphFor(insn int) (*CFG, error) {
	section := b.d.Insns[insn].Section
	entry := -1
	if r, ok := b.funcRange(insn); ok {
		if i, ok := b.at(r.Start, section); ok && i <= insn {
			entry = i
		}
	}
	for i := insn; entry < 0 && i >= 0 && b.d.Insns[i].Section == section; i-- {
		if err := b.ctx.Err(); err != nil {
			return nil, err
		}
		if b.isStart(i) {
			entry = i
		}
	}
	if entry >= 0 {
		reached := map[int]bool{}
		var first *CFG
		for root := entry; root <= insn; root++ {
			if root != entry && (b.d.Insns[root].Label == "" || reached[root]) {
				continue
			}
			g, owner, err := b.build(root)
			if err != nil {
				return nil, err
			}
			if _, ok := owner[insn]; ok {
				return g, nil
			}
			if first == nil {
				first = g
			}
			// The block limit, not the lack of a path, left insn out.
			if root == entry && first.Partial {
				break
			}
			for i := range owner {
				reached[i] = true
			}
		}
		if first.Partial {
			g, _, err := b.build(insn)
			if err != nil {
				return nil, err
			}
			g.Name = fmt.Sprintf("%s+0x%x", first.Name, b.d.Insns[insn].Addr-b.d.Insns[entry].Addr)
			return g, nil
		}
	}
	g, _, err := b.build(insn)
	if err != nil {
		return nil, err
	}
	g.Name = fmt.Sprintf("0x%x", b.d.Insns[insn].Addr)
	return g, nil
}

// ControlFlow builds and lays out the graph of the function containing
// d.Insns[insn], which the result always contains. info must describe the file d
// lists. It returns ErrCFGUnsupported for other machines than x86, an error for
// an index out of range, and ctx's error when cancelled.
func ControlFlow(ctx context.Context, d *Disassembly, info *ELFInfo, insn int) (*CFG, error) {
	b := &cfgBuilder{ctx: ctx, d: d, info: info, mode: 64, main: -1, switches: map[int][]int{}, coldExits: map[int]string{}, relocations: map[int32]relocation{}}
	defer b.close()
	switch info.Machine {
	case "EM_X86_64":
	case "EM_386":
		b.mode = 32
	default:
		return nil, ErrCFGUnsupported
	}
	if insn < 0 || insn >= len(d.Insns) {
		return nil, fmt.Errorf("no instruction %d in a listing of %d", insn, len(d.Insns))
	}
	if addr, ok := InferredMain(d, info); ok {
		b.main, _ = d.Find(addr, -1)
	}
	g, err := b.graphFor(insn)
	if err != nil {
		return nil, err
	}
	if err := layoutCFG(ctx, g); err != nil {
		return nil, err
	}
	return g, nil
}

// BlockAt returns the block containing an instruction index.
func (g *CFG) BlockAt(insn int) (int, bool) {
	i := slices.IndexFunc(g.Blocks, func(b CFGBlock) bool { return insn >= b.First && insn <= b.Last })
	return i, i >= 0
}

// InferredMain finds main in a program that has no symbol for it, from the
// argument its startup code passes to __libc_start_main. In a statically linked
// program that function has no name either, and glibc's startup code is known by
// what it does. musl's passes the argument from a second function, which is read
// too. It is false for a file with a main symbol, for other machines than x86,
// for a 32-bit program that reads the argument from memory other than its GOT,
// and when the startup code is not in the listing or does not look as expected.
func InferredMain(d *Disassembly, info *ELFInfo) (uint64, bool) {
	b := &cfgBuilder{d: d, info: info, mode: 64}
	defer b.close()
	switch info.Machine {
	case "EM_X86_64":
	case "EM_386":
		b.mode = 32
	default:
		return 0, false
	}
	if info.Entry == 0 || info.Type == "REL" {
		return 0, false
	}
	if _, ok := info.Lookup("main"); ok {
		return 0, false
	}
	i, ok := b.at(info.Entry, -1)
	if !ok {
		return 0, false
	}
	if b.mode == 64 {
		if stage, ok := b.muslStart(i); ok {
			return b.muslMain(stage)
		}
	}
	var main eaxConst                  // the argument: what rdi holds, or was pushed last
	fromGOT := false                   // main is the address of the GOT entry that holds it
	known := map[x86asm.Arg]eaxConst{} // what eax and ebx hold in 32-bit code
	thunk := -1                        // the function that reads the program counter for it
	noFrame, popsArgc := false, false  // glibc's _start clears ebp and pops argc
	value := func(a x86asm.Arg) eaxConst {
		if imm, ok := a.(x86asm.Imm); ok {
			return eaxConst{uint64(imm), true}
		}
		return known[a]
	}
	for end := min(i+startupInsns, len(d.Insns)); i < end; i++ {
		in := &d.Insns[i]
		kind, inst := classify(in, b.mode)
		dst, src := inst.Args[0], inst.Args[1]
		mem, _ := src.(x86asm.Mem)
		switch {
		case kind == flowCall && b.mode == 32 && thunk < 0 && b.readsPC(in):
			thunk, _ = b.at(in.Target, in.Section)
			known[x86asm.EBX] = eaxConst{in.Addr + uint64(in.Size), true}
		case kind == flowCall:
			callee := b.calleeName(in, inst)
			// Without a name, the call must be the last thing all of _start does.
			if callee == "" && isRel(inst) && noFrame && popsArgc && i+1 < len(d.Insns) {
				if next, _ := decode(&d.Insns[i+1], b.mode); next.Op == x86asm.HLT {
					callee = "__libc_start_main"
				}
			}
			if !main.known || callee != "__libc_start_main" {
				return 0, false
			}
			addr := main.n
			if b.mode == 32 {
				addr = uint64(uint32(addr))
			}
			if fromGOT {
				if addr, ok = b.gotEntry(addr); !ok {
					return 0, false
				}
			}
			j, ok := b.at(addr, -1)
			// 32-bit startup code passes the address of a jump to main.
			if ok && !fromGOT && thunk >= 0 && j == thunk+2 && d.Insns[j].HasTarget {
				addr = d.Insns[j].Target
				_, ok = b.at(addr, -1)
			}
			if !ok {
				return 0, false
			}
			return addr, true
		case kind != flowOther:
			return 0, false
		case inst.Op == x86asm.XOR && dst == x86asm.EBP && src == x86asm.EBP:
			noFrame = true
		case inst.Op == x86asm.POP:
			popsArgc = popsArgc || dst == x86asm.RSI || dst == x86asm.ESI
		case inst.Op == x86asm.PUSH && b.mode == 32:
			main, fromGOT = value(dst), false
			// Position-independent code pushes main from the GOT, which ebx points at.
			if m, ok := dst.(x86asm.Mem); ok && thunk >= 0 && m.Base == x86asm.EBX && m.Index == 0 && known[x86asm.EBX].known {
				main, fromGOT = eaxConst{known[x86asm.EBX].n + uint64(m.Disp), true}, true
			}
		case b.mode == 64 && inst.Op == x86asm.LEA && dst == x86asm.RDI && mem.Base == x86asm.RIP && in.HasRef:
			main = eaxConst{in.Ref, true}
		case b.mode == 64 && inst.Op == x86asm.MOV && (dst == x86asm.RDI || dst == x86asm.EDI):
			main = value(src)
		case dst == x86asm.EAX || dst == x86asm.EBX:
			v := eaxConst{}
			switch {
			case inst.Op == x86asm.MOV:
				v = value(src)
			case inst.Op == x86asm.LEA && mem.Index == 0:
				v = known[mem.Base]
				v.n += uint64(mem.Disp)
			case inst.Op == x86asm.ADD && value(src).known:
				v = known[dst]
				v.n += value(src).n
			}
			known[dst] = v
		}
	}
	return 0, false
}

// muslStart matches musl's x86-64 _start at instruction i, which calls a second
// function with the stack pointer, and returns where that one begins.
func (b *cfgBuilder) muslStart(i int) (int, bool) {
	var call *Insn
	for j, want := range [...]struct {
		op       x86asm.Op
		dst, src x86asm.Arg // src nil: any
	}{
		{x86asm.XOR, x86asm.RBP, x86asm.RBP},
		{x86asm.MOV, x86asm.RDI, x86asm.RSP},
		{x86asm.LEA, x86asm.RSI, nil}, // _DYNAMIC
		{x86asm.AND, x86asm.RSP, nil},
		{op: x86asm.CALL},
	} {
		if i+j >= len(b.d.Insns) {
			return 0, false
		}
		call = &b.d.Insns[i+j]
		inst, ok := decode(call, b.mode)
		if !ok || inst.Op != want.op || want.dst != nil && inst.Args[0] != want.dst || want.src != nil && inst.Args[1] != want.src {
			return 0, false
		}
	}
	if !call.HasTarget {
		return 0, false
	}
	return b.at(call.Target, call.Section)
}

// muslMain reads main from musl's _start_c at instruction i, which loads argc
// and argv from the stack it was given and passes control to __libc_start_main.
// A statically linked program has no name for that one, so every argument must
// be set as musl sets it, and any other instruction is refused. A static PIE
// relocates itself there first and is not read.
func (b *cfgBuilder) muslMain(i int) (uint64, bool) {
	var main eaxConst
	argc, argv, noFini := false, false, false
	for end := min(i+startupInsns, len(b.d.Insns)); i < end; i++ {
		in := &b.d.Insns[i]
		kind, inst := classify(in, b.mode)
		dst, src := inst.Args[0], inst.Args[1]
		mem, _ := src.(x86asm.Mem)
		imm, isImm := src.(x86asm.Imm)
		// rdi still points at argc until main replaces it.
		fromStack := !main.known && mem.Base == x86asm.RDI && mem.Index == 0
		toRDI := dst == x86asm.RDI || dst == x86asm.EDI
		switch {
		case kind == flowCall || kind == flowJump:
			callee := b.calleeName(in, inst)
			unnamed := callee == "" && isRel(inst) && in.Symbol == ""
			if !argc || !argv || !noFini || !main.known || !unnamed && callee != "__libc_start_main" {
				return 0, false
			}
			_, ok := b.at(main.n, -1)
			return main.n, ok
		case kind != flowOther:
			return 0, false
		case inst.Op == x86asm.MOV && (dst == x86asm.ESI || dst == x86asm.RSI) && fromStack && mem.Disp == 0:
			argc = true
		case inst.Op == x86asm.LEA && dst == x86asm.RDX && fromStack && mem.Disp == 8:
			argv = true
		case inst.Op == x86asm.XOR && dst == x86asm.R9L && src == x86asm.R9L:
			noFini = true
		case inst.Op == x86asm.LEA && toRDI && mem.Base == x86asm.RIP && in.HasRef:
			main = eaxConst{in.Ref, true}
		case inst.Op == x86asm.MOV && toRDI && isImm:
			main = eaxConst{uint64(imm), true}
		// _init and _fini.
		case (inst.Op == x86asm.LEA || inst.Op == x86asm.MOV) &&
			(dst == x86asm.RCX || dst == x86asm.ECX || dst == x86asm.R8 || dst == x86asm.R8L):
		default:
			return 0, false
		}
	}
	return 0, false
}

// gotEntry returns what the file holds in the GOT entry of a 32-bit program at
// slot. i386 relocations keep their addend in the entry, so for a relative one,
// listed or packed, that is the address as the listing counts them. An entry the
// loader fills with an imported symbol is not one.
func (b *cfgBuilder) gotEntry(slot uint64) (uint64, bool) {
	if _, imported := b.info.ImportAt(slot); imported {
		return 0, false
	}
	data, ok := b.sectionData(elf.SHF_ALLOC|elf.SHF_WRITE, slot, 4)
	if !ok {
		return 0, false
	}
	return uint64(binary.LittleEndian.Uint32(data)), true
}

// readsPC reports a 32-bit call to a function that only returns its return
// address in ebx.
func (b *cfgBuilder) readsPC(call *Insn) bool {
	i, ok := b.at(call.Target, call.Section)
	if !ok || !call.HasTarget || i+1 >= len(b.d.Insns) {
		return false
	}
	load, _ := decode(&b.d.Insns[i], b.mode)
	ret, _ := classify(&b.d.Insns[i+1], b.mode)
	mem, _ := load.Args[1].(x86asm.Mem)
	return ret == flowReturn && load.Op == x86asm.MOV && load.Args[0] == x86asm.EBX &&
		mem.Base == x86asm.ESP && mem.Index == 0 && mem.Disp == 0
}
