package panels

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// editorScrollbarWidth is the room kept free for a scrollbar right of the text
// and below it, as wide as material's. It is kept without a bar too, so that one
// bar cannot change whether the other is needed.
const editorScrollbarWidth = unit.Dp(10)

// layoutEditorScrollbars draws the editor's scrollbars along the edges of gtx,
// the whole pane, and applies what the pointer did with them. A bar with nothing
// to scroll is not drawn. The horizontal one starts where the text does, because
// the gutter does not scroll sideways.
func (s *Shell) layoutEditorScrollbars(gtx layout.Context, textLeft int) {
	size, width := gtx.Constraints.Max, gtx.Dp(editorScrollbarWidth)
	bar := func(state *widget.Scrollbar, axis layout.Axis, area image.Rectangle, start, end float32) float32 {
		if area.Empty() {
			return 0
		}
		defer op.Offset(area.Min).Push(gtx.Ops).Pop()
		defer clip.Rect{Max: area.Size()}.Push(gtx.Ops).Pop()
		gtx := gtx
		gtx.Constraints = layout.Exact(area.Size())
		style := material.Scrollbar(s.th.Material, state)
		// Gio draws the indicator no shorter than MajorMinLen, but takes a press
		// outside of start and end for one beside it and jumps there. In a long text
		// most of the indicator is outside, so make the range as long as it is drawn.
		scale := float32(1)
		if shown := end - start; shown < 1 {
			track := axis.Convert(area.Size()).X - 2*gtx.Dp(style.Track.MajorPadding)
			drawn := float32(gtx.Dp(style.Indicator.MajorMinLen)) / float32(max(track, 1))
			if drawn > shown && drawn < 1 {
				scale = (1 - drawn) / (1 - shown)
				start *= scale
				end = start + drawn
			}
		}
		if (style.Layout(gtx, axis, start, end) == layout.Dimensions{}) {
			return 0 // not drawn, and what it reports is from an earlier frame
		}
		return state.ScrollDistance() / scale
	}

	minX, maxX, minY, maxY := s.editor.ScrollRatio()
	corner := size.Sub(image.Pt(width, width))
	// Not image.Rect, which would turn the area of a pane too small for a bar around.
	dy := bar(&s.editorVBar, layout.Vertical, image.Rectangle{Min: image.Pt(corner.X, 0), Max: image.Pt(size.X, corner.Y)}, minY, maxY)
	dx := bar(&s.editorHBar, layout.Horizontal, image.Rectangle{Min: image.Pt(textLeft, corner.Y), Max: image.Pt(corner.X, size.Y)}, minX, maxX)
	if dx != 0 || dy != 0 {
		s.editor.Scroll(gtx, dx, dy)
		s.clearHover() // its text moves away
		gtx.Execute(op.InvalidateCmd{})
	}
}
