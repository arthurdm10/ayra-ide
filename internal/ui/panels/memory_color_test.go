package panels

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestMatchRegPointers(t *testing.T) {
	snap := debug.Snapshot{
		RSP: 0x7fff0000,
		RBP: 0x7fff0010,
		Registers: []debug.RegisterEntry{
			{Name: "RSI", Value: 0x7fff0000}, // aliases RSP
			{Name: "RDI", Value: 0x7fff0024},
		},
	}
	hits := matchRegPointers(0x7fff0000, 8, snap)
	require.Equal(t, []string{"RSP", "RSI"}, hits, "hits at 0x7fff0000 = %v, want [RSP RSI]", hits)
	hitsRDI := matchRegPointers(0x7fff0020, 8, snap)
	require.Equal(t, []string{"RDI"}, hitsRDI, "hits at 0x7fff0020 = %v, want [RDI]", hitsRDI)
	require.Empty(t, matchRegPointers(0x7fff0100, 8, snap), "unexpected hits")
	require.Empty(t, matchRegPointers(0, 8, debug.Snapshot{}), "a zero register must not match address 0")
}

func TestMemRowSegments(t *testing.T) {
	mem := debug.MemoryRegion{Address: 0x7fff0000, Data: make([]byte, 16), Valid: make([]bool, 16)}
	for i := range mem.Valid {
		mem.Valid[i] = true
	}
	mem.Data[0] = 0xAB
	snap := debug.Snapshot{
		RSP:       0x7fff0000,
		Registers: []debug.RegisterEntry{{Name: "RDI", Value: 0x7fff000e}},
	}

	segs, tags, gap, changed := memRowSegments(mem, nil, 0, 16, 4, snap)
	want := []memSegment{
		{text: "AB000000 ", hits: []string{"RSP"}},
		{text: "00000000 00000000 ", hits: nil},
		{text: "00000000 ", hits: []string{"RDI"}},
	}
	require.Len(t, segs, len(want), "segments = %+v, want %+v", segs, want)
	for i := range want {
		require.Equal(t, want[i].text, segs[i].text, "segment %d = %+v, want %+v", i, segs[i], want[i])
		require.True(t, slices.Equal(segs[i].hits, want[i].hits), "segment %d = %+v, want %+v", i, segs[i], want[i])
	}
	require.Equal(t, []string{"RSP", "RDI"}, tags, "tags = %v gap = %v, want [RSP RDI] false", tags, gap)
	require.False(t, gap, "tags = %v gap = %v, want [RSP RDI] false", tags, gap)

	assert.False(t, changed, "no byte changed")

	marks := make([]bool, 16)
	marks[5] = true
	segs, _, _, changed = memRowSegments(mem, marks, 0, 16, 4, snap)
	assert.True(t, changed)
	want = []memSegment{
		{text: "AB000000 ", hits: []string{"RSP"}},
		{text: "00000000 ", changed: true},
		{text: "00000000 "},
		{text: "00000000 ", hits: []string{"RDI"}},
	}
	assert.Equal(t, want, segs, "only the group holding byte 5 is marked")

	mem.Valid[5] = false
	segs, _, gap, _ = memRowSegments(mem, nil, 0, 16, 4, snap)
	require.True(t, gap, "unreadable byte: gap")
	require.Equal(t, "00??0000 00000000 ", segs[1].text, "unreadable byte, want ?? placeholder")
}

func TestMemRowFit(t *testing.T) {
	for _, tt := range []struct {
		cols, group int
		ascii       bool
		bytes       int
		show        bool
	}{
		{85, 1, true, 16, true}, // 20 address + 48 hex + 17 ASCII
		{84, 1, true, 8, true},  // 8 with ASCII beats 16 without it
		{53, 1, true, 8, true},  // 20 + 24 + 9
		{52, 1, true, 8, false}, // ASCII goes before hex does
		{43, 1, true, 4, true},  // 20 + 12 + 5
		{36, 1, true, 4, false},
		{68, 1, false, 16, false},
		{44, 1, false, 8, false},
		{10, 1, true, 4, false}, // never 0 bytes
		{10, 8, true, 8, false}, // never splits a group
	} {
		b, show := memRowFit(tt.cols, tt.group, tt.ascii)
		assert.Equal(t, tt.bytes, b, "%+v", tt)
		assert.Equal(t, tt.show, show, "%+v", tt)
	}
}

func TestMemASCII(t *testing.T) {
	mem := debug.MemoryRegion{Data: []byte{'A', 0, 0xFF, 'z'}, Valid: []bool{true, true, true, false}}
	got := memASCII(mem, 0, 4)
	assert.Equal(t, " A··?", got)
	assert.True(t, utf8.ValidString(got))
}

// A label that wraps makes its row many lines tall, so few rows fit the pane.
func TestMemoryRowsAreOneLineAtDefaultSize(t *testing.T) {
	ts := newTestShell(t, nil)
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000, RSP: 0x7fff0000})
	ts.shell.activeInspectorTab = inspectorTabMemory
	waitUntilTrue(t, "memory read", func() bool {
		ts.frame()
		return len(ts.ctrl.Snapshot().MemoryRegion.Data) > 0
	})
	ts.settle()
	addr := regexp.MustCompile(`^0x[0-9A-F]{16}  $`)
	rows := 0
	for _, l := range labels(&ts.router) {
		if addr.MatchString(l) {
			rows++
		}
	}
	assert.GreaterOrEqual(t, rows, 4)
	assert.Contains(t, labels(&ts.router), " ????????", "ASCII column at the default size")
	assert.Contains(t, labels(&ts.router), " [", "the register tag at the default size")
	ascii := func() (n int) {
		for _, l := range labels(&ts.router) {
			if strings.HasPrefix(l, " ??") {
				n++
			}
		}
		return n
	}
	assert.Equal(t, rows-1, ascii(), "only the row with the tag gives up its ASCII")
	ts.w = 1920
	ts.settle()
	assert.Contains(t, labels(&ts.router), " [", "the register tag in a wide window")
}
