package panels

import (
	"image"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/oligo/gvcode/gutter"
	"github.com/oligo/gvcode/gutter/providers"
	"golang.org/x/image/math/fixed"
)

const (
	listingMaxBytes = 8 // bytes shown per line before the run ends in an ellipsis
	listingPadDp    = 6 // space reserved after the bytes
	hexDigits       = "0123456789ABCDEF"

	// The column takes at most 1/listingShare of the editor, and leaves
	// listingReserve digit widths to the other gutters and the source. It is
	// hidden when not even listingMinBytes of a longer run fit.
	listingShare    = 3
	listingReserve  = 33
	listingMinBytes = 3

	listingOldMark = '~' // before the bytes of a text that changed since its build
	listingNoLimit = 1 << 20
)

// ListingGutter shows the machine-code bytes the assembler emitted for each
// line, between the line numbers and the text. It is empty, with width 0,
// until a build has produced a listing for the displayed document and the
// column is toggled on. Width decides what fits, and Layout paints that.
type ListingGutter struct {
	show    bool
	lines   map[int][]byte // 1-based line -> bytes; read-only, shared with the snapshot
	longest int            // most bytes on a built line, so edits leave the width alone
	old     bool           // the text changed since the build
	bytes   int            // bytes shown per line; 0 hides the column
	x       int            // where a row starts in the column, in px
	width   unit.Dp        // of the column, for fitted
	fitted  listingFit     // what bytes, x and width were worked out for
	buf     []byte
	rows    []listingRow
}

// listingFit is everything the width of the column depends on.
type listingFit struct {
	shaper           *text.Shaper
	font             font.Font
	pxPerEm          fixed.Int26_6
	pxPerDp          float32
	pane, mostOnLine int
}

// listingRow is one visible line that has bytes: where they are painted in the
// column, at the top of the line.
type listingRow struct {
	x, y int
	b    []byte
}

var _ gutter.GutterProvider = (*ListingGutter)(nil)

// lineNumberGutter is gvcode's line numbers, measured again when the font
// changes. gvcode keeps the width until the count of digits grows, so after a
// larger editor font the numbers run into the column beside them. A click on a
// number does what one on the breakpoint column does.
type lineNumberGutter struct {
	*providers.LineNumberProvider
	bp      *BreakpointGutter
	lines   func() int // of the whole text; nil counts to the last visible one
	font    font.Font
	pxPerEm fixed.Int26_6
	pxPerDp float32
}

var _ gutter.InteractiveGutter = (*lineNumberGutter)(nil)

func newLineNumberGutter(bp *BreakpointGutter) *lineNumberGutter {
	return &lineNumberGutter{LineNumberProvider: providers.NewLineNumberProviderWithMinDigits(2), bp: bp}
}

// HandleClick toggles or edits the breakpoint on the clicked 0-based line.
func (g *lineNumberGutter) HandleClick(line int, source pointer.Source, clicks int, mods key.Modifiers) bool {
	return g.bp.HandleClick(line, source, clicks, mods)
}

// HandleHover describes the marker on the hovered 0-based line.
func (g *lineNumberGutter) HandleHover(line int) *gutter.HoverInfo { return g.bp.HandleHover(line) }

// Layout renders the numbers of the visible lines.
func (g *lineNumberGutter) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	g.bp.addClickArea(gtx)
	return g.LineNumberProvider.Layout(gtx, ctx)
}

func (g *lineNumberGutter) Width(gtx layout.Context, shaper *text.Shaper, params text.Parameters, lineCount int) unit.Dp {
	if g.lines != nil { // so that scrolling does not move the code
		lineCount = max(lineCount, g.lines())
	}
	if g.font != params.Font || g.pxPerEm != params.PxPerEm || g.pxPerDp != gtx.Metric.PxPerDp {
		g.LineNumberProvider = providers.NewLineNumberProviderWithMinDigits(2)
		g.font, g.pxPerEm, g.pxPerDp = params.Font, params.PxPerEm, gtx.Metric.PxPerDp
	}
	return g.LineNumberProvider.Width(gtx, shaper, params, lineCount)
}

// NewListingGutter returns a hidden ListingGutter.
func NewListingGutter() *ListingGutter { return &ListingGutter{} }

// SetListing sets whether the column is shown, the bytes of the lines, the
// longest run of the build and whether the text has changed since.
func (g *ListingGutter) SetListing(show bool, lines map[int][]byte, longest int, old bool) {
	g.show, g.lines, g.longest, g.old = show, lines, longest, old
}

// ID returns the unique gvcode gutter provider identifier.
func (g *ListingGutter) ID() string { return "asm-listing" }

// Priority places the column between the line numbers (100) and the text.
func (g *ListingGutter) Priority() int { return 50 }

func (g *ListingGutter) visible() bool { return g.show && g.lines != nil && g.longest > 0 }

// Width fits the longest run of the build, or as many of its bytes as the
// editor has room for. It is 0 when the column is hidden, has nothing to show
// or is too narrow to be of use. gtx.Constraints.Max.X is the width of the
// whole editor, which the column does not change, so it cannot flicker.
func (g *ListingGutter) Width(gtx layout.Context, shaper *text.Shaper, params text.Parameters, _ int) unit.Dp {
	if !g.visible() {
		g.bytes, g.fitted = 0, listingFit{}
		return 0
	}
	fit := listingFit{shaper, params.Font, params.PxPerEm, gtx.Metric.PxPerDp, gtx.Constraints.Max.X, g.longest}
	if fit != g.fitted {
		g.fitted = fit
		g.fit(gtx, shaper, listingParams(params))
	}
	return g.width
}

// fit sets how many bytes of a line are shown, where, and in what width.
func (g *ListingGutter) fit(gtx layout.Context, shaper *text.Shaper, params text.Parameters) {
	g.bytes, g.width = 0, 0
	pane := gtx.Constraints.Max.X
	digit := g.textWidth(shaper, params, append(g.buf[:0], '0'))
	budget := min(pane/listingShare, pane-listingReserve*digit)
	pad := gtx.Dp(listingPadDp)
	var sample [listingMaxBytes + 1]byte
	longest := min(g.longest, len(sample))
	for n := min(longest, listingMaxBytes); n >= min(longest, listingMinBytes); n-- {
		// The blank is the place of the old mark, kept so that text stays put.
		row := appendListingBytes(append(g.buf[:0], ' '), sample[:longest], n)
		// One digit of space parts the bytes from the line numbers.
		if w := digit + g.textWidth(shaper, params, row) + pad; w <= budget {
			g.bytes, g.x, g.width = n, digit, unit.Dp(float32(w)/gtx.Metric.PxPerDp)
			return
		}
	}
}

// listingParams shapes a row on one line: the editor's own width, which the
// column narrows, would cut it to "…".
func listingParams(params text.Parameters) text.Parameters {
	params.MinWidth, params.MaxWidth, params.MaxLines = 0, listingNoLimit, 1
	params.Alignment = text.Start
	return params
}

// textWidth returns the width of row in px. It keeps row as the scratch buffer.
func (g *ListingGutter) textWidth(shaper *text.Shaper, params text.Parameters, row []byte) int {
	g.buf = row
	shaper.LayoutString(params, string(row))
	var w int
	for {
		gl, ok := shaper.NextGlyph()
		if !ok {
			return w
		}
		w += gl.Advance.Ceil()
	}
}

// Layout paints each visible line's bytes in the colour of the line numbers,
// after a "~" when the text changed since the build.
func (g *ListingGutter) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
	if g.bytes == 0 || !g.visible() || ctx.Colors == nil {
		return layout.Dimensions{Size: size}
	}
	params := listingParams(ctx.TextParams)
	// A font that is not monospaced can draw bytes wider than the sample.
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	colour := op.Record(gtx.Ops)
	paint.ColorOp{Color: ctx.Colors.Text.NRGBA()}.Add(gtx.Ops)
	material := colour.Stop()

	var glyphs []text.Glyph
	for _, row := range g.visibleRows(ctx) {
		g.buf = g.appendRow(g.buf[:0], row.b)
		ctx.Shaper.LayoutString(params, string(g.buf))
		glyphs = glyphs[:0]
		for {
			gl, ok := ctx.Shaper.NextGlyph()
			if !ok {
				break
			}
			glyphs = append(glyphs, gl)
		}
		if len(glyphs) == 0 {
			continue
		}
		offset := op.Affine(f32.Affine2D{}.Offset(f32.Pt(float32(row.x+glyphs[0].X.Floor()), float32(row.y)))).Push(gtx.Ops)
		outline := clip.Outline{Path: ctx.Shaper.Shape(glyphs)}.Op().Push(gtx.Ops)
		material.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		outline.Pop()
		offset.Pop()
	}
	return layout.Dimensions{Size: size}
}

// visibleRows returns the lines inside the viewport that have bytes. The slice
// is reused by the next call.
func (g *ListingGutter) visibleRows(ctx gutter.GutterContext) []listingRow {
	g.rows = g.rows[:0]
	if !g.visible() {
		return g.rows
	}
	for _, para := range ctx.Paragraphs {
		if para.EndY < ctx.Viewport.Min.Y {
			continue
		}
		if para.StartY > ctx.Viewport.Max.Y {
			break
		}
		if b, ok := g.lines[para.Index+1]; ok {
			g.rows = append(g.rows, listingRow{x: g.x, y: para.StartY - ctx.Viewport.Min.Y, b: b})
		}
	}
	return g.rows
}

// appendRow appends what a line with bytes b shows.
func (g *ListingGutter) appendRow(dst, b []byte) []byte {
	mark := byte(' ')
	if g.old {
		mark = listingOldMark
	}
	return appendListingBytes(append(dst, mark), b, g.bytes)
}

// FormatListingBytes renders b as uppercase hex pairs separated by spaces,
// at most eight of them; a longer run ends in "…".
func FormatListingBytes(b []byte) string {
	return string(appendListingBytes(nil, b, listingMaxBytes))
}

// appendListingBytes is FormatListingBytes into dst, with at most limit bytes.
func appendListingBytes(dst, b []byte, limit int) []byte {
	for i, v := range b[:min(len(b), limit)] {
		if i > 0 {
			dst = append(dst, ' ')
		}
		dst = append(dst, hexDigits[v>>4], hexDigits[v&0xF])
	}
	if len(b) > limit {
		dst = append(dst, " …"...)
	}
	return dst
}
