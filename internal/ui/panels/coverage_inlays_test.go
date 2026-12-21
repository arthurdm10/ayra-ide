package panels

import (
	"image"
	"strings"
	"testing"

	"asm-ide/internal/config"

	"github.com/oligo/gvcode/gutter"
	"golang.org/x/image/math/fixed"
)

func TestCoverageGutterAndHistoryInlays(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.covGutter.SetLines(map[int]bool{1: true, 2: true})
	if hi := s.covGutter.HandleHover(0); hi == nil {
		t.Fatal("expected hover info on covered line 0 (1-based line 1)")
	}
	if hi := s.covGutter.HandleHover(10); hi != nil {
		t.Fatalf("unexpected hover info on uncovered line: %+v", hi)
	}
	themes := config.ListThemes("")
	if len(themes) < 6 {
		t.Fatalf("ListThemes(\"\") = %v, want the 6 built-in themes", themes)
	}
	for _, id := range themes {
		ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = id })
		ts.frame()
		if len(s.covGutter.visible) == 0 {
			t.Errorf("theme %s: CoverageGutter did not cache visible paragraphs", id)
		}
	}
}

func TestPlaceInlays(t *testing.T) {
	// Three source lines: "ab\n", "cd\n", "ef" (no trailing newline).
	runes := []rune("ab\ncd\nef")
	runeAt := func(i int) (rune, bool) { return runes[i], i >= 0 && i < len(runes) }
	asc := fixed.I(10)
	paras := []gutter.Paragraph{
		{Index: 0, StartY: 12, Ascent: asc, RuneOff: 0, Runes: 3},
		{Index: 1, StartY: 32, Ascent: asc, RuneOff: 3, Runes: 3},
		{Index: 2, StartY: 52, Ascent: asc, RuneOff: 6, Runes: 2},
	}
	var asked []int
	runeX := func(r int) int { asked = append(asked, r); return r * 8 }
	inlays := map[int]string{1: "← RAX=0x1", 3: "← RBX=0x2"}
	size := image.Pt(300, 40) // line 3 (y=42) is below the visible rectangle

	got := placeInlays(paras, runeAt, inlays, runeX, inlayGeom{gutterW: 20, gap: 16, minRoom: 24, size: size})
	if len(got) != 1 || got[0].line1 != 1 {
		t.Fatalf("placements = %+v, want only line 1 (line 3 is below the viewport)", got)
	}
	// The trailing newline is not part of the anchor: line 1 ends at rune 2.
	if asked[0] != 2 {
		t.Fatalf("RuneCoords asked for rune %d, want 2 (newline stripped)", asked[0])
	}
	if want := image.Pt(2*8+20+16, 12-10); got[0].pos != want {
		t.Fatalf("pos = %v, want %v", got[0].pos, want)
	}

	// An anchor with no room for text to the right is skipped, not clipped.
	narrow := placeInlays(paras[:1], runeAt, inlays, runeX, inlayGeom{gutterW: 20, gap: 16, minRoom: 24, size: image.Pt(60, 40)})
	if len(narrow) != 0 {
		t.Fatalf("narrow editor placements = %+v, want none", narrow)
	}

	// Scrolled viewport: paragraph y is relative to the viewport top.
	scrolled := placeInlays(paras[1:2], runeAt, map[int]string{2: "← x"}, runeX, inlayGeom{minY: 20, gutterW: 20, gap: 16, minRoom: 24, size: size})
	if len(scrolled) != 1 || scrolled[0].pos.Y != 32-20-10 {
		t.Fatalf("scrolled placement = %+v, want y %d", scrolled, 32-20-10)
	}
}

// Real gvcode geometry: line 1 of the default scratch source gets an inlay
// anchored right of its text, and the editor paints it without panicking.
func TestHistoryInlaysUseRealEditorGeometry(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.frame()
	tv := s.editor.TextView()
	if tv == nil || len(s.covGutter.visible) == 0 {
		t.Fatal("editor text view or visible paragraphs missing after a frame")
	}
	gutterW := s.editor.GutterWidth()
	places := placeInlays(s.covGutter.visible, func(i int) (rune, bool) { r, err := tv.ReadRuneAt(i); return r, err == nil }, map[int]string{1: "← RAX=0x1"},
		func(r int) int { return int(tv.RuneCoords(r).X) },
		inlayGeom{minY: s.covGutter.viewport.Min.Y, gutterW: gutterW, gap: 16, minRoom: 24, size: image.Pt(ts.w, ts.h)})
	if len(places) != 1 || places[0].line1 != 1 {
		t.Fatalf("placements = %+v, want exactly line 1", places)
	}
	firstLine, _, _ := strings.Cut(s.editor.Text(), "\n")
	if firstLine != "" && places[0].pos.X <= gutterW+16 {
		t.Fatalf("inlay x = %d, want right of the %q text (gutter %d)", places[0].pos.X, firstLine, gutterW)
	}

	snap := ts.ctrl.Snapshot()
	snap.ShowInlays = true
	snap.HistoryInlays = map[int]string{1: "← RAX=0x1"}
	ts.ops.Reset()
	gtx := newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)
	s.paintHistoryInlays(gtx, snap, image.Pt(ts.w, ts.h))
}

// Placement runs every frame while inlays show, so it may only touch the
// visible lines: no copy of the document, whatever its length.
func TestPlaceInlaysDoesNotScaleWithDocument(t *testing.T) {
	paras := []gutter.Paragraph{{Index: 0, StartY: 12, Ascent: fixed.I(10), RuneOff: 0, Runes: 3}}
	inlays := map[int]string{1: "← RAX=0x1"}
	runeX := func(r int) int { return r * 8 }
	size := image.Pt(300, 40)
	measure := func(n int) float64 {
		doc := make([]rune, n)
		for i := range doc {
			doc[i] = 'x'
		}
		doc[2] = '\n'
		runeAt := func(i int) (rune, bool) { return doc[i], i >= 0 && i < len(doc) }
		return testing.AllocsPerRun(50, func() {
			placeInlays(paras, runeAt, inlays, runeX, inlayGeom{gutterW: 20, gap: 16, minRoom: 24, size: size})
		})
	}
	if small, large := measure(100), measure(1_000_000); large > small {
		t.Fatalf("allocations grew with document size: %v -> %v", small, large)
	}
}
