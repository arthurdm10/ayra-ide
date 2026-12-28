package toolchain

import (
	"context"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Opcodes of the hand-built programs. Branch operands are placeholders: the
// destination comes from the "->" token, as it comes from objdump's text.
const (
	opNop  = "90"
	opRet  = "c3"
	opJmp  = "eb 00"
	opJne  = "75 00"
	opCall = "e8 00 00 00 00"
	opJmpR = "ff e0" // jmp rax
	opSys  = "0f 05"
	opInt  = "cd 80"
	opMov  = "b8 3c 00 00 00" // mov eax,60
)

const (
	testBase      = 0x1000
	testCallSlot  = "ff 15 00 00 00 00" // call [rip+…]
	testJmpSlot   = "ff 25 00 00 00 00" // jmp [rip+…]
	testLeaRDI    = "48 8d 3d 00 00 00 00"
	testMovRDIImm = "48 c7 c7 00 10 00 00" // mov rdi,0x1000
)

type testProg struct {
	d    *Disassembly
	info *ELFInfo
	at   map[string]int // label to instruction index
}

// newProg assembles lines of the form "label: hex bytes -> target <symbol> #ref"
// into one section at testBase. Every part but the bytes is optional; "bad" is
// objdump's "(bad)". A target is a label or an address. The labels are local
// symbols; setGlobal and setFunc change that.
func newProg(t testing.TB, lines ...string) *testProg {
	t.Helper()
	p := &testProg{
		d:    &Disassembly{Sections: []string{".text"}},
		info: &ELFInfo{Type: "EXEC", Machine: "EM_X86_64", Entry: testBase},
		at:   map[string]int{},
	}
	addr := uint64(testBase)
	targets := map[int]string{}
	for _, line := range lines {
		in := Insn{Addr: addr, Text: "x"}
		var bytes []string
		toTarget := false
		for _, tok := range strings.Fields(line) {
			switch {
			case toTarget:
				targets[len(p.d.Insns)], toTarget = tok, false
			case tok == "->":
				toTarget = true
			case tok == "bad":
				in.Text, bytes = "(bad)", append(bytes, "06")
			case strings.HasSuffix(tok, ":"):
				in.Label = strings.TrimSuffix(tok, ":")
				p.at[in.Label] = len(p.d.Insns)
			case strings.HasPrefix(tok, "<"):
				in.Symbol = strings.Trim(tok, "<>")
			case strings.HasPrefix(tok, "#"):
				ref, err := strconv.ParseUint(tok[1:], 0, 64)
				require.NoError(t, err)
				in.Ref, in.HasRef = ref, true
			default:
				bytes = append(bytes, tok)
			}
		}
		in.Opcodes = strings.Join(bytes, " ")
		in.Size = uint8(len(bytes))
		if in.Label != "" {
			p.info.Symbols = append(p.info.Symbols, ELFSymbol{Name: in.Label, Addr: addr, Section: ".text"})
		}
		addr += uint64(in.Size)
		p.d.Insns = append(p.d.Insns, in)
	}
	for i, target := range targets {
		in := &p.d.Insns[i]
		if j, ok := p.at[target]; ok {
			in.Target = p.d.Insns[j].Addr
		} else {
			v, err := strconv.ParseUint(target, 0, 64)
			require.NoError(t, err, "unknown target %q", target)
			in.Target = v
		}
		in.HasTarget = true
		if strings.HasPrefix(in.Opcodes, "e8") {
			in.Text = "call"
		}
	}
	p.info.Sections = []ELFSection{{Name: ".text", Addr: testBase, Size: addr - testBase, Exec: true, Alloc: true}}
	p.d.buildXrefs(false)
	return p
}

func (p *testProg) symbol(name string) *ELFSymbol {
	i := slices.IndexFunc(p.info.Symbols, func(s ELFSymbol) bool { return s.Name == name })
	return &p.info.Symbols[i]
}

func (p *testProg) addr(label string) uint64 { return p.d.Insns[p.at[label]].Addr }

func (p *testProg) graph(t testing.TB, insn int) *CFG {
	t.Helper()
	g, err := ControlFlow(context.Background(), p.d, p.info, insn)
	require.NoError(t, err)
	if _, ok := g.BlockAt(insn); !ok {
		require.FailNow(t, fmt.Sprintf("graph does not contain instruction %d: %s", insn, dump(g)))
	}
	return g
}

// dump writes blocks as "first-last", "*" when detached and "[exit]", then the
// edges as "from>to" with J, T or N and "^" for a back edge.
func dump(g *CFG) string {
	var b strings.Builder
	for _, bl := range g.Blocks {
		fmt.Fprintf(&b, "%d-%d", bl.First, bl.Last)
		if bl.Detached {
			b.WriteByte('*')
		}
		if bl.Exit != "" {
			fmt.Fprintf(&b, "[%s]", bl.Exit)
		}
		b.WriteByte(' ')
	}
	b.WriteByte('|')
	for _, e := range g.Edges {
		fmt.Fprintf(&b, " %d>%d%c", e.From, e.To, "JTN"[e.Kind])
		if e.Back {
			b.WriteByte('^')
		}
	}
	return b.String()
}

func checkDump(t *testing.T, g *CFG, want string) {
	t.Helper()
	assert.Equal(t, want, dump(g), "graph")
}

// cfgShapes are the basic graph shapes, which the layout tests draw too.
var cfgShapes = map[string]struct {
	lines []string
	want  string
}{
	"straight": {[]string{opNop, opNop, opRet}, "0-2[returns] |"},
	"if else": {
		[]string{opJne + " -> other", opNop, opJmp + " -> end", "other: " + opNop, "end: " + opRet},
		"0-0 1-2 3-3 4-4[returns] | 0>2T 0>1N 1>3J 2>3N",
	},
	"loop": {
		[]string{opNop, "top: " + opNop, opJne + " -> top", opRet},
		"0-0 1-2 3-3[returns] | 0>1N 1>1T^ 1>2N",
	},
	"self": {[]string{"top: " + opJmp + " -> top"}, "0-0 | 0>0J^"},
	"split": {
		[]string{opNop, "mid: " + opNop, opNop, opJne + " -> mid", opRet},
		"0-0 1-3 4-4[returns] | 0>1N 1>1T^ 1>2N",
	},
	"backward jump into the entry": {
		[]string{"top: " + opNop, "mid: " + opNop, opJne + " -> mid", opJmp + " -> top"},
		"0-0 1-2 3-3 | 0>1N 1>1T^ 1>2N 2>0J^",
	},
}

func TestControlFlowShapes(t *testing.T) {
	for name, tc := range cfgShapes {
		t.Run(name, func(t *testing.T) {
			checkDump(t, newProg(t, tc.lines...).graph(t, 0), tc.want)
		})
	}
}

func TestControlFlowExits(t *testing.T) {
	const slot = " #0x3fc0"
	type exitCase struct {
		name    string
		lines   []string
		imports map[uint64]string
		want    string // Exit of the first block
	}
	cases := []exitCase{
		{name: "ret", lines: []string{opRet}, want: "returns"},
		{name: "retq imm", lines: []string{"c2 08 00"}, want: "returns"},
		{name: "repz ret", lines: []string{"f3 c3"}, want: "returns"},
		{name: "bnd ret", lines: []string{"f2 c3"}, want: "returns"},
		{name: "lret", lines: []string{"cb"}, want: "returns"},
		{name: "iretq", lines: []string{"48 cf"}, want: "returns"},
		{name: "iret", lines: []string{"cf"}, want: "returns"},
		{name: "sysretq", lines: []string{"48 0f 07"}, want: "returns"},
		{name: "sysexit", lines: []string{"0f 35"}, want: "returns"},
		{name: "hlt", lines: []string{"f4"}, want: "stops"},
		{name: "ud2", lines: []string{"0f 0b"}, want: "stops"},
		{name: "bad", lines: []string{"bad", opRet}, want: "stops"},
		{name: "exit", lines: []string{opMov, opSys, opRet}, want: "exits the program"},
		{name: "exit plt", lines: []string{opCall + " -> 0x9000 <exit@plt>", opRet}, want: "does not return"},
		{name: "exit inside", lines: []string{opCall + " -> 0x9000 <exit@plt+0x60>", opRet}, want: "returns"},
		{name: "exit before", lines: []string{opCall + " -> 0x9000 <exit@plt-0x10>", opRet}, want: "returns"},
		{name: "exit import", lines: []string{testCallSlot + slot, opRet}, imports: map[uint64]string{0x3fc0: "exit"}, want: "does not return"},
		{name: "other import", lines: []string{testCallSlot + slot, opRet}, imports: map[uint64]string{0x3fc0: "puts"}, want: "returns"},
		{name: "absolute slot", lines: []string{"ff 14 25 c0 3f 00 00", opRet}, imports: map[uint64]string{0x3fc0: "abort"}, want: "does not return"},
		{name: "jmpq slot", lines: []string{testJmpSlot + slot}, imports: map[uint64]string{0x3fc0: "puts"}, want: "continues in puts"},
		{name: "unnamed slot", lines: []string{testJmpSlot + slot}, want: "indirect jump: targets unknown"},
		{name: "jmp reg", lines: []string{opJmpR}, want: "indirect jump: targets unknown"},
		{name: "relocated jmp", lines: []string{"e9 00 00 00 00 <puts>"}, want: "continues in puts"},
		{name: "not loaded", lines: []string{opJmp + " -> 0x9000"}, want: "continues at 0x9000, not loaded"},
		{name: "into", lines: []string{opJmp + " -> 0x1003", opMov, opRet}, want: "jumps into the instruction at 0x1002"},
		{name: "section end", lines: []string{opNop}, want: "runs off the end"},
		{
			name:  "both sides",
			lines: []string{opJne + " -> 0x9000"},
			want:  "if taken, continues at 0x9000, not loaded; otherwise, runs off the end",
		},
		{name: "taken", lines: []string{opJne + " -> 0x9000", opRet}, want: "if taken, continues at 0x9000, not loaded"},
		{name: "otherwise", lines: []string{"top: " + opJne + " -> top"}, want: "otherwise, runs off the end"},
	}
	for _, name := range []string{"exit", "_exit", "_Exit", "quick_exit", "abort", "__stack_chk_fail", "__assert_fail", "__cxa_throw", "_Unwind_Resume"} {
		cases = append(cases,
			exitCase{name: "call " + name, lines: []string{opCall + " -> 0x9000 <" + name + "@plt>", opRet}, want: "does not return"},
			exitCase{name: "slot " + name, lines: []string{testCallSlot + slot, opRet}, imports: map[uint64]string{0x3fc0: name}, want: "does not return"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newProg(t, tc.lines...)
			p.info.imports = tc.imports
			assert.Equal(t, tc.want, p.graph(t, 0).Blocks[0].Exit, "exit")
		})
	}
	t.Run("gap", func(t *testing.T) {
		p := newProg(t, opNop, opRet)
		p.d.Insns[1].Addr += 4
		p.info.Sections[0].Size += 4
		assert.Equal(t, "runs off the end", p.graph(t, 0).Blocks[0].Exit, "exit")
	})
}

func TestClassifyIgnoresSpelling(t *testing.T) {
	for _, tc := range []struct {
		opcodes string
		want    flow
		texts   []string
	}{
		{"3e ff e0", flowJump, []string{"notrack jmp rax", "notrack jmp *%rax"}},
		{"f2 e8 00 00 00 00", flowCall, []string{"bnd call 0x10", "callq 0x10"}},
		{"f3 c3", flowReturn, []string{"repz ret", "retq"}},
		{"cb", flowReturn, []string{"retf", "lret"}},
		{"f3 0f 1e fa", flowOther, []string{"endbr64"}},
		{"06", flowOther, []string{".byte 0x6"}},
		{"06", flowStop, []string{"(bad)"}},
		{"0f 05", flowSyscall, []string{"syscall"}},
		{"cd 80", flowInt80, []string{"int 0x80", "int $0x80"}},
		{"cc", flowOther, []string{"int3"}},
		{"c7 f8 00 00 00 00", flowBranch, []string{"xbegin 0x10"}},
		{"e2 00", flowBranch, []string{"loop 0x10"}},
		{"e3 00", flowBranch, []string{"jrcxz 0x10"}},
	} {
		for _, text := range tc.texts {
			b, err := hex.DecodeString(strings.ReplaceAll(tc.opcodes, " ", ""))
			require.NoError(t, err)
			got, _ := classify(&Insn{Opcodes: tc.opcodes, Text: text, Size: uint8(len(b))}, 64)
			assert.Equal(t, tc.want, got, "%s %q: flow", tc.opcodes, text)
		}
	}
}

func TestBranchTargetPrefixes(t *testing.T) {
	for _, text := range []string{"addr32 call 0x10", "ds jmp 0x10", "cs je  0x10", "repz jmp 0x10"} {
		target, ok := branchTarget(text)
		assert.True(t, ok, "branchTarget(%q) = %#x, %v", text, target, ok)
		assert.Equal(t, uint64(0x10), target, "branchTarget(%q) = %#x, %v", text, target, ok)
	}
}

func TestControlFlowExitSyscall(t *testing.T) {
	const exits, falls = "exits the program", "returns"
	for _, tc := range []struct {
		name  string
		lines []string
		want  string
	}{
		{"mov eax", []string{opMov, opSys}, exits},
		{"mov rax", []string{"48 c7 c0 3c 00 00 00", opSys}, exits},
		{"exit_group", []string{"b8 e7 00 00 00", opSys}, exits},
		{"int 0x80", []string{"b8 01 00 00 00", opInt}, exits},
		{"int 0x80 group", []string{"b8 fc 00 00 00", opInt}, exits},
		{"push pop", []string{"6a 3c", "58", opSys}, exits},
		{"xor mov al", []string{"31 c0", "b0 3c", opSys}, exits},
		{"xor inc", []string{"31 c0", "ff c0", opInt}, exits},
		{"add", []string{"31 c0", "83 c0 3c", opSys}, exits},
		{"sub", []string{"b8 3d 00 00 00", "83 e8 01", opSys}, exits},
		{"dec", []string{"b8 3d 00 00 00", "ff c8", opSys}, exits},
		{"unrelated", []string{opMov, "31 ff", opSys}, exits},
		{"60 before int", []string{opMov, opInt}, falls},
		{"1 before syscall", []string{"b8 01 00 00 00", opSys}, falls},
		{"xor", []string{opMov, "31 c0", opSys}, falls},
		{"call", []string{opMov, opCall + " -> 0x9000", opSys}, falls},
		{"mul", []string{opMov, "f7 e3", opSys}, falls},
		{"undecodable", []string{opMov, "06", opSys}, falls},
		{"mov al unknown", []string{"b0 3c", opSys}, falls},
		{"mov reg", []string{opMov, "89 d8", opSys}, falls},
		{"partial reg", []string{opMov, "88 dc", opSys}, falls}, // mov ah,bl
		{"push apart", []string{"6a 3c", opNop, "58", opSys}, falls},
		{"no value", []string{opSys}, falls},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newProg(t, append(tc.lines, opRet)...).graph(t, 0)
			assert.Equal(t, tc.want, g.Blocks[0].Exit, "graph = %q", dump(g))
		})
	}
	// What one instruction between the number and the system call does to it.
	for _, tc := range []struct {
		name, opcodes, want string
	}{
		{"endbr64", "f3 0f 1e fa", falls},
		{"endbr32", "f3 0f 1e fb", falls},
		{"cmp eax imm", "83 f8 01", exits},
		{"cmp reg eax", "39 c3", exits},
		{"cmp al imm", "3c 01", exits},
		{"cmp mem at rax", "83 38 01", exits},
		{"test eax", "85 c0", exits},
		{"push eax", "50", exits},
		{"mov from eax", "89 c3", exits},
		{"store eax", "89 03", exits},
		{"store at rax", "89 18", exits},
		{"load at rax", "8b 18", exits},
		{"movzx from al", "0f b6 d8", exits},
		{"movsx from al", "0f be d8", exits},
		{"movsxd from eax", "48 63 d8", exits},
		{"add from eax", "01 c3", exits},
		{"adc from eax", "11 c3", exits},
		{"sub from eax", "29 c3", exits},
		{"sbb from eax", "19 c3", exits},
		{"and from eax", "21 c3", exits},
		{"or from eax", "09 c3", exits},
		{"xor from eax", "31 c3", exits},
		{"add to eax", "01 d8", falls},
		{"or to al", "0c 01", falls},
		{"movzx to eax", "0f b6 c3", falls},
		{"xchg eax first", "93", falls},
		{"xchg eax second", "87 c3", falls},
		{"xchg r8d eax", "41 90", falls},
		{"xchg r8 rax", "49 90", falls},
		{"xadd", "0f c1 c3", falls},
		{"cmpxchg", "0f b1 cb", falls},
		{"mul", "f7 e3", falls},
		{"cdqe", "48 98", falls},
		{"sete al", "0f 94 c0", falls},
		{"movd", "66 0f 7e c0", falls},
		{"rdrand eax", "0f c7 f0", falls},
		{"rdsspd eax", "f3 0f 1e c8", falls}, // endbr's neighbour
		{"rdpmc", "0f 33", falls},
		{"icebp", "f1", falls},
		{"bt eax", "0f a3 c8", exits},
		{"bt with rax as the bit", "48 0f a3 c2", exits},
		{"bts eax", "0f ab c8", falls},
		{"cmov from eax", "0f 44 d8", exits},
		{"cmov into eax", "0f 44 c3", falls},
		{"movd from eax", "66 0f 6e c0", exits},
		{"movd into eax", "66 0f 7e c0", falls},
		{"movq from rax", "66 48 0f 6e c0", exits},
		{"rep stosb", "f3 aa", exits},
		{"rep stosq", "f3 48 ab", exits},
		{"xchg", "87 d8", falls},
		{"fnstsw ax", "df e0", falls},
		{"fstsw ax", "9b df e0", falls},
		{"vmcall", "0f 01 c1", falls},
		{"undecodable", "06", falls},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newProg(t, opMov, tc.opcodes, opSys, opRet).graph(t, 0)
			assert.Equal(t, tc.want, g.Blocks[0].Exit, "graph = %q", dump(g))
		})
	}
	// The jump into the block is found after the block was walked, then before.
	late := newProg(t, opJne+" -> x", opMov, "l: "+opSys, opRet, "x: "+opJmp+" -> y", "y: "+opJmp+" -> l")
	late.symbol("l").Global = false
	checkDump(t, late.graph(t, 0), "0-0 1-1 2-3[returns] 4-4 5-5 | 0>3T 0>1N 1>2N 3>4J 4>2J")
	early := newProg(t, opJne+" -> l", opMov, "l: "+opSys, opRet)
	checkDump(t, early.graph(t, 0), "0-0 1-1 2-3[returns] | 0>2T 0>1N 1>2N")
}

// The number set in an earlier block counts only when every way to the system
// call brings it.
func TestControlFlowExitAcrossBlocks(t *testing.T) {
	const (
		exits, falls = "exits the program", "returns"
		xor          = "31 c0"
		call         = opCall + " -> 0x9000"
	)
	for _, tc := range []struct {
		name  string
		lines []string
		want  string // of the block with the system call
	}{
		{"jump", []string{opMov, opJmp + " -> l", "l: " + opSys, opRet}, exits},
		{"only read on the way", []string{"f3 0f 1e fa", opMov, "83 f8 3c", opJne + " -> l", "89 c3", "l: " + opSys, opRet}, exits},
		{"both sides", []string{opMov, opJne + " -> l", opNop, "l: " + opSys, opRet}, exits},
		{"join agrees", []string{opJne + " -> a", opMov, opJmp + " -> l", "a: " + opMov, "l: " + opSys, opRet}, exits},
		{"join differs", []string{opJne + " -> a", opMov, opJmp + " -> l", "a: " + xor, "l: " + opSys, opRet}, falls},
		{"one side unknown", []string{opJne + " -> l", opMov, "l: " + opSys, opRet}, falls},
		{"loop keeps it", []string{opMov, "t: " + opJne + " -> t", "l: " + opSys, opRet}, exits},
		{"loop clobbers it", []string{opMov, "l: " + opJne + " -> s", call, opJmp + " -> l", "s: " + opSys, opRet}, falls},
		{"call in an earlier block", []string{opMov, call, opJmp + " -> l", "l: " + opSys, opRet}, falls},
		{"syscall in an earlier block", []string{"31 c0", opSys, opJmp + " -> l", "l: " + opSys, opRet}, falls},
		{"edge found after the walk", []string{opMov, opJne + " -> x", opJmp + " -> l", "l: " + opSys, opRet,
			"x: " + opJmp + " -> y", "y: " + xor, opJmp + " -> l"}, falls},
		{"indirect jump", []string{opMov, opJne + " -> l", opJmpR, "l: " + opSys, opRet}, falls},
		{"address taken", []string{testLeaRDI + " #0x100e", opMov, opJmp + " -> l", "l: " + opSys, opRet}, falls},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProg(t, tc.lines...)
			for _, label := range []string{"a", "l", "s", "t", "x", "y"} {
				if _, ok := p.at[label]; ok {
					p.symbol(label).Global = false
				}
			}
			g := p.graph(t, 0)
			i := slices.IndexFunc(p.d.Insns, func(in Insn) bool { return in.Opcodes == opSys && in.Label != "" })
			b, ok := g.BlockAt(i)
			require.True(t, ok, "no block: %s", dump(g))
			assert.Equal(t, tc.want, g.Blocks[b].Exit, "graph = %q", dump(g))
		})
	}
	// Another function jumps in with its own eax.
	p := newProg(t, opMov, opJmp+" -> l", "l: "+opSys, opRet, "g: "+opJmp+" -> l")
	p.symbol("l").Global = false
	g := p.graph(t, 0)
	b, ok := g.BlockAt(p.at["l"])
	require.True(t, ok)
	assert.Equal(t, falls, g.Blocks[b].Exit, "graph = %q", dump(g))
	// The same into the middle of a block.
	p = newProg(t, opMov, opJmp+" -> m", "m: "+opNop, "l: "+opSys, opRet, "g: "+opJmp+" -> l")
	p.symbol("m").Global, p.symbol("l").Global = false, false
	g = p.graph(t, 0)
	b, ok = g.BlockAt(p.at["l"])
	require.True(t, ok)
	assert.Equal(t, falls, g.Blocks[b].Exit, "graph = %q", dump(g))
}

// A block is split where code may come in unseen, and what was known before is
// not carried past that point.
func TestControlFlowSplitsWaysIn(t *testing.T) {
	const (
		split = "0-1 2-3[returns] | 0>1N"
		whole = "0-2[exits the program] |"
	)
	for _, tc := range []struct {
		name  string
		file  string // ELF type
		lines []string
		want  string
	}{
		{"lea", "EXEC", []string{testLeaRDI + " #0x100c", opMov, "m: " + opSys, opRet}, split},
		{"lea, position independent", "DYN", []string{testLeaRDI + " #0x100c", opMov, "m: " + opSys, opRet}, split},
		{"load from code is no way in", "EXEC", []string{"48 8b 05 00 00 00 00 #0x100c", opMov, "m: " + opSys, opRet}, whole},
		{"mov immediate", "EXEC", []string{"bf 0a 10 00 00", opMov, "m: " + opSys, opRet}, split},
		{"push immediate", "EXEC", []string{"68 0a 10 00 00", opMov, "m: " + opSys, opRet}, split},
		{"movabs", "EXEC", []string{"48 bf 0f 10 00 00 00 00 00 00", opMov, "m: " + opSys, opRet}, split},
		{"store of an immediate", "EXEC", []string{"c7 04 24 0c 10 00 00", opMov, "m: " + opSys, opRet}, split},
		{"absolute lea", "EXEC", []string{"8d 04 25 0c 10 00 00", opMov, "m: " + opSys, opRet}, split},
		// Where addresses are small, a constant that looks like one is not one.
		{"immediate, position independent", "DYN", []string{"bf 0a 10 00 00", opMov, "m: " + opSys, opRet}, whole},
		{"compared immediate", "EXEC", []string{"3d 0a 10 00 00", opMov, "m: " + opSys, opRet}, whole},
		{"address taken in an unresolved graph", "EXEC", []string{testLeaRDI + " #0x100c", opMov, "m: " + opSys, opJmpR},
			"0-1 2-3[indirect jump: targets unknown] | 0>1N"},
		// The number set after the way in still counts.
		{"number after the way in", "EXEC", []string{testLeaRDI + " #0x1007", "m: " + opMov, opSys, opRet},
			"0-0 1-2[exits the program] | 0>1N"},
		{"jump from another function", "EXEC", []string{opMov, "m: " + opSys, opRet, "g: " + opJmp + " -> m"},
			"0-0 1-2[returns] | 0>1N"},
		// A called address is a function start, so the graph ends there.
		{"call from another function", "EXEC", []string{opMov, "m: " + opSys, opRet, "g: " + opCall + " -> m"},
			"0-0[continues in m] |"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProg(t, tc.lines...)
			p.info.Type = tc.file
			if _, ok := p.at["g"]; ok {
				p.symbol("g").Global = true
			}
			checkDump(t, p.graph(t, 0), tc.want)
		})
	}
}

// Immediates are found without section headers, and in 32-bit code.
func TestControlFlowSplitsAtImmediate(t *testing.T) {
	const split = "0-1 2-3[returns] | 0>1N"
	lines := []string{"bf 0a 10 00 00", opMov, "m: " + opSys, opRet}
	p := newProg(t, lines...)
	p.info.Sections = nil
	checkDump(t, p.graph(t, 0), split)

	p = newProg(t, "bf 0a 10 00 00", "b8 01 00 00 00", "m: "+opInt, opRet)
	p.info.Machine = "EM_386"
	checkDump(t, p.graph(t, 0), split)
}

func TestControlFlowWindowEdges(t *testing.T) {
	p := newProg(t, opNop, opJne+" -> 0x9000", opNop, opRet)
	// The window starts 16 bytes into its section, with no symbol to go by.
	p.info.Sections[0].Addr -= 16
	p.info.Sections[0].Size += 16
	p.info.Entry = 0
	g := p.graph(t, 2)
	assert.Equal(t, "0x1003", g.Name, "graph %q: a start was invented", dump(g))
	assert.Equal(t, 2, g.Blocks[0].First, "graph %q: a start was invented", dump(g))

	cut := newProg(t, "f: "+opNop, opNop)
	cut.info.Sections[0].Size += 16
	assert.Equal(t, "continues at 0x1002, not loaded", cut.graph(t, 0).Blocks[0].Exit, "exit")
	// Without section headers only Truncated tells the two apart.
	cut.info.Sections = nil
	cut.d.Truncated = true
	assert.Equal(t, "continues at 0x1002, not loaded", cut.graph(t, 0).Blocks[0].Exit, "exit")
}

func TestControlFlowLocalLabels(t *testing.T) {
	p := newProg(t, "f: "+opNop, "again: "+opNop, opJne+" -> again", opRet)
	for i := range p.d.Insns {
		g := p.graph(t, i)
		assert.Equal(t, "f", g.Name, "from %d: name", i)
		checkDump(t, g, "0-0 1-2 3-3[returns] | 0>1N 1>1T^ 1>2N")
	}
}

func TestControlFlowGetPC(t *testing.T) {
	p := newProg(t, "f: "+opCall+" -> next", "next: 5b", opRet)
	g := p.graph(t, 2)
	assert.Equal(t, "f", g.Name)
	checkDump(t, g, "0-2[returns] |")
}

func TestControlFlowUnreachable(t *testing.T) {
	p := newProg(t, "f: "+opJmpR, "c: "+opNop, opRet)
	first := p.graph(t, 2)
	assert.Equal(t, "c", first.Name, "graph: %s", dump(first))

	p = newProg(t, "start: "+opRet, "g: "+opNop, "g.loop: "+opNop, opJne+" -> g.loop", opRet)
	g := p.graph(t, 3)
	assert.Equal(t, "g", g.Name, "graph: %s", dump(g))

	p = newProg(t, opRet, opNop, opRet)
	g = p.graph(t, 2)
	assert.Equal(t, "0x1002", g.Name, "graph: %s", dump(g))
	assert.Equal(t, 2, g.Blocks[0].First, "graph: %s", dump(g))
}

func TestControlFlowObjectSections(t *testing.T) {
	d := &Disassembly{Sections: []string{".text", ".text.b"}, Insns: []Insn{
		{Addr: 0, Size: 1, Opcodes: "90"},
		{Addr: 1, Size: 1, Opcodes: "c3"},
		{Addr: 2, Size: 1, Opcodes: "90"},
		{Addr: 3, Size: 1, Opcodes: "c3"},
		{Addr: 0, Size: 1, Opcodes: "c3", Section: 1},
		{Addr: 1, Size: 2, Opcodes: "eb 00", Section: 1, HasTarget: true, Target: 3},
	}}
	d.buildXrefs(true)
	info := &ELFInfo{Type: "REL", Machine: "EM_X86_64"}
	g, err := ControlFlow(context.Background(), d, info, 5)
	require.NoError(t, err)
	checkDump(t, g, "5-5[continues at 0x3, not loaded] |")
}

func TestControlFlowFunctionStarts(t *testing.T) {
	lines := []string{"f: " + opNop, "g: " + opRet}
	for name, mark := range map[string]func(p *testProg){
		"global": func(p *testProg) { p.symbol("g").Global = true },
		"func":   func(p *testProg) { p.symbol("g").Func = true },
		"funcs":  func(p *testProg) { p.info.Funcs = []ELFRange{{p.addr("g"), p.addr("g") + 1}} },
		"entry":  func(p *testProg) { p.info.Entry = p.addr("g") },
	} {
		t.Run(name, func(t *testing.T) {
			p := newProg(t, lines...)
			mark(p)
			checkDump(t, p.graph(t, 0), "0-0[continues in g] |")
		})
	}
	t.Run("local", func(t *testing.T) {
		checkDump(t, newProg(t, lines...).graph(t, 0), "0-1[returns] |")
	})
	t.Run("jump", func(t *testing.T) {
		p := newProg(t, "f: "+opJmp+" -> g", "g: "+opRet)
		p.symbol("g").Global = true
		checkDump(t, p.graph(t, 0), "0-0[continues in g] |")
	})
	t.Run("call target", func(t *testing.T) {
		p := newProg(t, "f: "+opCall+" -> g", opNop, "g: "+opRet)
		checkDump(t, p.graph(t, 0), "0-1[continues in g] |")
	})
}

func TestControlFlowPLT(t *testing.T) {
	for name, tc := range map[string]struct {
		lines []string
		want  string
	}{
		"named":       {[]string{opJmp + " -> 0x910 <puts@plt>"}, "0-0[continues in puts] |"},
		"unnamed":     {[]string{opJmp + " -> 0x910"}, "0-0[continues in 0x910] |"},
		"offset":      {[]string{opJmp + " -> 0x910 <puts@plt+0x10>"}, "0-0[continues in 0x910] |"},
		"conditional": {[]string{opJne + " -> 0x910 <puts@plt>", opRet}, "0-0[if taken, continues in puts] 1-1[returns] | 0>1N"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProg(t, tc.lines...)
			p.info.Sections = append(p.info.Sections, ELFSection{Name: ".plt.sec", Addr: 0x900, Size: 0x100, Exec: true})
			checkDump(t, p.graph(t, 0), tc.want)
		})
	}
	t.Run("fall-through", func(t *testing.T) {
		p := newProg(t, opNop, opNop, opRet)
		p.info.Sections[0].Size = 1
		p.info.Sections = append(p.info.Sections, ELFSection{Name: ".plt", Addr: testBase + 1, Size: 2, Exec: true})
		checkDump(t, p.graph(t, 0), "0-0[continues in 0x1001] |")
		// A graph rooted in the PLT goes on inside it.
		checkDump(t, p.graph(t, 1), "1-2[returns] |")
	})
	t.Run("no detached stubs", func(t *testing.T) {
		p := newProg(t, opJmpR, opRet, opRet)
		p.info.Sections[0].Name, p.d.Sections[0] = ".plt", ".plt"
		p.info.Symbols = nil
		p.info.Funcs = []ELFRange{{testBase, testBase + 4}}
		checkDump(t, p.graph(t, 0), "0-0[indirect jump: targets unknown] |")
		checkDump(t, p.graph(t, 2), "2-2[returns] |")
	})
}

func TestControlFlowDetached(t *testing.T) {
	p := newProg(t, "f: "+opJmpR,
		"a: 31 c0", opRet, opNop, "cc",
		"b: "+opJmp+" -> end", opNop,
		"c: 31 c0", "end: "+opRet)
	// The case blocks have no symbol in a compiled switch.
	p.info.Symbols = p.info.Symbols[:1]
	for i := range p.d.Insns[1:] {
		p.d.Insns[1+i].Label = ""
	}
	f := p.info.Symbols[0]

	checkDump(t, p.graph(t, 0), "0-0[indirect jump: targets unknown] |")

	f.Func, f.Size = true, p.info.Sections[0].Size
	p.info.Symbols[0] = f
	want := "0-0[indirect jump: targets unknown] 1-2*[returns] 5-5* 7-7* 8-8*[returns] | 2>4J 3>4N"
	for _, insn := range []int{0, 2, 7} {
		g := p.graph(t, insn)
		assert.Equal(t, "f", g.Name)
		checkDump(t, g, want)
	}
}

func TestInferredMain(t *testing.T) {
	const call = testCallSlot + " #0x3fc0"
	lea := []string{testLeaRDI + " #0x100d", call, opRet}
	mov := []string{testMovRDIImm, call, opRet}
	imports := map[uint64]string{0x3fc0: "__libc_start_main"}
	for name, tc := range map[string]struct {
		lines []string
		edit  func(*testProg)
		want  uint64
		ok    bool
	}{
		"lea":                {lines: lea, want: 0x100d, ok: true},
		"mov":                {lines: mov, want: 0x1000, ok: true},
		"direct":             {lines: []string{testMovRDIImm, opCall + " -> 0x9000 <__libc_start_main@plt>"}, want: 0x1000, ok: true},
		"other":              {lines: lea, edit: func(p *testProg) { p.info.imports = map[uint64]string{0x3fc0: "puts"} }},
		"outside":            {lines: lea, edit: func(p *testProg) { p.info.Entry = 0x8000 }},
		"386":                {lines: lea, edit: func(p *testProg) { p.info.Machine = "EM_386" }},
		"main":               {lines: lea, edit: func(p *testProg) { p.info.Symbols = []ELFSymbol{{Name: "main", Addr: 0x100d}} }},
		"not an instruction": {lines: []string{testLeaRDI + " #0x1001", call}},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProg(t, tc.lines...)
			p.info.imports = imports
			if tc.edit != nil {
				tc.edit(p)
			}
			addr, ok := InferredMain(p.d, p.info)
			assert.Equal(t, tc.want, addr)
			assert.Equal(t, tc.ok, ok)
		})
	}
	p := newProg(t, lea...)
	p.info.imports = imports
	g := p.graph(t, 2)
	assert.Equal(t, "main (inferred)", g.Name, "graph: %s", dump(g))
	assert.Equal(t, 2, g.Blocks[0].First, "graph: %s", dump(g))
}

// Startup code whose call to __libc_start_main has no name, as in a stripped
// static program, or whose arguments are on the stack, as in 32-bit code.
func TestInferredMainStartup(t *testing.T) {
	const (
		static = "31 ed|5e|" + testLeaRDI + " #0x1010|" + opCall + " -> f|f4|f: " + opRet
		stub   = "31 ed|5e|" + opCall + " -> pc|81 c3 17 00 00 00|8d 83 00 00 00 00|50|" + opCall + " -> f|f4|" +
			"pc: 8b 1c 24|" + opRet + "|" + opJmp + " -> main_|f: " + opRet + "|main_: " + opRet
		pushed = "31 ed|5e|68 0e 10 00 00|" + opCall + " -> f|f4|f: " + opRet
	)
	for name, tc := range map[string]struct {
		code, machine string
		want          int // instruction, or -1
	}{
		"static":               {static, "EM_X86_64", 5},
		"static, frame kept":   {strings.Replace(static, "31 ed", "31 c0", 1), "EM_X86_64", -1},
		"static, no arguments": {strings.Replace(static, "5e", "90", 1), "EM_X86_64", -1},
		"static, call returns": {strings.Replace(static, "f4", "90", 1), "EM_X86_64", -1},
		"static, other name":   {strings.Replace(static, "-> f", "-> f <start>", 1), "EM_X86_64", -1},
		"32-bit":               {pushed, "EM_386", 5},
		"32-bit jump to main":  {stub, "EM_386", 12},
		"32-bit, other thunk":  {strings.Replace(stub, "8b 1c 24", "8b 0c 24", 1), "EM_386", -1},
		"32-bit, from memory":  {strings.Replace(stub, "8d 83", "8b 83", 1), "EM_386", -1},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProg(t, strings.Split(tc.code, "|")...)
			p.info.Machine = tc.machine
			addr, ok := InferredMain(p.d, p.info)
			require.Equal(t, tc.want >= 0, ok, "%#x", addr)
			if ok {
				assert.Equal(t, p.d.Insns[tc.want].Addr, addr)
			}
		})
	}
}

// The bytes are those of musl 1.2's crt1 as Alpine links it.
func TestInferredMainMusl(t *testing.T) {
	const (
		start = "48 31 ed|48 89 e7|48 8d 35 66 2d 00 00|48 83 e4 f0|" + opCall + " -> c|"
		args  = "c: 8b 37|48 8d 57 08|4c 8d 05 25 01 00 00|45 31 c9|48 8d 0d 56 ff ff ff|"
		body  = "|main_: " + opRet + "|f: " + opRet
		pie   = start + args + "48 8d 3d 8f ff ff ff #0x1036|" + opJmp + " <__libc_start_main@plt>" + body
		fixed = start + args + "48 c7 c7 36 10 00 00|" + opJmp + " -> f" + body
	)
	with := func(code, old, new string) string {
		require.Contains(t, code, old)
		return strings.Replace(code, old, new, 1)
	}
	for name, tc := range map[string]struct {
		code string
		want string // label, or ""
	}{
		"dynamic":                  {pie, "main_"},
		"static":                   {fixed, "main_"},
		"static, other name":       {with(fixed, "-> f", "-> f <start>"), ""},
		"other callee":             {with(pie, "__libc_start_main", "puts"), ""},
		"other start":              {with(pie, "48 89 e7", "48 89 e6"), ""},
		"argc not from the stack":  {with(pie, "8b 37", "8b 36"), ""},
		"no argv":                  {with(pie, "48 8d 57 08", "48 8d 4f 08"), ""},
		"finalizer passed":         {with(pie, "45 31 c9", "45 31 c0"), ""},
		"unexpected instruction":   {with(pie, "45 31 c9", "45 31 c9|48 83 c7 08"), ""},
		"main outside the listing": {with(pie, "#0x1036", "#0x9000"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProg(t, strings.Split(tc.code, "|")...)
			addr, ok := InferredMain(p.d, p.info)
			require.Equal(t, tc.want != "", ok, "%#x", addr)
			if ok {
				assert.Equal(t, p.addr(tc.want), addr)
			}
		})
	}
}

func chain(t testing.TB, n int) *testProg {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("l%d: %s -> l%d", i, opJmp, i+1)
	}
	lines[n-1] = fmt.Sprintf("l%d: %s", n-1, opRet)
	p := newProg(t, lines...)
	for i := range p.d.Insns[1:] {
		p.d.Insns[1+i].Label = ""
	}
	p.info.Symbols = p.info.Symbols[:1]
	p.info.Symbols[0].Name, p.info.Symbols[0].Global = "f", true
	return p
}

func TestControlFlowLimit(t *testing.T) {
	p := chain(t, 3*maxCFGBlocks)
	g := p.graph(t, 0)
	if assert.Len(t, g.Blocks, maxCFGBlocks) {
		assert.Equal(t, "not shown", g.Blocks[maxCFGBlocks-1].Exit, "last exit")
	}
	assert.True(t, g.Partial, "partial")
	assert.Equal(t, "f", g.Name)
	const sel = maxCFGBlocks + 99
	g = p.graph(t, sel)
	want := fmt.Sprintf("f+0x%x", sel*2)
	assert.Len(t, g.Blocks, maxCFGBlocks, "blocks %d, partial %v, name %q, want %q", len(g.Blocks), g.Partial, g.Name, want)
	assert.True(t, g.Partial, "blocks %d, partial %v, name %q, want %q", len(g.Blocks), g.Partial, g.Name, want)
	assert.Equal(t, want, g.Name, "blocks %d, partial %v, name %q, want %q", len(g.Blocks), g.Partial, g.Name, want)
}

// randomProg is a function of random instructions and branches, with labels, a
// few other functions and sometimes a known extent.
func randomProg(t testing.TB, r *rand.Rand) *testProg {
	n := 2 + r.IntN(60)
	lines := make([]string, n)
	for i := range lines {
		op := opNop
		switch target := fmt.Sprintf(" -> l%d", r.IntN(n)); r.IntN(10) {
		case 0:
			op = opRet
		case 1:
			op = opJmp + target
		case 2, 3:
			op = opJne + target
		case 4:
			op = opJmpR
		case 5:
			op = opCall + target
		case 6:
			op = opMov
		case 7:
			op = opSys
		}
		lines[i] = fmt.Sprintf("l%d: %s", i, op)
	}
	p := newProg(t, lines...)
	for i := range p.info.Symbols {
		p.info.Symbols[i].Global = r.IntN(20) == 0
	}
	if r.IntN(2) == 0 {
		p.info.Funcs = []ELFRange{{testBase, testBase + p.info.Sections[0].Size}}
	}
	return p
}

func TestControlFlowContainsSelection(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		p := randomProg(t, r)
		for i := 0; i < len(p.d.Insns); i += 10 {
			g := p.graph(t, i) // fails unless BlockAt(i)
			require.Equal(t, dump(g), dump(p.graph(t, i)), "two runs differ")
			for _, e := range g.Edges {
				if e.From < 0 || e.From >= len(g.Blocks) || e.To < 0 || e.To >= len(g.Blocks) {
					require.FailNow(t, "edge out of range: "+dump(g))
				}
			}
		}
	}
}

func TestControlFlowUnsupported(t *testing.T) {
	p := newProg(t, opRet)
	p.info.Machine = "EM_AARCH64"
	_, err := ControlFlow(context.Background(), p.d, p.info, 0)
	assert.ErrorIs(t, err, ErrCFGUnsupported)
	p.info.Machine = "EM_X86_64"
	_, err = ControlFlow(context.Background(), p.d, p.info, 1)
	assert.Error(t, err, "no error for an instruction index out of range")
}

func TestControlFlowCancelled(t *testing.T) {
	p := chain(t, 10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ControlFlow(ctx, p.d, p.info, 0)
	assert.ErrorIs(t, err, context.Canceled)
}

// cancelAfter is a context that reports cancellation from its nth Err call on, so
// that a test can cancel in the middle of a walk.
type cancelAfter struct {
	context.Context
	n int
}

func (c *cancelAfter) Err() error {
	if c.n--; c.n < 0 {
		return context.Canceled
	}
	return nil
}

func TestControlFlowManySyscalls(t *testing.T) {
	lines := make([]string, 100_000)
	for i := range lines {
		lines[i] = opSys
	}
	p := newProg(t, append(lines, opRet)...)

	start := time.Now()
	g := p.graph(t, 0)
	assert.LessOrEqual(t, time.Since(start), 2*time.Second)
	checkDump(t, g, "0-100000[returns] |")

	// The first calls precede the walk, so this only returns an error if the
	// walk of the single block asks too.
	ctx := &cancelAfter{Context: context.Background(), n: 3}
	// Without the layout, which asks too.
	b := &cfgBuilder{ctx: ctx, d: p.d, info: p.info, mode: 64, main: -1}
	_, err := b.graphFor(0)
	assert.ErrorIs(t, err, context.Canceled)
}

// checkLayout verifies what a drawing relies on: blocks apart, orthogonal edges
// that join their own blocks and cross no block, and everything inside W×H.
func checkLayout(t *testing.T, g *CFG) {
	t.Helper()
	inside := func(x, y int) bool { return x >= 0 && x <= g.W && y >= 0 && y <= g.H }
	for i, a := range g.Blocks {
		require.False(t, a.W <= 0 || a.H <= 0 || !inside(a.X, a.Y) || !inside(a.X+a.W, a.Y+a.H), "block %d %+v outside %d×%d", i, a, g.W, g.H)
		for j, b := range g.Blocks[:i] {
			require.False(t, a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H, "blocks %d %+v and %d %+v overlap", j, b, i, a)
		}
	}
	// A detached block lies below the nearest indirect jump before it.
	for i, b := range g.Blocks {
		near := -1
		for n, j := range g.Blocks {
			if j.Exit == exitUnknown && j.First < b.First && (near < 0 || j.First > g.Blocks[near].First) {
				near = n
			}
		}
		if b.Detached && near >= 0 && b.Y < g.Blocks[near].Y+g.Blocks[near].H {
			require.FailNow(t, fmt.Sprintf("block %d at %d is not below the jump %+v: %s", i, b.Y, g.Blocks[near], dump(g)))
		}
	}
	for i, e := range g.Edges {
		require.GreaterOrEqual(t, len(e.Points), 2, "edge %d has %d points", i, len(e.Points))
		from, to := g.Blocks[e.From], g.Blocks[e.To]
		first, last := e.Points[0], e.Points[len(e.Points)-1]
		require.Equal(t, from.Y+from.H, first.Y, "edge %d starts", i)
		require.Greater(t, first.X, from.X, "edge %d starts", i)
		require.Less(t, first.X, from.X+from.W, "edge %d starts", i)
		require.Equal(t, to.Y, last.Y, "edge %d ends", i)
		require.Greater(t, last.X, to.X, "edge %d ends", i)
		require.Less(t, last.X, to.X+to.W, "edge %d ends", i)
		require.Greater(t, e.Points[1].Y, first.Y, "edge %d does not leave downwards and arrive from above: %v", i, e.Points)
		require.Less(t, e.Points[len(e.Points)-2].Y, last.Y, "edge %d does not leave downwards and arrive from above: %v", i, e.Points)
		for j, q := range e.Points[1:] {
			p := e.Points[j]
			require.False(t, p.X != q.X && p.Y != q.Y, "edge %d segment %v-%v", i, p, q)
			require.True(t, inside(q.X, q.Y), "edge %d segment %v-%v", i, p, q)
			for n, b := range g.Blocks {
				require.False(t, min(p.X, q.X) < b.X+b.W && max(p.X, q.X) > b.X && min(p.Y, q.Y) < b.Y+b.H && max(p.Y, q.Y) > b.Y, "edge %d segment %v-%v crosses block %d %+v", i, p, q, n, b)
			}
		}
	}
}

// geometry is everything the layout sets.
func geometry(g *CFG) string { return fmt.Sprint(g.W, g.H, g.Blocks, g.Edges) }

func TestCFGLayout(t *testing.T) {
	check := func(p *testProg, insn int) {
		t.Helper()
		g := p.graph(t, insn)
		checkLayout(t, g)
		want := geometry(g)
		require.Equal(t, want, geometry(p.graph(t, insn)), "two runs differ")
		require.NoError(t, layoutCFG(context.Background(), g), "laying out again")
		require.Equal(t, want, geometry(g), "laying out again")
	}
	for _, tc := range cfgShapes {
		check(newProg(t, tc.lines...), 0)
	}
	// The case v is reached from the first dispatch, through w, and jumps back to
	// the second one, which it is placed under.
	cases := newProg(t, opJne+" -> j1", opJmp+" -> j2", "j1: "+opJmpR, "w: "+opJmp+" -> v", "j2: "+opJmpR, "v: "+opJmp+" -> j2")
	cases.info.Funcs = []ELFRange{{testBase, testBase + cases.info.Sections[0].Size}}
	check(cases, 0)
	r := rand.New(rand.NewPCG(3, 4))
	for range 200 {
		p := randomProg(t, r)
		check(p, r.IntN(len(p.d.Insns)))
	}
}

func TestCFGLayoutSizes(t *testing.T) {
	p := newProg(t, "f: "+opNop, opCall+" -> 0x9000 <exit@plt>")
	p.d.Insns[0].Text = strings.Repeat("é", 2*maxCFGBlockCols)
	b := p.graph(t, 0).Blocks[0]
	// The label, two instructions and the exit; a long line is cut.
	assert.Equal(t, 4, b.H)
	assert.Equal(t, maxCFGBlockCols+2*CFGPadCols, b.W)
	p.d.Insns[0].Text = "nop"
	// "call <exit@plt>" and the exit are the longest, 15 runes rounded up to even.
	b = p.graph(t, 0).Blocks[0]
	assert.Equal(t, len("does not return")+1+2*CFGPadCols, b.W, "width")
}

func TestCFGBlockLines(t *testing.T) {
	for name, tc := range cfgShapes {
		g := newProg(t, tc.lines...).graph(t, 0)
		for i, b := range g.Blocks {
			widest, insns := 0, []int{}
			for j := range g.LineCount(i) {
				text, insn := g.Line(i, j)
				widest = max(widest, utf8.RuneCountInString(text))
				if insn >= 0 {
					insns = append(insns, insn)
				}
			}
			assert.Equal(t, g.LineCount(i), b.H, "%s block %d height", name, i)
			assert.Equal(t, (widest+1)&^1+2*CFGPadCols, b.W, "%s block %d width, its lines are %d wide", name, i, widest)
			if assert.Len(t, insns, b.Last-b.First+1, "%s block %d %d-%d shows instructions %v", name, i, b.First, b.Last, insns) {
				assert.Equal(t, b.First, insns[0], "%s block %d %d-%d shows instructions %v", name, i, b.First, b.Last, insns)
				assert.Equal(t, b.Last, insns[len(insns)-1], "%s block %d %d-%d shows instructions %v", name, i, b.First, b.Last, insns)
			}
		}
	}

	p := newProg(t, "f: "+opNop, opCall+" -> 0x9000 <exit@plt>")
	p.d.Insns[0].Text = strings.Repeat("é", 2*maxCFGBlockCols)
	g := p.graph(t, 0)
	var got []string
	for j := range g.LineCount(0) {
		text, insn := g.Line(0, j)
		got = append(got, fmt.Sprintf("%d %s", insn, text))
	}
	want := []string{"-1 f", "0 " + strings.Repeat("é", maxCFGBlockCols), "1 call <exit@plt>", "-1 does not return"}
	assert.True(t, slices.Equal(got, want), "lines %q, want %q", got, want)
}

func TestCFGLayoutIrreducible(t *testing.T) {
	// The loop between a and b is entered at both.
	p := newProg(t, opJne+" -> b", "a: "+opNop, "b: "+opJne+" -> a", opRet)
	g := p.graph(t, 0)
	checkLayout(t, g)
	assert.Equal(t, 1, strings.Count(dump(g), "^"), "back edges: %s", dump(g))
}

// sharedExit is a chain of n blocks that each also jump to the last one.
// The last sweep is not always the best: this graph can be drawn without a
// crossing, and one more sweep brings two back.
func TestCFGLayoutCrossings(t *testing.T) {
	g := &CFG{Blocks: make([]CFGBlock, 11), insns: make([]Insn, 11)}
	for i := range g.Blocks {
		g.Blocks[i] = CFGBlock{First: i, Last: i}
	}
	for _, e := range [][2]int{{0, 2}, {0, 1}, {1, 4}, {2, 5}, {2, 8}, {3, 6}, {3, 9}, {4, 5}, {5, 6}, {6, 9}, {6, 8}, {7, 8}, {8, 10}, {9, 10}} {
		g.Edges = append(g.Edges, CFGEdge{From: e[0], To: e[1]})
	}
	l := &cfgLayout{ctx: t.Context(), g: g}
	for _, phase := range []func() error{l.size, l.layer, l.order} {
		require.NoError(t, phase())
	}
	pos := make([]int, len(l.nodes))
	for _, layer := range l.layers {
		for p, v := range layer {
			pos[v] = p
		}
	}
	type link struct{ layer, from, to int }
	var links []link
	for v, n := range l.nodes {
		for _, to := range n.down {
			links = append(links, link{n.layer, pos[v], pos[to]})
		}
	}
	crossings := 0
	for i, a := range links {
		for _, b := range links[:i] {
			if a.layer == b.layer && (a.from-b.from)*(a.to-b.to) < 0 {
				crossings++
			}
		}
	}
	assert.Zero(t, crossings, "%v", l.layers)
}

func sharedExit(n int) *CFG {
	g := &CFG{Blocks: make([]CFGBlock, n)}
	for i := range g.Blocks {
		g.Blocks[i] = CFGBlock{First: i, Last: i}
		if i < n-1 {
			g.Edges = append(g.Edges, CFGEdge{From: i, To: n - 1, Kind: EdgeTaken}, CFGEdge{From: i, To: i + 1, Kind: EdgeNext})
		}
	}
	return g
}

// fan is a switch: one block leads to all others, and those to the last.
func fan(n int) *CFG {
	g := &CFG{Blocks: make([]CFGBlock, n), insns: make([]Insn, n)}
	for i := range g.Blocks {
		g.Blocks[i] = CFGBlock{First: i, Last: i}
		if i > 0 && i < n-1 {
			g.Edges = append(g.Edges, CFGEdge{From: 0, To: i}, CFGEdge{From: i, To: n - 1})
		}
	}
	return g
}

func TestCFGLayoutTime(t *testing.T) {
	for _, tc := range []struct {
		name  string
		graph func(n int) *CFG
		width int // at most
		// checked is the size of the graph that is also verified, which is too
		// slow for the largest ones.
		checked int
	}{
		// One lane serves every edge to the shared exit.
		{"chain", func(n int) *CFG { return chain(t, n).graph(t, 0) }, 100, 300},
		{"shared exit", sharedExit, 100, 300},
		{"fan", fan, 20 * maxCFGBlocks, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := tc.graph(maxCFGBlocks)
			require.Len(t, g.Blocks, maxCFGBlocks, "%d blocks", len(g.Blocks))
			start := time.Now()
			require.NoError(t, layoutCFG(context.Background(), g))
			assert.LessOrEqual(t, time.Since(start), time.Second)
			assert.LessOrEqual(t, g.W, tc.width, "width")
			g = tc.graph(tc.checked)
			require.NoError(t, layoutCFG(context.Background(), g))
			checkLayout(t, g)
		})
	}
	ctx := &cancelAfter{Context: context.Background(), n: 20}
	assert.ErrorIs(t, layoutCFG(ctx, sharedExit(maxCFGBlocks)), context.Canceled)
}

func TestCFGLayoutDetached(t *testing.T) {
	for name, lines := range map[string][]string{
		"returning": {"f: " + opJmpR, "a: 31 c0", opRet, "b: " + opRet},
		// The cases of an interpreter loop jump back to the dispatch.
		"looping": {"f: " + opNop, "top: " + opJmpR, "a: " + opJmp + " -> top", "b: " + opJmp + " -> f"},
		// A case that begins with a loop on itself.
		"self loop": {"f: " + opJmpR, "a: " + opJne + " -> a", opRet},
		// Two cases in a loop, the earlier one ending in an indirect jump.
		"cycle": {"f: " + opJmpR, "a: " + opJmpR, "b: " + opJmp + " -> a"},
		// A loop of two cases entered at neither.
		"latch": {"f: " + opJmpR, "a: " + opJne + " -> c", "b: " + opRet, "c: " + opJmp + " -> a"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProg(t, lines...)
			p.info.Symbols = p.info.Symbols[:1]
			for i := range p.d.Insns[1:] {
				p.d.Insns[1+i].Label = ""
			}
			p.info.Symbols[0].Func, p.info.Symbols[0].Size = true, p.info.Sections[0].Size
			g := p.graph(t, 0)
			checkLayout(t, g)
			jump := slices.IndexFunc(g.Blocks, func(b CFGBlock) bool { return b.Exit == exitUnknown })
			detached := 0
			for i, b := range g.Blocks {
				if !b.Detached {
					continue
				}
				detached++
				j := g.Blocks[jump]
				assert.GreaterOrEqual(t, b.Y, j.Y+j.H, "block %d at %d is not below the jump at %d", i, b.Y, j.Y)
				assert.False(t, slices.ContainsFunc(g.Edges, func(e CFGEdge) bool { return e.From == jump && e.To == i }), "edge from the jump to block %d", i)
			}
			// Every block but the jump's is detached.
			assert.NotZero(t, detached, "detached blocks: %s", dump(g))
			assert.Equal(t, len(g.Blocks)-1-jump, detached, "detached blocks: %s", dump(g))
		})
	}
}
