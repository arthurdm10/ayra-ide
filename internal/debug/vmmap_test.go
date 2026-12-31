package debug

import (
	"encoding/binary"
	"errors"
	"strings"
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

func TestRegisterPointerText(t *testing.T) {
	text := func(at uint64, s string, cut bool) TelescopeHop {
		return TelescopeHop{Address: at, Class: "rodata", Symbol: "msg", ASCII: s, Cut: cut}
	}
	for name, tc := range map[string]struct {
		reg           RegisterEntry
		full, preview string
	}{
		"number":  {RegisterEntry{Value: 5}, "", ""},
		"class":   {RegisterEntry{Value: 0x7ffe0000, Class: "stack"}, "[stack]", "[stack]"},
		"code":    {RegisterEntry{Value: 0x401000, Class: "code", Symbol: "_start"}, "<_start> [code]", "<_start>"},
		"hostile": {RegisterEntry{Value: 0x401000, Symbol: "a\nb\xff\x00" + strings.Repeat("c", 100)}, "<a?b?" + strings.Repeat("c", 59) + "…>", "<a?b?" + strings.Repeat("c", 59) + "…>"},
		"no maps": {RegisterEntry{Value: 0x401000, Symbol: "_start"}, "<_start>", "<_start>"},
		"text": {
			RegisterEntry{Value: 0x402000, Class: "rodata", Symbol: "msg", Chain: []TelescopeHop{text(0x402000, `a "b"`, false)}},
			`<msg> [rodata] → "a \"b\""`, `"a \"b\""`,
		},
		"pointer to cut text": {
			RegisterEntry{Value: 0x403000, Class: "data", Symbol: "ptr", Chain: []TelescopeHop{text(0x402000, "abc", true)}},
			`<ptr> [data] → 0x402000 <msg> "abc"…`, "<ptr>",
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.full, tc.reg.PointerText())
			assert.Equal(t, tc.preview, tc.reg.PointerPreview())
		})
	}
}

// Text longer than the preview, and text a preview ends early in, is marked.
func TestTelescopePointerMarksCutText(t *testing.T) {
	for data, cut := range map[string]bool{
		"Hello, world!\x00next":              false,
		"Hello, world!\nmore":                true,
		strings.Repeat("a", 32) + "\x00":     false,
		strings.Repeat("a", 33) + "\x00\x00": true,
	} {
		read := func(_ uint64, n int) ([]byte, bool) { return []byte(data)[:min(n, len(data))], true }
		_, chain := TelescopePointer(0x402000, testMaps, read, nil)
		require.Len(t, chain, 1, "%q", data)
		assert.Equal(t, cut, chain[0].Cut, "%q", data)
	}
}

func TestStopMemoryReadsEachTargetOnce(t *testing.T) {
	var asked []uint64
	read := stopMemory(0x7000, make([]byte, 128), func(addr uint64, n int) ([]byte, error) {
		asked = append(asked, addr)
		if addr == 0xbad {
			return nil, errors.New("cannot access memory")
		}
		return make([]byte, min(n, 40)), nil
	})
	want := func(addr uint64, n, size int, ok bool) {
		t.Helper()
		data, gotOK := read(addr, n)
		assert.Len(t, data, size)
		assert.Equal(t, ok, gotOK)
	}
	want(0x402000, 32, 32, true)
	want(0x402000, 32, 32, true)
	want(0xbad, 32, 0, false)
	want(0xbad, 64, 0, false)
	want(0x7000+95, 33, 33, true) // the last bytes that the stack read covers
	assert.Equal(t, []uint64{0x402000, 0xbad}, asked)

	want(0x402000, 64, 40, true) // more than was asked before
	want(0x402000, 64, 40, true)
	want(0x7000+96, 33, 33, true)
	want(0x6fff, 8, 8, true)
	assert.Equal(t, []uint64{0x402000, 0xbad, 0x402000, 0x7000 + 96, 0x6fff}, asked)
}
