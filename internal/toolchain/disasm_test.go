package toolchain

import (
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const objHead = "\nDisassembly of section .text:\n\n0000000000401000 <_start>:\n"

func allSymbols(string, uint64) bool { return true }

func parseString(t *testing.T, s string, isSymbol func(string, uint64) bool) ([]string, []Insn) {
	t.Helper()
	sections, insns, truncated, err := parseObjdump(strings.NewReader(s), 1<<20, isSymbol)
	if err != nil || truncated {
		t.Fatalf("parseObjdump: truncated=%v err=%v", truncated, err)
	}
	return sections, insns
}

func TestParseObjdump(t *testing.T) {
	type want struct {
		text, symbol      string
		target, ref       uint64
		hasTarget, hasRef bool
	}
	tests := []struct {
		line string
		want want
	}{
		{"  401012:\te8 00 00 00 00       \tcall   401017 <f>", want{text: "call   401017 <f>", target: 0x401017, hasTarget: true, symbol: "f"}},
		{"  401012:\te8 00 00 00 00       \tcall   0x401017", want{text: "call   0x401017", target: 0x401017, hasTarget: true}},
		{"  401000:\teb 01                \tjmp    401003 <odd name>+0x1>", want{text: "jmp    401003 <odd name>+0x1>", target: 0x401003, hasTarget: true, symbol: "odd name>+0x1"}},
		{"  401003:\te2 fb                \tloop   401000 <_start>", want{text: "loop   401000 <_start>", target: 0x401000, hasTarget: true, symbol: "_start"}},
		{"  401005:\t48 8d 35 24 20 00 00 \tlea    rsi,[rip+0x2024]        # 403030 <msg>", want{text: "lea    rsi,[rip+0x2024]", ref: 0x403030, hasRef: true, symbol: "msg"}},
		{"  401000:\tb8 3c 00 00 00       \tmov    eax,0x3c", want{text: "mov    eax,0x3c"}},
		{"  401000:\t68 00 10 40 00       \tpush   0x401000", want{text: "push   0x401000"}},
		{"  401000:\t3e ff e1             \tnotrack jmp rcx", want{text: "notrack jmp rcx"}},
		{"  401000:\tff 15 5f 30 00 00    \tcall   QWORD PTR [rip+0x305f]        # 9f70 <memcpy@GLIBC_2.14>", want{text: "call   QWORD PTR [rip+0x305f]", ref: 0x9f70, hasRef: true, symbol: "memcpy@GLIBC_2.14"}},
		{"  12:\te8 00 00 00 00       \tcall   17 <f>\t13: R_X86_64_PLT32\tputs-0x4", want{text: "call   17 <f>", symbol: "puts"}},
		{"  401005:\t06                   \t(bad)", want{text: "(bad)"}},
		{"  401000:\te8 00 00 00 00       \tcallq  401005 <f>", want{text: "callq  401005 <f>", target: 0x401005, hasTarget: true, symbol: "f"}},
		{"  401000:\tf2 e9 00 00 00 00    \tbnd jmp 401006", want{text: "bnd jmp 401006", target: 0x401006, hasTarget: true}},
	}
	for _, tt := range tests {
		_, insns := parseString(t, objHead+tt.line+"\n", allSymbols)
		if len(insns) != 1 {
			t.Errorf("%q: %d instructions", tt.line, len(insns))
			continue
		}
		in := insns[0]
		got := want{in.Text, in.Symbol, in.Target, in.Ref, in.HasTarget, in.HasRef}
		if got != tt.want {
			t.Errorf("%q:\n got %+v\nwant %+v", tt.line, got, tt.want)
		}
		opcodes := strings.TrimSpace(strings.Split(tt.line, "\t")[1])
		if in.Opcodes != opcodes || int(in.Size) != len(strings.Fields(opcodes)) {
			t.Errorf("%q: opcodes %q size %d", tt.line, in.Opcodes, in.Size)
		}
	}
}

func TestParseObjdumpLabelsAndSections(t *testing.T) {
	sections, insns := parseString(t, objHead+
		"  401000:\t90\tnop\n  401001:\t90\tnop\n"+
		"\nDisassembly of section .text2:\n\n0000000000402000 <g>:\n  402000:\t90\tnop\n  402001:\t90\tnop\n", allSymbols)
	if !slices.Equal(sections, []string{".text", ".text2"}) {
		t.Fatalf("sections = %q", sections)
	}
	var got []string
	for _, in := range insns {
		got = append(got, fmt.Sprintf("%x/%d/%s", in.Addr, in.Section, in.Label))
	}
	want := []string{"401000/0/_start", "401001/0/", "402000/1/g", "402001/1/"}
	if !slices.Equal(got, want) {
		t.Fatalf("insns = %q, want %q", got, want)
	}
}

func TestParseObjdumpDropsNonSymbolHeadings(t *testing.T) {
	_, insns := parseString(t, "Disassembly of section .text:\n"+
		"0000000000401000 <.text>:\n  401000:\t90\tnop\n"+
		"0000000000401001 <.data+0x1000>:\n  401001:\t90\tnop\n"+
		"0000000000401002 <_start+0x5>:\n  401002:\t90\tnop\n"+
		"0000000000401003 <odd name>>:\n  401003:\t90\tnop\n",
		func(name string, addr uint64) bool { return name == "odd name>" && addr == 0x401003 })
	var got []string
	for _, in := range insns {
		got = append(got, in.Label)
	}
	if want := []string{"", "", "", "odd name>"}; !slices.Equal(got, want) {
		t.Fatalf("labels = %q, want %q", got, want)
	}
}

func TestParseObjdumpLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString(objHead)
	limit := 0
	for i := range 100 {
		if i == 50 {
			limit = b.Len() + 10
		}
		fmt.Fprintf(&b, "  %x:\t90                   \tnop\n", 0x401000+i)
	}
	_, insns, truncated, err := parseObjdump(strings.NewReader(b.String()), int64(limit), allSymbols)
	if err != nil || !truncated || len(insns) != 50 {
		t.Fatalf("len=%d truncated=%v err=%v, want 50 true nil", len(insns), truncated, err)
	}
	// A limit equal to the input size cuts nothing.
	_, insns, truncated, err = parseObjdump(strings.NewReader(b.String()), int64(b.Len()), allSymbols)
	if err != nil || truncated || len(insns) != 100 {
		t.Fatalf("len=%d truncated=%v err=%v, want 100 false nil", len(insns), truncated, err)
	}
}

func TestParseObjdumpSkipsHugeLine(t *testing.T) {
	_, insns := parseString(t, objHead+"  401000:\t90\tnop\n  401001:\t90\t"+
		strings.Repeat("a", 100<<10)+"\n  401002:\t90\tnop\n", allSymbols)
	if len(insns) != 2 || insns[0].Addr != 0x401000 || insns[1].Addr != 0x401002 {
		t.Fatalf("insns = %+v", insns)
	}
}

func TestParseObjdumpSanitizes(t *testing.T) {
	_, insns := parseString(t, "Disassembly of section .te\x1bxt:\n0000000000401000 <a\x1b[31mb\u202ec>:\n"+
		"  401000:\te8 00 00 00 00\tcall   401000 <a\x1b[31mb\u202ec>\n", allSymbols)
	in := insns[0]
	for _, s := range []string{in.Label, in.Text, in.Symbol} {
		if s == "" || strings.ContainsAny(s, "\x1b\u202e") {
			t.Errorf("unsanitized or empty: %q", s)
		}
	}
}

func TestFindOverlappingSections(t *testing.T) {
	d := &Disassembly{Sections: []string{"a", "b"}, Insns: []Insn{
		{Addr: 0, Size: 5}, {Addr: 5, Size: 1},
		{Addr: 0, Size: 5, Section: 1},
	}}
	tests := []struct {
		addr   uint64
		prefer int32
		want   int
		ok     bool
	}{
		{0, 1, 2, true},
		{0, -1, 0, true},
		{3, -1, 0, true},
		{5, 1, 1, true}, // only section 0 has it
		{6, -1, 0, false},
	}
	for _, tt := range tests {
		if got, ok := d.Find(tt.addr, tt.prefer); got != tt.want || ok != tt.ok {
			t.Errorf("Find(%d, %d) = %d, %v; want %d, %v", tt.addr, tt.prefer, got, ok, tt.want, tt.ok)
		}
	}
}

// repeatLines yields synthetic instruction lines without holding them all.
type repeatLines struct {
	addr uint64
	rest []byte
}

func (r *repeatLines) Read(p []byte) (int, error) {
	if len(r.rest) == 0 {
		r.rest = fmt.Appendf(r.rest[:0], "  %x:\t48 8b 05 00 10 00 00 \tmov    rax,QWORD PTR [rip+0x1000]        # %x <counter>\n", r.addr, r.addr+0x1007)
		r.addr += 7
	}
	n := copy(p, r.rest)
	r.rest = r.rest[n:]
	return n, nil
}

func TestDisassemblyHeapBudget(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	src := io.MultiReader(strings.NewReader(objHead), &repeatLines{addr: 0x401000})
	sections, insns, truncated, err := parseObjdump(src, 32<<20, allSymbols)
	// Disassemble also indexes the references, one per instruction here.
	d := &Disassembly{Sections: sections, Insns: insns}
	d.buildXrefs(false)
	runtime.GC()
	runtime.ReadMemStats(&after)
	if err != nil || !truncated || len(insns) == 0 {
		t.Fatalf("len=%d truncated=%v err=%v", len(insns), truncated, err)
	}
	used := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("%d instructions retain %d MiB", len(insns), used>>20)
	if used > 160<<20 {
		t.Errorf("retained %d MiB, budget is 160 MiB", used>>20)
	}
	runtime.KeepAlive(d)
}
