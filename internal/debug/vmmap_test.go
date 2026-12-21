package debug

import (
	"encoding/binary"
	"testing"
)

var testMaps = []ProcMap{
	{Start: 0x401000, End: 0x402000, Perms: "r-xp", Path: "/prog"},
	{Start: 0x402000, End: 0x403000, Perms: "r--p", Path: "/prog"},
	{Start: 0x403000, End: 0x404000, Perms: "rw-p", Path: "/prog"},
	{Start: 0x7ffffffde000, End: 0x7ffffffff000, Perms: "rw-p", Path: "[stack]"},
}

func TestTelescopePointerAndClassify(t *testing.T) {
	maps := testMaps

	if got := ClassifyPointer(0x401010, maps); got != "code" {
		t.Errorf("code ptr class = %q, want code", got)
	}
	if got := ClassifyPointer(0x402010, maps); got != "rodata" {
		t.Errorf("rodata ptr class = %q, want rodata", got)
	}
	if got := ClassifyPointer(0x403010, maps); got != "data" {
		t.Errorf("data ptr class = %q, want data", got)
	}
	if got := ClassifyPointer(0x7fffffffe000, maps); got != "stack" {
		t.Errorf("stack ptr class = %q, want stack", got)
	}
	if got := ClassifyPointer(0x1234, maps); got != "" {
		t.Errorf("unmapped ptr class = %q, want empty", got)
	}

	mem := map[uint64][]byte{
		0x403000: makeQword(0x402000),
		0x402000: []byte("hello world\x00\x00\x00\x00\x00"),
		0x403010: makeQword(0x403018),
		0x403018: makeQword(0x403010), // cycle
	}
	read := func(addr uint64, n int) ([]byte, bool) {
		b, ok := mem[addr]
		return b, ok
	}
	resolve := func(addr uint64) string {
		if addr == 0x402000 {
			return "greeting"
		}
		return ""
	}
	class, chain := TelescopePointer(0x403000, maps, read, resolve)
	if class != "data" {
		t.Fatalf("class = %q, want data", class)
	}
	if len(chain) != 1 || chain[0].Symbol != "greeting" || chain[0].ASCII != "hello world" {
		t.Fatalf("unexpected chain: %+v", chain)
	}

	_, cyc := TelescopePointer(0x403010, maps, read, resolve)
	if len(cyc) > 2 {
		t.Fatalf("cyclic chain did not terminate within maxDepth=2: %+v", cyc)
	}
}

func TestTelescopePointerEdgeCases(t *testing.T) {
	// A pointer whose low bytes happen to be printable ASCII followed by NUL
	// (0x402041 = "A @") is still a pointer, not text.
	mem := map[uint64][]byte{
		0x403000: makeQword(0x402041),
		0x402041: []byte("tail\x00\x00\x00\x00"),
		// A newline-terminated string keeps its printable prefix.
		0x402100: []byte("Hello, world!\nXXXXXXXXXXXXXXXXXX"),
	}
	var sizes []int
	read := func(addr uint64, n int) ([]byte, bool) {
		sizes = append(sizes, n)
		b, ok := mem[addr]
		return b, ok
	}
	none := func(uint64) string { return "" }

	_, chain := TelescopePointer(0x403000, testMaps, read, none)
	if len(chain) != 1 || chain[0].Address != 0x402041 || chain[0].ASCII != "tail" {
		t.Fatalf("pointer with printable low bytes mis-read as text: %+v", chain)
	}

	_, chain = TelescopePointer(0x402100, testMaps, read, none)
	if len(chain) != 1 || chain[0].Address != 0x402100 || chain[0].ASCII != "Hello, world!" {
		t.Fatalf("direct string pointer chain = %+v, want one hop with prefix %q", chain, "Hello, world!")
	}

	// Reads never run past the end of the containing mapping.
	sizes = nil
	TelescopePointer(0x7ffffffff000-12, testMaps, read, none)
	if len(sizes) == 0 || sizes[0] != 12 {
		t.Fatalf("read sizes = %v, want first read clamped to the 12 bytes left in [stack]", sizes)
	}

	// Code pointers and unmapped values are not dereferenced.
	if class, chain := TelescopePointer(0x401010, testMaps, read, none); class != "code" || chain != nil {
		t.Fatalf("code pointer = %q %+v, want class code and no chain", class, chain)
	}
	if class, chain := TelescopePointer(0x1234, testMaps, read, none); class != "" || chain != nil {
		t.Fatalf("unmapped = %q %+v, want empty", class, chain)
	}

	// nil resolve is accepted without panicking for direct-string and multi-hop pointers.
	if class, chain := TelescopePointer(0x402100, testMaps, read, nil); class != "rodata" || len(chain) != 1 || chain[0].ASCII != "Hello, world!" {
		t.Fatalf("direct string with nil resolve = %q %+v", class, chain)
	}
	if class, chain := TelescopePointer(0x403000, testMaps, read, nil); class != "data" || len(chain) != 1 || chain[0].Address != 0x402041 {
		t.Fatalf("multi-hop with nil resolve = %q %+v", class, chain)
	}
}

func TestStackSlotTelescopeText(t *testing.T) {
	cases := []struct {
		name string
		slot StackSlot
		want string
	}{
		{"plain integer", StackSlot{Value: 5}, ""},
		{"class only", StackSlot{Value: 0x7ffe0000, Class: "stack"}, " [stack]"},
		{"hop to string", StackSlot{Value: 0x403000, Class: "data", Chain: []TelescopeHop{
			{Address: 0x402000, Symbol: "greeting", ASCII: "hello"},
		}}, ` [data] → 0x402000 <greeting> "hello"`},
		{"direct string", StackSlot{Value: 0x402000, Class: "rodata", Chain: []TelescopeHop{
			{Address: 0x402000, ASCII: "hello"},
		}}, ` [rodata] → "hello"`},
		{"two hops", StackSlot{Value: 0x403000, Class: "data", Chain: []TelescopeHop{
			{Address: 0x403010}, {Address: 0x401000, Symbol: "main"},
		}}, " [data] → 0x403010 → 0x401000 <main>"},
	}
	for _, tc := range cases {
		if got := tc.slot.TelescopeText(); got != tc.want {
			t.Errorf("%s: TelescopeText() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func makeQword(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}
