//go:build linux

package toolchain

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// xrefSrc: f is called twice, jumped to once and its address taken once.
const xrefSrc = `.intel_syntax noprefix
.globl _start
_start:
	call f
	call f
	lea rax, [rip+f]
	jmp f
f:
	syscall
	ret
`

// indexOf returns the index of the n-th instruction whose text starts with prefix.
func indexOf(t *testing.T, d *Disassembly, prefix string, n int) int {
	t.Helper()
	for i, in := range d.Insns {
		if strings.HasPrefix(in.Text, prefix) {
			if n == 0 {
				return i
			}
			n--
		}
	}
	require.FailNow(t, fmt.Sprintf("no instruction %q in %+v", prefix, d.Insns))
	return 0
}

func TestXrefs(t *testing.T) {
	d := disasm(t, buildExe(t, xrefSrc), DisasmOptions{Syntax: "intel"})
	f := byLabel(t, d, "f")
	want := []Xref{
		{indexOf(t, d, "call", 0), XrefCall},
		{indexOf(t, d, "call", 1), XrefCall},
		{indexOf(t, d, "lea", 0), XrefData},
		{indexOf(t, d, "jmp", 0), XrefJump},
	}
	got := d.XrefsTo(f.Addr, f.Section)
	require.True(t, slices.Equal(got, want), "XrefsTo(f) = %v, want %v", got, want)
	// A linked file has one address space: the section does not matter.
	require.Len(t, d.XrefsTo(f.Addr, 7), len(want), "XrefsTo with another section")
	for _, addr := range []uint64{0, f.Addr + 1, ^uint64(0)} {
		assert.Empty(t, d.XrefsTo(addr, 0), "XrefsTo(0x%x)", addr)
	}
}

func TestXrefsObjectSections(t *testing.T) {
	// Both sections start at 0 and each jumps to its own offset 0.
	d := disasm(t, buildObject(t, "a:\n\tjmp a\n.section .text2,\"ax\"\nb:\n\tnop\n\tjmp b\n"), DisasmOptions{})
	a, b := byLabel(t, d, "a"), byLabel(t, d, "b")
	for _, tt := range []struct {
		section int32
		from    int
	}{{a.Section, indexOf(t, d, "jmp", 0)}, {b.Section, indexOf(t, d, "jmp", 1)}} {
		got := d.XrefsTo(0, tt.section)
		assert.Equal(t, []Xref{{tt.from, XrefJump}}, got, "XrefsTo(0, %d) = %v, want from %d", tt.section, got, tt.from)
	}
}

// searchSrc encodes as: e8 (call f) | b8 3c 00 00 00 | 0f 05 | c3.
const searchSrc = `.intel_syntax noprefix
.globl _start
_start:
	call f
	mov eax, 60
	syscall
f:
	ret
`

func search(t *testing.T, d *Disassembly, query string, limit int) []int {
	t.Helper()
	hits, _, err := d.Search(t.Context(), query, limit)
	require.NoError(t, err, "Search(%q)", query)
	return hits
}

func TestSearchText(t *testing.T) {
	d := disasm(t, buildExe(t, searchSrc), DisasmOptions{Syntax: "intel"})
	call, mov, sys := indexOf(t, d, "call", 0), indexOf(t, d, "mov", 0), indexOf(t, d, "syscall", 0)
	for query, want := range map[string][]int{
		"call f":       {call},
		"SYSCALL":      {sys},
		"  Mov \t EAX": {mov},
		"eax mov":      nil, // tokens occur in order
		"zzz":          nil,
		"   ":          nil,
	} {
		got := search(t, d, query, 10)
		assert.True(t, slices.Equal(got, want), "Search(%q) = %v, want %v", query, got, want)
	}
	for limit, more := range map[int]bool{len(d.Insns) - 1: true, len(d.Insns): false} {
		// "??" matches every instruction.
		hits, got, err := d.Search(t.Context(), "hex:??", limit)
		assert.NoError(t, err)
		assert.Equal(t, more, got)
		assert.Len(t, hits, limit)
	}
}

func TestSearchBytes(t *testing.T) {
	d := disasm(t, buildExe(t, searchSrc), DisasmOptions{})
	mov, sys := indexOf(t, d, "mov", 0), indexOf(t, d, "syscall", 0)
	for query, want := range map[string][]int{
		"hex:0f 05":       {sys},
		"HEX:0F05":        {sys},
		"hex:00 0f 05 c3": {mov}, // starts inside mov and spans three
		"hex:b8 ?? 00":    {mov},
		"hex:05 c3 00":    nil,
		"hex:":            nil,
	} {
		got := search(t, d, query, 10)
		assert.True(t, slices.Equal(got, want), "Search(%q) = %v, want %v", query, got, want)
	}
	for _, query := range []string{"hex:0f 0", "hex:zz", "hex:?f"} {
		_, _, err := d.Search(t.Context(), query, 10)
		assert.Error(t, err, "Search(%q): no error", query)
	}
	// Bytes of different sections are not adjacent, whatever their addresses.
	o := disasm(t, buildObject(t, "\tnop\n.section .text2,\"ax\"\n\tret\n"), DisasmOptions{})
	assert.Empty(t, search(t, o, "hex:90 c3", 10), "matched across sections")
}

func TestSearchCancelled(t *testing.T) {
	d := disasm(t, buildExe(t, searchSrc), DisasmOptions{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, query := range []string{"ret", "hex:c3"} {
		_, _, err := d.Search(ctx, query, 10)
		assert.ErrorIs(t, err, context.Canceled, "Search(%q) err", query)
	}
}

func TestSymbolNote(t *testing.T) {
	for _, tt := range []struct{ text, symbol, want string }{
		{"ret", "", ""},
		{"call 401000 <f>", "f", ""},
		{"call 401000 <std::f<int>>", "std::f<int>", ""},
		{"mov eax,DWORD PTR [rip+0x0]", "f", "<f>"},
		// A relocation may name a symbol that only ends the one in the text.
		{"call 5 <my_exit>", "exit", "<exit>"},
	} {
		in := Insn{Text: tt.text, Symbol: tt.symbol}
		assert.Equal(t, tt.want, in.SymbolNote(), "%q naming %q", tt.text, tt.symbol)
	}
}

// scanImportUse is what ImportUse answers, found by looking at every
// instruction.
func scanImportUse(d *Disassembly, info *ELFInfo, name string) (int, bool) {
	other := -1
	for i := range d.Insns {
		in := &d.Insns[i]
		slot := ""
		if in.HasRef {
			slot, _ = info.ImportAt(in.Ref)
		}
		if in.HasTarget && in.Symbol == name+"@plt" || strings.HasPrefix(in.Text, "call") && slot == name {
			return i, true
		}
		if slot == name && other < 0 {
			other = i
		}
	}
	return max(other, 0), other >= 0
}

func TestImportUse(t *testing.T) {
	slots := &ELFInfo{imports: map[uint64]string{0x3fc0: "puts", 0x3fc8: "exit", 0x3fd0: "exit", 0x3fd8: "environ", 0x3fe0: "unused"}}
	d := &Disassembly{Sections: []string{".text"}, Insns: []Insn{
		{Addr: 0, Text: "jmp *0x3fc0", Ref: 0x3fc0, HasRef: true}, // the stub of puts
		{Addr: 1, Text: "mov 0x3fd8,%rax", Ref: 0x3fd8, HasRef: true},
		{Addr: 2, Text: "jmp 0", Target: 0, HasTarget: true, Symbol: "puts@plt"},
		{Addr: 3, Text: "call 0", Target: 0, HasTarget: true, Symbol: "puts@plt"},
		{Addr: 4, Text: "call *0x3fd0", Ref: 0x3fd0, HasRef: true},
		{Addr: 5, Text: "call *0x3fc8", Ref: 0x3fc8, HasRef: true},
	}}
	d.buildXrefs(false)
	for name, want := range map[string]int{"puts": 2, "exit": 4, "environ": 1, "unused": -1, "absent": -1} {
		got, ok := d.ImportUse(slots, name)
		assert.Equal(t, want >= 0, ok, name)
		assert.Equal(t, max(want, 0), got, name)
	}
}

func TestImportUseMatchesScan(t *testing.T) {
	exe, err := exec.LookPath("objdump")
	if err != nil {
		t.Skip("objdump not installed")
	}
	info, err := ReadELFInfo(exe)
	require.NoError(t, err)
	d := disasm(t, exe, DisasmOptions{})
	if len(info.Imports) == 0 {
		t.Skip("static objdump")
	}
	for _, name := range info.Imports {
		want, wantOK := scanImportUse(d, info, name)
		got, ok := d.ImportUse(info, name)
		assert.Equal(t, wantOK, ok, name)
		assert.Equal(t, want, got, name)
	}
}
