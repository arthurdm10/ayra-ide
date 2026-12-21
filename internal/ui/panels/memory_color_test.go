package panels

import (
	"slices"
	"testing"

	"asm-ide/internal/debug"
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
	if !slices.Equal(hits, []string{"RSP", "RSI"}) {
		t.Fatalf("hits at 0x7fff0000 = %v, want [RSP RSI]", hits)
	}
	hitsRDI := matchRegPointers(0x7fff0020, 8, snap)
	if !slices.Equal(hitsRDI, []string{"RDI"}) {
		t.Fatalf("hits at 0x7fff0020 = %v, want [RDI]", hitsRDI)
	}
	if empty := matchRegPointers(0x7fff0100, 8, snap); len(empty) != 0 {
		t.Fatalf("unexpected hits: %v", empty)
	}
	if null := matchRegPointers(0, 8, debug.Snapshot{}); len(null) != 0 {
		t.Fatalf("a zero register must not match address 0: %v", null)
	}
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
	if len(segs) != len(want) {
		t.Fatalf("segments = %+v, want %+v", segs, want)
	}
	for i := range want {
		if segs[i].text != want[i].text || !slices.Equal(segs[i].hits, want[i].hits) {
			t.Fatalf("segment %d = %+v, want %+v", i, segs[i], want[i])
		}
	}
	if !slices.Equal(tags, []string{"RSP", "RDI"}) || gap {
		t.Fatalf("tags = %v gap = %v, want [RSP RDI] false", tags, gap)
	}

	mem.Valid[5] = false
	segs, _, gap = memRowSegments(mem, 0, 16, 4, snap)
	if !gap || segs[1].text != "00??0000 00000000 " {
		t.Fatalf("unreadable byte: gap = %v segs[1] = %q, want ?? placeholder", gap, segs[1].text)
	}
}
