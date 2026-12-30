package panels

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/gutter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/math/fixed"
)

func TestListingGutterFormatsBytes(t *testing.T) {
	t.Parallel()
	got, want := FormatListingBytes([]byte{0x48, 0xFF, 0xC3}), "48 FF C3"
	assert.Equal(t, want, got, "3 bytes")
	ten := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	got, want = FormatListingBytes(ten), "00 01 02 03 04 05 06 07 …"
	assert.Equal(t, want, got, "10 bytes")
	got, want = FormatListingBytes(ten[:8]), "00 01 02 03 04 05 06 07"
	assert.Equal(t, want, got, "exactly 8 bytes = %q, want %q (no ellipsis)", got, want)
}

func TestListingGutterWidth(t *testing.T) {
	t.Parallel()
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1000, 400))}
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	params := text.Parameters{PxPerEm: fixed.I(14)}
	lines := map[int][]byte{1: {0x90}, 2: {0x48, 0xFF, 0xC3}}

	g := NewListingGutter()
	g.SetListing(false, lines, 3, false)
	assert.Equal(t, unit.Dp(0), g.Width(gtx, shaper, params, 2), "hidden width")
	g.SetListing(true, nil, 0, false)
	assert.Equal(t, unit.Dp(0), g.Width(gtx, shaper, params, 2), "empty width")
	g.SetListing(true, lines, 3, false)
	w3 := g.Width(gtx, shaper, params, 2)
	g.SetListing(true, map[int][]byte{1: {0x90}}, 1, false)
	w1 := g.Width(gtx, shaper, params, 2)
	assert.Greater(t, w1, unit.Dp(listingPadDp), "widths 1 byte")
	assert.Greater(t, w3, w1, "widths 1 byte")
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
	g.SetListing(false, lines, 2, false)
	require.Empty(t, g.visibleRows(ctx), "hidden gutter has rows")
	g.SetListing(true, lines, 2, false)
	rows := g.visibleRows(ctx)
	require.Len(t, rows, 2)
	require.Equal(t, 0, rows[0].y)
	require.Equal(t, 32, rows[1].y)
	require.Len(t, rows[1].b, 2)

	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1000, 100))}
	g.Width(gtx, shaper, ctx.TextParams, 21)
	// The gap before the bytes is where they are painted, not only room in the
	// width.
	digit := shapedWidth(shaper, ctx.TextParams, "0")
	for _, row := range g.visibleRows(ctx) {
		require.GreaterOrEqual(t, row.x, digit, "bytes painted against the line numbers")
	}
	dims := g.Layout(gtx, ctx)
	require.Equal(t, image.Pt(1000, 100), dims.Size, "Layout size = %v, want the full constraint", dims.Size)
}

func listingTestGtx(width int, scale float32) layout.Context {
	return layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(image.Pt(width, 400))}
}

func shapedWidth(shaper *text.Shaper, params text.Parameters, s string) int {
	return NewListingGutter().textWidth(shaper, listingParams(params), []byte(s))
}

// numberWidth measures a line number as gvcode does.
func numberWidth(shaper *text.Shaper, params text.Parameters, n int) int {
	shaper.LayoutString(listingParams(params), strconv.Itoa(n))
	var w fixed.Int26_6
	for g, ok := shaper.NextGlyph(); ok; g, ok = shaper.NextGlyph() {
		w += g.Advance
	}
	return w.Ceil()
}

// A gap of a digit parts the bytes from line numbers of any length, also with
// fractional scaling and after the editor font grows.
func TestListingGutterLeavesAGap(t *testing.T) {
	t.Parallel()
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	g := NewListingGutter()
	g.SetListing(true, map[int][]byte{1: {0x48}}, 4, false)
	// One provider per count of digits, which sees every font in turn as an
	// editor's does: gvcode alone keeps the first width it measured.
	for lines := 1; lines <= 100_000; lines *= 10 {
		numbers := newLineNumberGutter(nil)
		for _, scale := range []float32{1, 1.25, 1.33, 1.5, 2, 2.5} {
			for _, size := range []float32{11, 14, 24, 12} {
				gtx := listingTestGtx(4000, scale)
				params := text.Parameters{Font: font.Font{Typeface: "Go Mono"}, PxPerEm: fixed.I(gtx.Sp(unit.Sp(size))), MaxWidth: 10}
				got := gtx.Dp(numbers.Width(gtx, shaper, params, lines))
				// gvcode reserves at least the digits of 1000.
				require.GreaterOrEqual(t, got, numberWidth(shaper, params, max(lines, 1000)), "line %d, scale %v size %v", lines, scale, size)
				// A text area of no width must not cut the bytes to "…".
				digit := shapedWidth(shaper, params, "0")
				width := gtx.Dp(g.Width(gtx, shaper, params, lines))
				require.GreaterOrEqual(t, g.x, digit, "gap before the bytes, scale %v size %v", scale, size)
				require.GreaterOrEqual(t, width, g.x+shapedWidth(shaper, params, " 00 00 00 00"), "scale %v size %v", scale, size)
			}
		}
	}
}

// A narrow editor gets fewer bytes, then no column at all.
func TestListingGutterFitsTheEditor(t *testing.T) {
	t.Parallel()
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	params := text.Parameters{Font: font.Font{Typeface: "Go Mono"}, PxPerEm: fixed.I(14)}
	g := NewListingGutter()
	long := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	g.SetListing(true, map[int][]byte{1: long}, len(long), false)

	prev, seen := 0, map[int]bool{}
	for width := 100; width <= 1500; width++ {
		gtx := listingTestGtx(width, 1)
		w := gtx.Dp(g.Width(gtx, shaper, params, 1))
		require.GreaterOrEqual(t, w, prev, "width %d", width)
		require.LessOrEqual(t, w, width/listingShare, "width %d", width)
		require.Equal(t, w == 0, g.bytes == 0, "width %d", width)
		if g.bytes > 0 {
			require.GreaterOrEqual(t, g.bytes, listingMinBytes, "width %d", width)
		}
		prev, seen[g.bytes] = w, true
	}
	assert.Equal(t, map[int]bool{0: true, 3: true, 4: true, 5: true, 6: true, 7: true, 8: true}, seen)
	assert.True(t, strings.HasSuffix(string(g.appendRow(nil, long)), " 07 …"), "a cut run ends in an ellipsis")

	// Runs shorter than the fewest useful bytes are shown whole.
	g.SetListing(true, map[int][]byte{1: {0x90}}, 1, false)
	gtx := listingTestGtx(600, 1)
	assert.Positive(t, g.Width(gtx, shaper, params, 1))
	assert.Equal(t, 1, g.bytes)

	// Hidden for lack of room, it paints nothing.
	g.SetListing(true, map[int][]byte{1: long}, len(long), false)
	gtx = listingTestGtx(150, 1)
	require.Zero(t, g.Width(gtx, shaper, params, 1))
	g.buf = g.buf[:0]
	g.Layout(gtx, gutter.GutterContext{Shaper: shaper, TextParams: params, Colors: &gutter.GutterColors{},
		Viewport: image.Rect(0, 0, 400, 50), Paragraphs: []gutter.Paragraph{{StartY: 16, EndY: 32}}})
	assert.Empty(t, g.buf, "painted while hidden")
}

// The "~" of old bytes is a sign that is not a colour, and it moves nothing.
// Neither do edits of the lines that have bytes.
func TestListingGutterOldMark(t *testing.T) {
	t.Parallel()
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	params := text.Parameters{Font: font.Font{Typeface: "Go Mono"}, PxPerEm: fixed.I(14)}
	gtx := listingTestGtx(2000, 1)
	lines := map[int][]byte{1: {0x48, 0x89}, 2: {1, 2, 3, 4, 5}}
	g := NewListingGutter()

	g.SetListing(true, lines, 5, false)
	width := g.Width(gtx, shaper, params, 2)
	require.Equal(t, " 48 89", string(g.appendRow(nil, lines[1])))
	g.SetListing(true, lines, 5, true)
	require.Equal(t, width, g.Width(gtx, shaper, params, 2), "the mark moved the text")
	require.Equal(t, "~48 89", string(g.appendRow(nil, lines[1])))
	for _, left := range []map[int][]byte{{1: {0x48, 0x89}}, {}} {
		g.SetListing(true, left, 5, true)
		require.Equal(t, width, g.Width(gtx, shaper, params, 2), "width with lines %v", left)
	}
}

// Width runs on every frame: a column that does not change is not measured
// again, shown or hidden.
func TestListingGutterWidthAllocs(t *testing.T) {
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	params := text.Parameters{Font: font.Font{Typeface: "Go Mono"}, PxPerEm: fixed.I(14)}
	g := NewListingGutter()
	g.SetListing(true, map[int][]byte{1: {0x48}}, 9, false)
	for _, width := range []int{2000, 300} {
		gtx := listingTestGtx(width, 1)
		g.Width(gtx, shaper, params, 1)
		require.Zero(t, testing.AllocsPerRun(10, func() { g.Width(gtx, shaper, params, 1) }), "width %d", width)
	}
}
