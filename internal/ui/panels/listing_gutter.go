package panels

import (
	"image"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/oligo/gvcode/gutter"
)

const (
	listingMaxBytes = 8 // bytes shown per line before the run ends in an ellipsis
	listingPadDp    = 6 // space reserved after the bytes
	hexDigits       = "0123456789ABCDEF"
)

// ListingGutter shows the machine-code bytes the assembler emitted for each
// line, between the line numbers and the text. It is empty, with width 0,
// until a build has produced a listing for the displayed document and the
// column is toggled on.
type ListingGutter struct {
	show  bool
	lines map[int][]byte // 1-based line -> bytes; read-only, shared with the snapshot
	buf   []byte
	rows  []listingRow
}

// listingRow is one visible line that has bytes: its top Y in the viewport.
type listingRow struct {
	y int
	b []byte
}

var _ gutter.GutterProvider = (*ListingGutter)(nil)

// NewListingGutter returns a hidden ListingGutter.
func NewListingGutter() *ListingGutter { return &ListingGutter{} }

// SetListing sets whether the column is shown and the bytes it shows.
func (g *ListingGutter) SetListing(show bool, lines map[int][]byte) {
	g.show, g.lines = show, lines
}

// ID returns the unique gvcode gutter provider identifier.
func (g *ListingGutter) ID() string { return "asm-listing" }

// Priority places the column between the line numbers (100) and the text.
func (g *ListingGutter) Priority() int { return 50 }

func (g *ListingGutter) visible() bool { return g.show && len(g.lines) > 0 }

// Width fits the longest run being shown, so it is 0 when the column is
// hidden or has nothing to show.
func (g *ListingGutter) Width(gtx layout.Context, shaper *text.Shaper, params text.Parameters, _ int) unit.Dp {
	if !g.visible() {
		return 0
	}
	longest := 0
	for _, b := range g.lines {
		longest = max(longest, len(b))
	}
	var sample [listingMaxBytes + 1]byte
	g.buf = appendListingBytes(g.buf[:0], sample[:min(longest, len(sample))])
	params.MinWidth = 0
	shaper.LayoutString(params, string(g.buf))
	var w int
	for {
		gl, ok := shaper.NextGlyph()
		if !ok {
			break
		}
		w += gl.Advance.Ceil()
	}
	return unit.Dp(float32(w)/gtx.Metric.PxPerDp) + listingPadDp
}

// Layout paints each visible line's bytes in the colour of the line numbers.
func (g *ListingGutter) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
	if !g.visible() || ctx.Colors == nil {
		return layout.Dimensions{Size: size}
	}
	params := ctx.TextParams
	params.MinWidth = 0
	params.MaxLines = 1
	colour := op.Record(gtx.Ops)
	paint.ColorOp{Color: ctx.Colors.Text.NRGBA()}.Add(gtx.Ops)
	material := colour.Stop()

	var glyphs []text.Glyph
	for _, row := range g.visibleRows(ctx) {
		b := row.b
		g.buf = appendListingBytes(g.buf[:0], b)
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
		offset := op.Affine(f32.Affine2D{}.Offset(f32.Pt(float32(glyphs[0].X.Floor()), float32(row.y)))).Push(gtx.Ops)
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
			g.rows = append(g.rows, listingRow{y: para.StartY - ctx.Viewport.Min.Y, b: b})
		}
	}
	return g.rows
}

// FormatListingBytes renders b as uppercase hex pairs separated by spaces,
// at most eight of them; a longer run ends in "…".
func FormatListingBytes(b []byte) string {
	return string(appendListingBytes(nil, b))
}

func appendListingBytes(dst, b []byte) []byte {
	for i, v := range b[:min(len(b), listingMaxBytes)] {
		if i > 0 {
			dst = append(dst, ' ')
		}
		dst = append(dst, hexDigits[v>>4], hexDigits[v&0xF])
	}
	if len(b) > listingMaxBytes {
		dst = append(dst, " …"...)
	}
	return dst
}
