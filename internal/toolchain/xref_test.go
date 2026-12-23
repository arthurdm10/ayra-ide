//go:build linux

package toolchain

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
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
	t.Fatalf("no instruction %q in %+v", prefix, d.Insns)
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
	if got := d.XrefsTo(f.Addr, f.Section); !slices.Equal(got, want) {
		t.Fatalf("XrefsTo(f) = %v, want %v", got, want)
	}
	// A linked file has one address space: the section does not matter.
	if got := d.XrefsTo(f.Addr, 7); len(got) != len(want) {
		t.Fatalf("XrefsTo with another section = %v", got)
	}
	for _, addr := range []uint64{0, f.Addr + 1, ^uint64(0)} {
		if got := d.XrefsTo(addr, 0); len(got) != 0 {
			t.Errorf("XrefsTo(0x%x) = %v", addr, got)
		}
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
		if got := d.XrefsTo(0, tt.section); !slices.Equal(got, []Xref{{tt.from, XrefJump}}) {
			t.Errorf("XrefsTo(0, %d) = %v, want from %d", tt.section, got, tt.from)
		}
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
	if err != nil {
		t.Fatalf("Search(%q): %v", query, err)
	}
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
		if got := search(t, d, query, 10); !slices.Equal(got, want) {
			t.Errorf("Search(%q) = %v, want %v", query, got, want)
		}
	}
	for limit, more := range map[int]bool{len(d.Insns) - 1: true, len(d.Insns): false} {
		// "??" matches every instruction.
		hits, got, err := d.Search(t.Context(), "hex:??", limit)
		if err != nil || got != more || len(hits) != limit {
			t.Errorf("limit %d: %d hits, more=%v, err=%v", limit, len(hits), got, err)
		}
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
		if got := search(t, d, query, 10); !slices.Equal(got, want) {
			t.Errorf("Search(%q) = %v, want %v", query, got, want)
		}
	}
	for _, query := range []string{"hex:0f 0", "hex:zz", "hex:?f"} {
		if _, _, err := d.Search(t.Context(), query, 10); err == nil {
			t.Errorf("Search(%q): no error", query)
		}
	}
	// Bytes of different sections are not adjacent, whatever their addresses.
	o := disasm(t, buildObject(t, "\tnop\n.section .text2,\"ax\"\n\tret\n"), DisasmOptions{})
	if got := search(t, o, "hex:90 c3", 10); len(got) != 0 {
		t.Errorf("matched across sections: %v", got)
	}
}

func TestSearchCancelled(t *testing.T) {
	d := disasm(t, buildExe(t, searchSrc), DisasmOptions{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, query := range []string{"ret", "hex:c3"} {
		if _, _, err := d.Search(ctx, query, 10); !errors.Is(err, context.Canceled) {
			t.Errorf("Search(%q) err = %v", query, err)
		}
	}
}
