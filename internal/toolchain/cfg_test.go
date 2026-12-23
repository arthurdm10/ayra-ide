package toolchain

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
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
				if err != nil {
					t.Fatal(err)
				}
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
			if err != nil {
				t.Fatalf("unknown target %q", target)
			}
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
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := g.BlockAt(insn); !ok {
		t.Fatalf("graph does not contain instruction %d: %s", insn, dump(g))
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
	if got := dump(g); got != want {
		t.Errorf("graph = %q, want %q", got, want)
	}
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
			if got := p.graph(t, 0).Blocks[0].Exit; got != tc.want {
				t.Errorf("exit = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("gap", func(t *testing.T) {
		p := newProg(t, opNop, opRet)
		p.d.Insns[1].Addr += 4
		p.info.Sections[0].Size += 4
		if got := p.graph(t, 0).Blocks[0].Exit; got != "runs off the end" {
			t.Errorf("exit = %q", got)
		}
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
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := classify(&Insn{Opcodes: tc.opcodes, Text: text, Size: uint8(len(b))}, 64); got != tc.want {
				t.Errorf("%s %q: flow %d, want %d", tc.opcodes, text, got, tc.want)
			}
		}
	}
}

func TestBranchTargetPrefixes(t *testing.T) {
	for _, text := range []string{"addr32 call 0x10", "ds jmp 0x10", "cs je  0x10", "repz jmp 0x10"} {
		if target, ok := branchTarget(text); !ok || target != 0x10 {
			t.Errorf("branchTarget(%q) = %#x, %v", text, target, ok)
		}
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
			if g.Blocks[0].Exit != tc.want {
				t.Errorf("graph = %q, want exit %q", dump(g), tc.want)
			}
		})
	}
	// The jump into the block is found after the block was walked, then before.
	late := newProg(t, opJne+" -> x", opMov, "l: "+opSys, opRet, "x: "+opJmp+" -> y", "y: "+opJmp+" -> l")
	late.symbol("l").Global = false
	checkDump(t, late.graph(t, 0), "0-0 1-1 2-3[returns] 4-4 5-5 | 0>3T 0>1N 1>2N 3>4J 4>2J")
	early := newProg(t, opJne+" -> l", opMov, "l: "+opSys, opRet)
	checkDump(t, early.graph(t, 0), "0-0 1-1 2-3[returns] | 0>2T 0>1N 1>2N")
}

func TestControlFlowWindowEdges(t *testing.T) {
	p := newProg(t, opNop, opJne+" -> 0x9000", opNop, opRet)
	// The window starts 16 bytes into its section, with no symbol to go by.
	p.info.Sections[0].Addr -= 16
	p.info.Sections[0].Size += 16
	p.info.Entry = 0
	if g := p.graph(t, 2); g.Name != "0x1003" || g.Blocks[0].First != 2 {
		t.Errorf("name %q, graph %q: a start was invented", g.Name, dump(g))
	}

	cut := newProg(t, "f: "+opNop, opNop)
	cut.info.Sections[0].Size += 16
	if got := cut.graph(t, 0).Blocks[0].Exit; got != "continues at 0x1002, not loaded" {
		t.Errorf("exit = %q", got)
	}
	// Without section headers only Truncated tells the two apart.
	cut.info.Sections = nil
	cut.d.Truncated = true
	if got := cut.graph(t, 0).Blocks[0].Exit; got != "continues at 0x1002, not loaded" {
		t.Errorf("exit = %q", got)
	}
}

func TestControlFlowLocalLabels(t *testing.T) {
	p := newProg(t, "f: "+opNop, "again: "+opNop, opJne+" -> again", opRet)
	for i := range p.d.Insns {
		g := p.graph(t, i)
		if g.Name != "f" {
			t.Errorf("from %d: name %q", i, g.Name)
		}
		checkDump(t, g, "0-0 1-2 3-3[returns] | 0>1N 1>1T^ 1>2N")
	}
}

func TestControlFlowGetPC(t *testing.T) {
	p := newProg(t, "f: "+opCall+" -> next", "next: 5b", opRet)
	g := p.graph(t, 2)
	if g.Name != "f" {
		t.Errorf("name %q", g.Name)
	}
	checkDump(t, g, "0-2[returns] |")
}

func TestControlFlowUnreachable(t *testing.T) {
	p := newProg(t, "f: "+opJmpR, "c: "+opNop, opRet)
	if g := p.graph(t, 2); g.Name != "c" {
		t.Errorf("name %q, want c: %s", g.Name, dump(g))
	}

	p = newProg(t, "start: "+opRet, "g: "+opNop, "g.loop: "+opNop, opJne+" -> g.loop", opRet)
	g := p.graph(t, 3)
	if g.Name != "g" {
		t.Errorf("name %q, want g: %s", g.Name, dump(g))
	}

	p = newProg(t, opRet, opNop, opRet)
	g = p.graph(t, 2)
	if g.Name != "0x1002" || g.Blocks[0].First != 2 {
		t.Errorf("name %q: %s", g.Name, dump(g))
	}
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
	if err != nil {
		t.Fatal(err)
	}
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
		if g.Name != "f" {
			t.Errorf("name %q", g.Name)
		}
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
			if addr, ok := InferredMain(p.d, p.info); addr != tc.want || ok != tc.ok {
				t.Errorf("InferredMain = %#x, %v, want %#x, %v", addr, ok, tc.want, tc.ok)
			}
		})
	}
	p := newProg(t, lea...)
	p.info.imports = imports
	if g := p.graph(t, 2); g.Name != "main (inferred)" || g.Blocks[0].First != 2 {
		t.Errorf("name %q: %s", g.Name, dump(g))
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
	p := chain(t, 2000)
	g := p.graph(t, 0)
	if len(g.Blocks) != maxCFGBlocks || !g.Partial || g.Name != "f" || g.Blocks[maxCFGBlocks-1].Exit != "not shown" {
		t.Errorf("blocks %d, partial %v, name %q, last exit %q", len(g.Blocks), g.Partial, g.Name, g.Blocks[len(g.Blocks)-1].Exit)
	}
	const sel = 1499
	g = p.graph(t, sel)
	want := fmt.Sprintf("f+0x%x", sel*2)
	if len(g.Blocks) != maxCFGBlocks || !g.Partial || g.Name != want {
		t.Errorf("blocks %d, partial %v, name %q, want %q", len(g.Blocks), g.Partial, g.Name, want)
	}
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
			if again := p.graph(t, i); dump(again) != dump(g) {
				t.Fatalf("two runs differ: %q, %q", dump(g), dump(again))
			}
			for _, e := range g.Edges {
				if e.From < 0 || e.From >= len(g.Blocks) || e.To < 0 || e.To >= len(g.Blocks) {
					t.Fatalf("edge out of range: %s", dump(g))
				}
			}
		}
	}
}

func TestControlFlowUnsupported(t *testing.T) {
	p := newProg(t, opRet)
	p.info.Machine = "EM_AARCH64"
	if _, err := ControlFlow(context.Background(), p.d, p.info, 0); !errors.Is(err, ErrCFGUnsupported) {
		t.Errorf("err = %v", err)
	}
	p.info.Machine = "EM_X86_64"
	if _, err := ControlFlow(context.Background(), p.d, p.info, 1); err == nil {
		t.Error("no error for an instruction index out of range")
	}
}

func TestControlFlowCancelled(t *testing.T) {
	p := chain(t, 10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ControlFlow(ctx, p.d, p.info, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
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
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("took %v", took)
	}
	checkDump(t, g, "0-100000[returns] |")

	// The first calls precede the walk, so this only returns an error if the
	// walk of the single block asks too.
	ctx := &cancelAfter{Context: context.Background(), n: 3}
	// Without the layout, which asks too.
	b := &cfgBuilder{ctx: ctx, d: p.d, info: p.info, mode: 64, main: -1}
	if _, err := b.graphFor(0); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// checkLayout verifies what a drawing relies on: blocks apart, orthogonal edges
// that join their own blocks and cross no block, and everything inside W×H.
func checkLayout(t *testing.T, g *CFG) {
	t.Helper()
	inside := func(x, y int) bool { return x >= 0 && x <= g.W && y >= 0 && y <= g.H }
	for i, a := range g.Blocks {
		if a.W <= 0 || a.H <= 0 || !inside(a.X, a.Y) || !inside(a.X+a.W, a.Y+a.H) {
			t.Fatalf("block %d %+v outside %d×%d", i, a, g.W, g.H)
		}
		for j, b := range g.Blocks[:i] {
			if a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H {
				t.Fatalf("blocks %d %+v and %d %+v overlap", j, b, i, a)
			}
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
			t.Fatalf("block %d at %d is not below the jump %+v: %s", i, b.Y, g.Blocks[near], dump(g))
		}
	}
	for i, e := range g.Edges {
		if len(e.Points) < 2 {
			t.Fatalf("edge %d has %d points", i, len(e.Points))
		}
		from, to := g.Blocks[e.From], g.Blocks[e.To]
		first, last := e.Points[0], e.Points[len(e.Points)-1]
		if first.Y != from.Y+from.H || first.X <= from.X || first.X >= from.X+from.W {
			t.Fatalf("edge %d starts at %v, not under %+v", i, first, from)
		}
		if last.Y != to.Y || last.X <= to.X || last.X >= to.X+to.W {
			t.Fatalf("edge %d ends at %v, not on %+v", i, last, to)
		}
		if e.Points[1].Y <= first.Y || e.Points[len(e.Points)-2].Y >= last.Y {
			t.Fatalf("edge %d does not leave downwards and arrive from above: %v", i, e.Points)
		}
		for j, q := range e.Points[1:] {
			p := e.Points[j]
			if p.X != q.X && p.Y != q.Y || !inside(q.X, q.Y) {
				t.Fatalf("edge %d segment %v-%v", i, p, q)
			}
			for n, b := range g.Blocks {
				if min(p.X, q.X) < b.X+b.W && max(p.X, q.X) > b.X && min(p.Y, q.Y) < b.Y+b.H && max(p.Y, q.Y) > b.Y {
					t.Fatalf("edge %d segment %v-%v crosses block %d %+v", i, p, q, n, b)
				}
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
		if got := geometry(p.graph(t, insn)); got != want {
			t.Fatalf("two runs differ:\n%s\n%s", want, got)
		}
		if err := layoutCFG(context.Background(), g); err != nil || geometry(g) != want {
			t.Fatalf("laying out again (%v) differs:\n%s\n%s", err, want, geometry(g))
		}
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
	if b.H != 4 || b.W != maxCFGBlockCols+2*CFGPadCols {
		t.Errorf("size %d×%d", b.W, b.H)
	}
	p.d.Insns[0].Text = "nop"
	// "call <exit@plt>" and the exit are the longest, 15 runes rounded up to even.
	if b = p.graph(t, 0).Blocks[0]; b.W != len("does not return")+1+2*CFGPadCols {
		t.Errorf("width %d", b.W)
	}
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
			if b.H != g.LineCount(i) || b.W != (widest+1)&^1+2*CFGPadCols {
				t.Errorf("%s block %d is %d×%d, its %d lines are %d wide", name, i, b.W, b.H, g.LineCount(i), widest)
			}
			if len(insns) != b.Last-b.First+1 || insns[0] != b.First || insns[len(insns)-1] != b.Last {
				t.Errorf("%s block %d %d-%d shows instructions %v", name, i, b.First, b.Last, insns)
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
	if !slices.Equal(got, want) {
		t.Errorf("lines %q, want %q", got, want)
	}
}

func TestCFGLayoutIrreducible(t *testing.T) {
	// The loop between a and b is entered at both.
	p := newProg(t, opJne+" -> b", "a: "+opNop, "b: "+opJne+" -> a", opRet)
	g := p.graph(t, 0)
	checkLayout(t, g)
	if n := strings.Count(dump(g), "^"); n != 1 {
		t.Errorf("%d back edges: %s", n, dump(g))
	}
}

// sharedExit is a chain of n blocks that each also jump to the last one.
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

func TestCFGLayoutTime(t *testing.T) {
	chained := chain(t, maxCFGBlocks).graph(t, 0)
	for name, g := range map[string]*CFG{"chain": chained, "shared exit": sharedExit(maxCFGBlocks)} {
		t.Run(name, func(t *testing.T) {
			if len(g.Blocks) != maxCFGBlocks {
				t.Fatalf("%d blocks", len(g.Blocks))
			}
			start := time.Now()
			if err := layoutCFG(context.Background(), g); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(start); took > time.Second {
				t.Errorf("took %v", took)
			}
			checkLayout(t, g)
			// One lane serves every edge to the shared exit.
			if g.W > 100 {
				t.Errorf("width %d", g.W)
			}
		})
	}
	ctx := &cancelAfter{Context: context.Background(), n: 20}
	if err := layoutCFG(ctx, sharedExit(maxCFGBlocks)); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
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
				if j := g.Blocks[jump]; b.Y < j.Y+j.H {
					t.Errorf("block %d at %d is not below the jump at %d", i, b.Y, j.Y)
				}
				if slices.ContainsFunc(g.Edges, func(e CFGEdge) bool { return e.From == jump && e.To == i }) {
					t.Errorf("edge from the jump to block %d", i)
				}
			}
			// Every block but the jump's is detached.
			if detached == 0 || detached != len(g.Blocks)-1-jump {
				t.Errorf("%d detached blocks: %s", detached, dump(g))
			}
		})
	}
}
