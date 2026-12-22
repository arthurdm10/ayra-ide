package panels

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/gutter"
	"golang.org/x/image/math/fixed"
)

func TestListingGutterFormatsBytes(t *testing.T) {
	t.Parallel()
	if got, want := FormatListingBytes([]byte{0x48, 0xFF, 0xC3}), "48 FF C3"; got != want {
		t.Errorf("3 bytes = %q, want %q", got, want)
	}
	ten := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	if got, want := FormatListingBytes(ten), "00 01 02 03 04 05 06 07 …"; got != want {
		t.Errorf("10 bytes = %q, want %q", got, want)
	}
	if got, want := FormatListingBytes(ten[:8]), "00 01 02 03 04 05 06 07"; got != want {
		t.Errorf("exactly 8 bytes = %q, want %q (no ellipsis)", got, want)
	}
}

func TestListingGutterWidth(t *testing.T) {
	t.Parallel()
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(400, 400))}
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	params := text.Parameters{PxPerEm: fixed.I(14)}
	lines := map[int][]byte{1: {0x90}, 2: {0x48, 0xFF, 0xC3}}

	g := NewListingGutter()
	g.SetListing(false, lines)
	if w := g.Width(gtx, shaper, params, 2); w != 0 {
		t.Errorf("hidden width = %v, want 0", w)
	}
	g.SetListing(true, nil)
	if w := g.Width(gtx, shaper, params, 2); w != 0 {
		t.Errorf("empty width = %v, want 0", w)
	}
	g.SetListing(true, lines)
	w3 := g.Width(gtx, shaper, params, 2)
	g.SetListing(true, map[int][]byte{1: {0x90}})
	w1 := g.Width(gtx, shaper, params, 2)
	if w1 <= listingPadDp || w3 <= w1 {
		t.Errorf("widths 1 byte = %v, 3 bytes = %v, want 0 < pad < 1 byte < 3 bytes", w1, w3)
	}
}

func TestListingGutterPaintsOnlyVisibleLinesWithBytes(t *testing.T) {
	t.Parallel()
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	ctx := gutter.GutterContext{
		Shaper:     shaper,
		TextParams: text.Parameters{PxPerEm: fixed.I(14)},
		Viewport:   image.Rect(0, 100, 400, 150),
		Paragraphs: []gutter.Paragraph{
			{Index: 0, StartY: 16, EndY: 32}, // above the viewport
			{Index: 5, StartY: 100, EndY: 116},
			{Index: 6, StartY: 116, EndY: 132}, // no bytes
			{Index: 7, StartY: 132, EndY: 148},
			{Index: 20, StartY: 400, EndY: 416}, // below the viewport
		},
		Colors: &gutter.GutterColors{Text: gvcolor.MakeColor(color.NRGBA{A: 0xFF})},
	}
	lines := map[int][]byte{1: {0x90}, 6: {0x90}, 8: {0x48, 0xFF}, 21: {0xC3}}

	g := NewListingGutter()
	g.SetListing(false, lines)
	if rows := g.visibleRows(ctx); len(rows) != 0 {
		t.Fatalf("hidden gutter has rows %v", rows)
	}
	g.SetListing(true, lines)
	rows := g.visibleRows(ctx)
	if len(rows) != 2 || rows[0].y != 0 || rows[1].y != 32 || len(rows[1].b) != 2 {
		t.Fatalf("rows = %+v, want line 6 at y=0 and line 8 at y=32", rows)
	}

	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(100, 100))}
	if dims := g.Layout(gtx, ctx); dims.Size != image.Pt(100, 100) {
		t.Fatalf("Layout size = %v, want the full constraint", dims.Size)
	}
}
