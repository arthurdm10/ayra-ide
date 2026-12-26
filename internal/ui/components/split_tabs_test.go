package components

import (
	"fmt"
	"image"
	"math"
	"testing"

	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSplitPaneHorizontalDragAndClamp(t *testing.T) {
	t.Parallel()

	th := resolveTestTheme("tokyo-night", 1.0)
	var router input.Router
	var ops op.Ops

	sp := &SplitPane{
		Axis:  layout.Horizontal,
		Ratio: 0.5,
	}

	const (
		totalW = 1000
		totalH = 600
	)

	var firstSize, secondSize image.Point
	render := func() layout.Dimensions {
		ops.Reset()
		gtx := newTestContext(&ops, &router, totalW, totalH, 1.0)
		dims := sp.Layout(gtx, th,
			func(gtx layout.Context) layout.Dimensions {
				firstSize = gtx.Constraints.Max
				return layout.Dimensions{Size: gtx.Constraints.Max}
			},
			func(gtx layout.Context) layout.Dimensions {
				secondSize = gtx.Constraints.Max
				return layout.Dimensions{Size: gtx.Constraints.Max}
			},
		)
		router.Frame(&ops)
		return dims
	}

	dims := render()
	require.Equal(t, image.Pt(totalW, totalH), dims.Size, "SplitPane dims")
	barPx := 5
	require.Equal(t, totalW, firstSize.X+barPx+secondSize.X, "firstW(%d) + bar(%d) + secondW(%d)", firstSize.X, barPx, secondSize.X)
	require.Equal(t, totalH, firstSize.Y, "child heights")
	require.Equal(t, totalH, secondSize.Y, "child heights")

	// Hover over divider at x=500, y=300.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Position: f32.Pt(500, 300),
	})
	render()
	assert.True(t, sp.hovered, "expected SplitPane divider to be hovered after pointer.Move at (500,300)")

	// Press on divider at (500, 300).
	router.Queue(pointer.Event{
		Kind:     pointer.Press,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(500, 300),
	})
	render()
	require.True(t, sp.dragging, "expected SplitPane to enter dragging state on pointer.Press")

	// Drag to (700, 300) -> Ratio should move to ~0.70.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(700, 300),
	})
	render()
	assert.LessOrEqual(t, math.Abs(float64(sp.Ratio-0.70)), 0.01, "Ratio after drag to x=700 = %.4f, want ~0.70", sp.Ratio)
	assert.Equal(t, totalW, firstSize.X+barPx+secondSize.X, "after drag: firstW(%d) + bar(%d) + secondW(%d)", firstSize.X, barPx, secondSize.X)

	// Drag to (995, 300) -> clamps to MaxRatio (0.88) and keeps resize cursor steady.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(995, 300),
	})
	render()
	assert.LessOrEqual(t, math.Abs(float64(sp.Ratio-0.88)), 0.001, "Ratio after drag to x=995 = %.4f, want 0.88", sp.Ratio)
	assert.Equal(t, pointer.CursorColResize, router.Cursor(), "cursor while dragging past MaxRatio")

	// Drag back to (500, 300) after clamping -> must cleanly return to ~0.50 without drift.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(500, 300),
	})
	render()
	assert.LessOrEqual(t, math.Abs(float64(sp.Ratio-0.50)), 0.01, "Ratio after dragging back to x=500 = %.4f, want ~0.50", sp.Ratio)

	// Drag to (5, 300) -> clamps to MinRatio (0.12).
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(5, 300),
	})
	render()
	assert.LessOrEqual(t, math.Abs(float64(sp.Ratio-0.12)), 0.001, "Ratio after drag to x=5 = %.4f, want 0.12", sp.Ratio)

	// Release ends drag.
	router.Queue(pointer.Event{
		Kind:     pointer.Release,
		Source:   pointer.Mouse,
		Position: f32.Pt(5, 300),
	})
	render()
	assert.False(t, sp.dragging, "expected SplitPane dragging to be false after pointer.Release")

	// Move pointer away from divider -> clears hover.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Position: f32.Pt(10, 10),
	})
	render()
	assert.False(t, sp.hovered, "expected SplitPane hovered to be false after moving pointer away")
}

func TestSplitPaneVerticalDrag(t *testing.T) {
	t.Parallel()

	th := resolveTestTheme("high-contrast-light", 1.0)
	var router input.Router
	var ops op.Ops

	sp := &SplitPane{
		Axis:  layout.Vertical,
		Ratio: 0.5,
	}

	const (
		totalW = 800
		totalH = 1000
	)

	var firstSize, secondSize image.Point
	render := func() layout.Dimensions {
		ops.Reset()
		gtx := newTestContext(&ops, &router, totalW, totalH, 1.0)
		dims := sp.Layout(gtx, th,
			func(gtx layout.Context) layout.Dimensions {
				firstSize = gtx.Constraints.Max
				return layout.Dimensions{Size: gtx.Constraints.Max}
			},
			func(gtx layout.Context) layout.Dimensions {
				secondSize = gtx.Constraints.Max
				return layout.Dimensions{Size: gtx.Constraints.Max}
			},
		)
		router.Frame(&ops)
		return dims
	}

	dims := render()
	require.Equal(t, image.Pt(totalW, totalH), dims.Size, "SplitPane dims")
	barPx := 5
	require.Equal(t, totalH, firstSize.Y+barPx+secondSize.Y, "firstH(%d) + bar(%d) + secondH(%d)", firstSize.Y, barPx, secondSize.Y)
	require.Equal(t, totalW, firstSize.X, "child widths")
	require.Equal(t, totalW, secondSize.X, "child widths")

	// Press at (400, 500) and drag up to (400, 300) -> Ratio ~ 0.30.
	router.Queue(
		pointer.Event{
			Kind:     pointer.Press,
			Source:   pointer.Mouse,
			Buttons:  pointer.ButtonPrimary,
			Position: f32.Pt(400, 500),
		},
		pointer.Event{
			Kind:     pointer.Move,
			Source:   pointer.Mouse,
			Buttons:  pointer.ButtonPrimary,
			Position: f32.Pt(400, 300),
		},
	)
	render()
	assert.LessOrEqual(t, math.Abs(float64(sp.Ratio-0.30)), 0.01, "vertical Ratio after drag to y=300 = %.4f, want ~0.30", sp.Ratio)
	assert.Equal(t, totalH, firstSize.Y+barPx+secondSize.Y, "after vertical drag: firstH(%d) + bar(%d) + secondH(%d)", firstSize.Y, barPx, secondSize.Y)

	// Drag to bottom edge -> clamps to 0.88.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(400, 995),
	})
	render()
	assert.LessOrEqual(t, math.Abs(float64(sp.Ratio-0.88)), 0.001, "vertical Ratio after drag to y=995 = %.4f, want 0.88", sp.Ratio)

	// Drag to top edge -> clamps to 0.12.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(400, 5),
	})
	render()
	assert.LessOrEqual(t, math.Abs(float64(sp.Ratio-0.12)), 0.001, "vertical Ratio after drag to y=5 = %.4f, want 0.12", sp.Ratio)

	// Release.
	router.Queue(pointer.Event{
		Kind:     pointer.Release,
		Source:   pointer.Mouse,
		Position: f32.Pt(400, 5),
	})
	render()
	assert.False(t, sp.dragging, "expected vertical SplitPane dragging to be false after release")
}

func TestSplitPaneDefaultsAndNilChildren(t *testing.T) {
	t.Parallel()

	th := resolveTestTheme("tokyo-night", 1.0)
	var router input.Router
	var ops op.Ops

	var sp SplitPane
	ops.Reset()
	gtx := newTestContext(&ops, &router, 600, 400, 1.0)
	dims := sp.Layout(gtx, th, nil, nil)
	router.Frame(&ops)

	assert.Equal(t, image.Pt(600, 400), dims.Size, "zero-value SplitPane dims")
	assert.LessOrEqual(t, math.Abs(float64(sp.Ratio-0.5)), 0.001, "zero-value SplitPane Ratio = %.4f, want 0.5", sp.Ratio)

	// Out-of-bounds ratios and tiny/zero viewports must clamp safely without panicking.
	for _, r := range []float32{-0.5, 0, 0.02, 0.99, 1.5} {
		sp2 := SplitPane{Ratio: r}
		for _, sz := range []image.Point{{0, 0}, {2, 2}, {400, 300}} {
			ops.Reset()
			gtx := newTestContext(&ops, &router, sz.X, sz.Y, 1.0)
			d := sp2.Layout(gtx, th, nil, nil)
			assert.Equal(t, sz, d.Size, "SplitPane(ratio=%.2f, sz=%v) dims = %v, want %v", r, sz, d.Size, sz)
			assert.GreaterOrEqual(t, sp2.Ratio, float32(0.12), "SplitPane(ratio=%.2f) clamped Ratio", r)
			assert.LessOrEqual(t, sp2.Ratio, float32(0.88), "SplitPane(ratio=%.2f) clamped Ratio", r)
		}
	}

	// Unbounded Max axes fall back to Min, and negative dimensions clamp to zero.
	unboundedCases := []struct {
		name string
		axis layout.Axis
		cs   layout.Constraints
		want image.Point
	}{
		{
			name: "unbounded_max_x",
			axis: layout.Horizontal,
			cs:   layout.Constraints{Min: image.Pt(200, 400), Max: image.Pt(math.MaxInt, 400)},
			want: image.Pt(200, 400),
		},
		{
			name: "unbounded_max_y",
			axis: layout.Vertical,
			cs:   layout.Constraints{Min: image.Pt(300, 150), Max: image.Pt(300, math.MaxInt)},
			want: image.Pt(300, 150),
		},
		{
			name: "negative_constraints",
			axis: layout.Horizontal,
			cs:   layout.Constraints{Min: image.Pt(-10, -20), Max: image.Pt(-5, -15)},
			want: image.Pt(0, 0),
		},
	}
	for _, tc := range unboundedCases {
		ops.Reset()
		gtx := newTestContext(&ops, &router, 0, 0, 1.0)
		gtx.Constraints = tc.cs
		spCase := SplitPane{Axis: tc.axis}
		d := spCase.Layout(gtx, th, nil, nil)
		assert.Equal(t, tc.want, d.Size, "SplitPane(%s) dims", tc.name)
	}
}

func TestTabBarSelectCloseNewAndPrune(t *testing.T) {
	t.Parallel()

	themes := []string{"tokyo-night", "high-contrast-light"}
	for _, themeID := range themes {
		t.Run(themeID, func(t *testing.T) {
			t.Parallel()

			th := resolveTestTheme(themeID, 1.0)
			runTabBarScenario(t, th)
		})
	}
}

func runTabBarScenario(t *testing.T, th *uitheme.ResolvedTheme) {
	t.Helper()

	var router input.Router
	var ops op.Ops

	tb := NewTabBar()
	items := []TabItem{
		{ID: "a.s", Title: "a.s", Dirty: true, Active: true, IsEntry: true},
		{ID: "b.s", Title: "b.s", Dirty: false, Active: false, IsEntry: false},
	}

	const (
		viewportW = 800
		viewportH = 400
	)

	render := func(tabs []TabItem) (layout.Dimensions, TabAction) {
		ops.Reset()
		gtx := newTestContext(&ops, &router, viewportW, viewportH, 1.0)
		dims, act := tb.Layout(gtx, th, tabs)
		router.Frame(&ops)
		return dims, act
	}

	// Initial layout spans full width and compact height.
	dims, act := render(items)
	require.Equal(t, viewportW, dims.Size.X, "TabBar width")
	require.Positive(t, dims.Size.Y, "TabBar height")
	require.Less(t, dims.Size.Y, viewportH, "TabBar height")
	require.Equal(t, TabNone, act.Kind, "initial TabAction = %+v, want TabNone", act)
	require.Len(t, tb.btns, 2)

	// Verify keyboard focus ring paths on select, close, and new buttons.
	for _, tag := range []any{&tb.btns["a.s"].selectBtn, &tb.btns["a.s"].closeBtn, &tb.newBtn} {
		ops.Reset()
		gtx := newTestContext(&ops, &router, viewportW, viewportH, 1.0)
		gtx.Execute(key.FocusCmd{Tag: tag})
		_, _ = tb.Layout(gtx, th, items)
		router.Frame(&ops)

		ops.Reset()
		gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
		assert.True(t, gtx.Focused(tag), "expected button %T to receive focus", tag)
		_, _ = tb.Layout(gtx, th, items)
		router.Frame(&ops)
	}

	// Select b.s.
	tb.btns["b.s"].selectBtn.Click()
	_, act = render(items)
	assert.Equal(t, TabAction{Kind: TabSelect, ID: "b.s"}, act, "select action = %+v, want {TabSelect b.s}", act)

	// Close a.s.
	tb.btns["a.s"].closeBtn.Click()
	_, act = render(items)
	assert.Equal(t, TabAction{Kind: TabClose, ID: "a.s"}, act, "close action = %+v, want {TabClose a.s}", act)

	// Close takes precedence over select if both fire on the same tab.
	tb.btns["a.s"].selectBtn.Click()
	tb.btns["a.s"].closeBtn.Click()
	_, act = render(items)
	assert.Equal(t, TabAction{Kind: TabClose, ID: "a.s"}, act, "close-vs-select precedence action = %+v, want {TabClose a.s}", act)

	// New tab via + button.
	tb.newBtn.Click()
	_, act = render(items)
	assert.Equal(t, TabAction{Kind: TabNew}, act, "new tab action = %+v, want {TabNew}", act)

	// Removing a.s must prune its button state from tb.btns.
	remaining := items[1:]
	_, act = render(remaining)
	assert.Equal(t, TabNone, act.Kind, "post-prune action = %+v, want TabNone", act)
	_, exists := tb.btns["a.s"]
	assert.False(t, exists, "expected closed tab \"a.s\" to be pruned from tb.btns")
	assert.Len(t, tb.btns, 1, "len(tb.btns) after prune")

	// Zero-value TabBar with empty items must work safely without panicking
	// and match the uniform row height of a populated TabBar.
	var zeroTB TabBar
	ops.Reset()
	gtx := newTestContext(&ops, &router, viewportW, viewportH, 1.0)
	zDims, zAct := zeroTB.Layout(gtx, th, nil)
	router.Frame(&ops)
	assert.Equal(t, viewportW, zDims.Size.X, "zero-value empty TabBar dims")
	assert.Positive(t, zDims.Size.Y, "zero-value empty TabBar dims")
	assert.Equal(t, dims.Size.Y, zDims.Size.Y, "empty TabBar height = %d, want uniform height %d", zDims.Size.Y, dims.Size.Y)
	assert.Equal(t, TabNone, zAct.Kind, "zero-value empty TabBar action = %+v, want TabNone", zAct)

	// Tabs without ENTRY badge must have the exact same row height as tabs with ENTRY.
	plainDims, _ := render([]TabItem{
		{ID: "plain.s", Title: "plain.s", Active: true},
	})
	assert.Equal(t, dims.Size.Y, plainDims.Size.Y, "plain TabBar height = %d, want %d (matching ENTRY tab bar)", plainDims.Size.Y, dims.Size.Y)
}

func TestTabBarPointerHitRouting(t *testing.T) {
	t.Parallel()

	th := resolveTestTheme("tokyo-night", 1.0)
	var router input.Router
	var ops op.Ops

	tb := NewTabBar()
	items := []TabItem{
		{ID: "a.s", Title: "a.s", Dirty: true, Active: true, IsEntry: true},
		{ID: "b.s", Title: "b.s", Dirty: false, Active: false, IsEntry: false},
	}

	const (
		viewportW = 800
		viewportH = 400
	)

	render := func() (layout.Dimensions, TabAction) {
		ops.Reset()
		gtx := newTestContext(&ops, &router, viewportW, viewportH, 1.0)
		dims, act := tb.Layout(gtx, th, items)
		router.Frame(&ops)
		return dims, act
	}

	dims, _ := render()
	rowH := dims.Size.Y

	// Measure tab "a.s" width so pointer targets stay exact across font metrics.
	var measureOps op.Ops
	var measureRouter input.Router
	mGtx := newTestContext(&measureOps, &measureRouter, viewportW, viewportH, 1.0)
	mGtx.Constraints.Min.Y = rowH
	tabADims := tb.layoutTab(mGtx, th, items[0], &tabButtons{})
	mGtx = newTestContext(&measureOps, &measureRouter, viewportW, viewportH, 1.0)
	mGtx.Constraints.Min.Y = rowH
	tabBDims := tb.layoutTab(mGtx, th, items[1], &tabButtons{})

	require.Equal(t, rowH, tabADims.Size.Y, "tab heights")
	require.Equal(t, rowH, tabBDims.Size.Y, "tab heights")

	clickAt := func(x, y float32) TabAction {
		pt := f32.Pt(x, y)
		router.Queue(
			pointer.Event{
				Kind:     pointer.Press,
				Source:   pointer.Mouse,
				Buttons:  pointer.ButtonPrimary,
				Position: pt,
			},
			pointer.Event{
				Kind:     pointer.Release,
				Source:   pointer.Mouse,
				Position: pt,
			},
		)
		_, act := render()
		return act
	}

	midY := float32(rowH) / 2

	// Click tab b.s title area -> TabSelect("b.s").
	selectX := float32(tabADims.Size.X) + float32(tabBDims.Size.X)/3
	got := clickAt(selectX, midY)
	assert.Equal(t, TabAction{Kind: TabSelect, ID: "b.s"}, got, "pointer click on b.s title at (%.1f, %.1f) = %+v, want {TabSelect b.s}", selectX, midY, got)

	// Click tab a.s close button ("×") near its right edge -> TabClose("a.s").
	closeX := float32(tabADims.Size.X) - 12
	got = clickAt(closeX, midY)
	assert.Equal(t, TabAction{Kind: TabClose, ID: "a.s"}, got, "pointer click on a.s close button at (%.1f, %.1f) = %+v, want {TabClose a.s}", closeX, midY, got)

	// Click trailing "+" button near the right edge of the TabBar -> TabNew.
	newX := float32(viewportW) - 16
	got = clickAt(newX, midY)
	assert.Equal(t, TabAction{Kind: TabNew}, got, "pointer click on + button at (%.1f, %.1f) = %+v, want {TabNew}", newX, midY, got)
}

func TestTabBarReveal(t *testing.T) {
	t.Parallel()
	th := resolveTestTheme("tokyo-night", 1.0)
	var router input.Router
	var ops op.Ops
	tb := NewTabBar()
	items := make([]TabItem, 30)
	for i := range items {
		id := fmt.Sprintf("file%02d.s", i)
		items[i] = TabItem{ID: id, Title: id}
	}
	render := func() {
		ops.Reset()
		tb.Layout(newTestContext(&ops, &router, 400, 400, 1.0), th, items)
		router.Frame(&ops)
	}
	render()
	for _, i := range []int{29, 0, 15} {
		tb.Reveal(items[i].ID)
		render()
		render()
		pos := tb.list.Position
		assert.GreaterOrEqual(t, i, pos.First, "tab %d is not in view: %+v", i, pos)
		assert.Less(t, i, pos.First+pos.Count, "tab %d is not in view: %+v", i, pos)
		assert.False(t, i == pos.First && pos.Offset != 0, "tab %d is not in view: %+v", i, pos)
	}
}
