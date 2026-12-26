package panels

import (
	"slices"
	"testing"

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

	segs, tags, gap := memRowSegments(mem, 0, 16, 4, snap)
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

	mem.Valid[5] = false
	segs, _, gap = memRowSegments(mem, 0, 16, 4, snap)
	require.True(t, gap, "unreadable byte: gap")
	require.Equal(t, "00??0000 00000000 ", segs[1].text, "unreadable byte, want ?? placeholder")
}
