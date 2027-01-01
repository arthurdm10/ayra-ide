package panels

import (
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"image"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/layout"
	"gioui.org/op"
	"github.com/oligo/gvcode/gutter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/math/fixed"
)

func TestCoverageGutterAndHistoryInlays(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.covGutter.SetLines(map[int]bool{1: true, 2: true})
	require.NotNil(t, s.covGutter.HandleHover(0), "expected hover info on covered line 0 (1-based line 1)")
	require.Nil(t, s.covGutter.HandleHover(10), "unexpected hover info on uncovered line")
	themes := config.ListThemes("")
	require.GreaterOrEqual(t, len(themes), 6, "ListThemes(\"\") = %v, want the 6 built-in themes", themes)
	for _, id := range themes {
		ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = id })
		ts.frame()
		assert.NotEmpty(t, s.covGutter.visible, "theme %s: CoverageGutter did not cache visible paragraphs", id)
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
	require.Len(t, got, 1)
	require.Equal(t, 1, got[0].line1)
	// The trailing newline is not part of the anchor: line 1 ends at rune 2.
	require.Equal(t, 2, asked[0], "RuneCoords asked for rune %d, want 2 (newline stripped)", asked[0])
	require.Equal(t, image.Pt(2*8+20+16, 12-10), got[0].pos)

	// An anchor with no room for text to the right is skipped, not clipped.
	narrow := placeInlays(paras[:1], runeAt, inlays, runeX, inlayGeom{gutterW: 20, gap: 16, minRoom: 24, size: image.Pt(60, 40)})
	require.Empty(t, narrow, "narrow editor placements = %+v, want none", narrow)

	// Scrolled viewport: paragraph y is relative to the viewport top.
	scrolled := placeInlays(paras[1:2], runeAt, map[int]string{2: "← x"}, runeX, inlayGeom{minY: 20, gutterW: 20, gap: 16, minRoom: 24, size: size})
	require.Len(t, scrolled, 1, "scrolled placement")
	require.Equal(t, 32-20-10, scrolled[0].pos.Y, "scrolled placement")
}

// Real gvcode geometry: line 1 of the default scratch source gets an inlay
// anchored right of its text, and the editor paints it without panicking.
func TestHistoryInlaysUseRealEditorGeometry(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.frame()
	tv := s.editor.TextView()
	require.NotNil(t, tv, "editor text view or visible paragraphs missing after a frame")
	require.NotEmpty(t, s.covGutter.visible, "editor text view or visible paragraphs missing after a frame")
	gutterW := s.editor.GutterWidth()
	places := placeInlays(s.covGutter.visible, func(i int) (rune, bool) { r, err := tv.ReadRuneAt(i); return r, err == nil }, map[int]string{1: "← RAX=0x1"},
		func(r int) int { return int(tv.RuneCoords(r).X) },
		inlayGeom{minY: s.covGutter.viewport.Min.Y, gutterW: gutterW, gap: 16, minRoom: 24, size: image.Pt(ts.w, ts.h)})
	require.Len(t, places, 1)
	require.Equal(t, 1, places[0].line1)
	firstLine, _, _ := strings.Cut(s.editor.Text(), "\n")
	require.False(t, firstLine != "" && places[0].pos.X <= gutterW+16, "inlay x = %d, want right of the %q text (gutter %d)", places[0].pos.X, firstLine, gutterW)

	snap := ts.ctrl.Snapshot()
	snap.ShowInlays = true
	snap.HistoryInlays = map[int]string{1: "← RAX=0x1"}
	ts.ops.Reset()
	gtx := newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)
	s.paintHistoryInlays(gtx, snap, image.Pt(ts.w, ts.h))
}

// Placement runs every frame while inlays show, so it may only touch the
// visible lines: no copy of the document, whatever its length.
func TestPlaceInlaysAllocs(t *testing.T) {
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
	small, large := measure(100), measure(1_000_000)
	require.LessOrEqual(t, large, small, "allocations grew with document size: %v -> %v", small, large)
}

// However little room an inlay has, it shows whole entries only.
func TestInlayIsNotCutInsideAValue(t *testing.T) {
	ts := newTestShell(t, nil)
	label := inlayLabel(ts.shell.th, "← RAX=0x1122334455667788 ZF=1")
	widths := map[int]bool{}
	for room := 60; room <= 400; room += 5 {
		gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Constraints{Max: image.Pt(room, 100)}}
		widths[label.Layout(gtx).Size.X] = true
	}
	assert.Len(t, widths, 3, "it can end after the arrow, after RAX and after ZF")
}

// Without room after the line, the current line's inlay covers its comment but
// never its code.
func TestInlayCoversTheComment(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.editor.SetText("    addq %rcx, %rax    # a comment that is long\n")
	ts.frame()
	require.NotEmpty(t, s.covGutter.visible)
	para, tv := s.covGutter.visible[0], s.editor.TextView()
	comment := s.editor.GutterWidth() + int(tv.RuneCoords(23).X)
	end := s.editor.GutterWidth() + int(tv.RuneCoords(para.Runes-1).X)
	gtx := newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)
	const text = "← RBX=0x6"

	x, over := s.overComment(gtx, para, text, end, 4000)
	assert.False(t, over, "it fits after the line")
	assert.Equal(t, end, x)
	x, over = s.overComment(gtx, para, text, end, end)
	assert.True(t, over)
	assert.Greater(t, x, comment)
	assert.Less(t, x, end)
	x, _ = s.overComment(gtx, para, text, end, comment+10)
	assert.Equal(t, comment, x, "the code stays uncovered")
}

func TestFirstEntry(t *testing.T) {
	assert.Equal(t, "← RAX=0x1", firstEntry("← RAX=0x1"))
	assert.Equal(t, "← RAX=0x1…", firstEntry("← RAX=0x1 ZF=1"))
}

func TestChangedValues(t *testing.T) {
	assert.False(t, changedValues(&debug.Snapshot{Registers: []debug.RegisterEntry{{Name: "RIP", Changed: true}, {Name: "RAX"}}}), "RIP always changes")
	assert.True(t, changedValues(&debug.Snapshot{Registers: []debug.RegisterEntry{{Name: "RAX", Changed: true}}}))
	assert.True(t, changedValues(&debug.Snapshot{Flags: []debug.FlagEntry{{Name: "ZF", Changed: true}}}))
}
