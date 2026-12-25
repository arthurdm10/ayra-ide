package debug

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testMaps = []ProcMap{
	{Start: 0x401000, End: 0x402000, Perms: "r-xp", Path: "/prog"},
	{Start: 0x402000, End: 0x403000, Perms: "r--p", Path: "/prog"},
	{Start: 0x403000, End: 0x404000, Perms: "rw-p", Path: "/prog"},
	{Start: 0x7ffffffde000, End: 0x7ffffffff000, Perms: "rw-p", Path: "[stack]"},
}

func TestTelescopePointerAndClassify(t *testing.T) {
	maps := testMaps

	got := ClassifyPointer(0x401010, maps)
	assert.Equal(t, "code", got, "code ptr class = %q, want code", got)
	got = ClassifyPointer(0x402010, maps)
	assert.Equal(t, "rodata", got, "rodata ptr class = %q, want rodata", got)
	got = ClassifyPointer(0x403010, maps)
	assert.Equal(t, "data", got, "data ptr class = %q, want data", got)
	got = ClassifyPointer(0x7fffffffe000, maps)
	assert.Equal(t, "stack", got, "stack ptr class = %q, want stack", got)
	assert.Empty(t, ClassifyPointer(0x1234, maps), "unmapped ptr class")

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
	require.Equal(t, "data", class, "class = %q, want data", class)
	require.Len(t, chain, 1, "unexpected chain")
	require.Equal(t, "greeting", chain[0].Symbol, "unexpected chain")
	require.Equal(t, "hello world", chain[0].ASCII, "unexpected chain")

	_, cyc := TelescopePointer(0x403010, maps, read, resolve)
	require.LessOrEqual(t, len(cyc), 2, "cyclic chain did not terminate within maxDepth=2: %+v", cyc)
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
	require.Len(t, chain, 1, "pointer with printable low bytes mis-read as text")
	require.Equal(t, uint64(0x402041), chain[0].Address, "pointer with printable low bytes mis-read as text")
	require.Equal(t, "tail", chain[0].ASCII, "pointer with printable low bytes mis-read as text")

	_, chain = TelescopePointer(0x402100, testMaps, read, none)
	require.Len(t, chain, 1, "direct string pointer chain")
	require.Equal(t, uint64(0x402100), chain[0].Address, "direct string pointer chain")
	require.Equal(t, "Hello, world!", chain[0].ASCII, "direct string pointer chain")

	// Reads never run past the end of the containing mapping.
	sizes = nil
	TelescopePointer(0x7ffffffff000-12, testMaps, read, none)
	require.NotEmpty(t, sizes, "read sizes")
	require.Equal(t, 12, sizes[0], "read sizes")

	// Code pointers and unmapped values are not dereferenced.
	class, chain := TelescopePointer(0x401010, testMaps, read, none)
	require.Equal(t, "code", class, "code pointer")
	require.Nil(t, chain, "code pointer: want no chain")
	class, chain = TelescopePointer(0x1234, testMaps, read, none)
	require.Empty(t, class, "unmapped")
	require.Nil(t, chain, "unmapped")

	// nil resolve is accepted without panicking for direct-string and multi-hop pointers.
	class, chain = TelescopePointer(0x402100, testMaps, read, nil)
	require.Equal(t, "rodata", class, "direct string with nil resolve: %+v", chain)
	require.Len(t, chain, 1, "direct string with nil resolve")
	require.Equal(t, "Hello, world!", chain[0].ASCII, "direct string with nil resolve")
	class, chain = TelescopePointer(0x403000, testMaps, read, nil)
	require.Equal(t, "data", class, "multi-hop with nil resolve: %+v", chain)
	require.Len(t, chain, 1, "multi-hop with nil resolve")
	require.Equal(t, uint64(0x402041), chain[0].Address, "multi-hop with nil resolve")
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
		assert.Equal(t, tc.want, tc.slot.TelescopeText(), "%s: TelescopeText()", tc.name)
	}
}

func makeQword(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}
