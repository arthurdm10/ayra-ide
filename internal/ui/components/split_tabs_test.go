package components

import (
	"fmt"
	"image"
	"math"
	"testing"

	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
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
	if dims.Size != image.Pt(totalW, totalH) {
		t.Fatalf("SplitPane dims = %v, want (%d,%d)", dims.Size, totalW, totalH)
	}
	barPx := 5
	if got := firstSize.X + barPx + secondSize.X; got != totalW {
		t.Fatalf("firstW(%d) + bar(%d) + secondW(%d) = %d, want %d", firstSize.X, barPx, secondSize.X, got, totalW)
	}
	if firstSize.Y != totalH || secondSize.Y != totalH {
		t.Fatalf("child heights = (%d, %d), want (%d, %d)", firstSize.Y, secondSize.Y, totalH, totalH)
	}

	// Hover over divider at x=500, y=300.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Position: f32.Pt(500, 300),
	})
	render()
	if !sp.hovered {
		t.Errorf("expected SplitPane divider to be hovered after pointer.Move at (500,300)")
	}

	// Press on divider at (500, 300).
	router.Queue(pointer.Event{
		Kind:     pointer.Press,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(500, 300),
	})
	render()
	if !sp.dragging {
		t.Fatalf("expected SplitPane to enter dragging state on pointer.Press")
	}

	// Drag to (700, 300) -> Ratio should move to ~0.70.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(700, 300),
	})
	render()
	if math.Abs(float64(sp.Ratio-0.70)) > 0.01 {
		t.Errorf("Ratio after drag to x=700 = %.4f, want ~0.70", sp.Ratio)
	}
	if got := firstSize.X + barPx + secondSize.X; got != totalW {
		t.Errorf("after drag: firstW(%d) + bar(%d) + secondW(%d) = %d, want %d", firstSize.X, barPx, secondSize.X, got, totalW)
	}

	// Drag to (995, 300) -> clamps to MaxRatio (0.88) and keeps resize cursor steady.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(995, 300),
	})
	render()
	if math.Abs(float64(sp.Ratio-0.88)) > 0.001 {
		t.Errorf("Ratio after drag to x=995 = %.4f, want 0.88", sp.Ratio)
	}
	if got := router.Cursor(); got != pointer.CursorColResize {
		t.Errorf("cursor while dragging past MaxRatio = %v, want %v", got, pointer.CursorColResize)
	}

	// Drag back to (500, 300) after clamping -> must cleanly return to ~0.50 without drift.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(500, 300),
	})
	render()
	if math.Abs(float64(sp.Ratio-0.50)) > 0.01 {
		t.Errorf("Ratio after dragging back to x=500 = %.4f, want ~0.50", sp.Ratio)
	}

	// Drag to (5, 300) -> clamps to MinRatio (0.12).
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(5, 300),
	})
	render()
	if math.Abs(float64(sp.Ratio-0.12)) > 0.001 {
		t.Errorf("Ratio after drag to x=5 = %.4f, want 0.12", sp.Ratio)
	}

	// Release ends drag.
	router.Queue(pointer.Event{
		Kind:     pointer.Release,
		Source:   pointer.Mouse,
		Position: f32.Pt(5, 300),
	})
	render()
	if sp.dragging {
		t.Errorf("expected SplitPane dragging to be false after pointer.Release")
	}

	// Move pointer away from divider -> clears hover.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Position: f32.Pt(10, 10),
	})
	render()
	if sp.hovered {
		t.Errorf("expected SplitPane hovered to be false after moving pointer away")
	}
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
	if dims.Size != image.Pt(totalW, totalH) {
		t.Fatalf("SplitPane dims = %v, want (%d,%d)", dims.Size, totalW, totalH)
	}
	barPx := 5
	if got := firstSize.Y + barPx + secondSize.Y; got != totalH {
		t.Fatalf("firstH(%d) + bar(%d) + secondH(%d) = %d, want %d", firstSize.Y, barPx, secondSize.Y, got, totalH)
	}
	if firstSize.X != totalW || secondSize.X != totalW {
		t.Fatalf("child widths = (%d, %d), want (%d, %d)", firstSize.X, secondSize.X, totalW, totalW)
	}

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
	if math.Abs(float64(sp.Ratio-0.30)) > 0.01 {
		t.Errorf("vertical Ratio after drag to y=300 = %.4f, want ~0.30", sp.Ratio)
	}
	if got := firstSize.Y + barPx + secondSize.Y; got != totalH {
		t.Errorf("after vertical drag: firstH(%d) + bar(%d) + secondH(%d) = %d, want %d", firstSize.Y, barPx, secondSize.Y, got, totalH)
	}

	// Drag to bottom edge -> clamps to 0.88.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(400, 995),
	})
	render()
	if math.Abs(float64(sp.Ratio-0.88)) > 0.001 {
		t.Errorf("vertical Ratio after drag to y=995 = %.4f, want 0.88", sp.Ratio)
	}

	// Drag to top edge -> clamps to 0.12.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Buttons:  pointer.ButtonPrimary,
		Position: f32.Pt(400, 5),
	})
	render()
	if math.Abs(float64(sp.Ratio-0.12)) > 0.001 {
		t.Errorf("vertical Ratio after drag to y=5 = %.4f, want 0.12", sp.Ratio)
	}

	// Release.
	router.Queue(pointer.Event{
		Kind:     pointer.Release,
		Source:   pointer.Mouse,
		Position: f32.Pt(400, 5),
	})
	render()
	if sp.dragging {
		t.Errorf("expected vertical SplitPane dragging to be false after release")
	}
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

	if dims.Size != image.Pt(600, 400) {
		t.Errorf("zero-value SplitPane dims = %v, want (600,400)", dims.Size)
	}
	if math.Abs(float64(sp.Ratio-0.5)) > 0.001 {
		t.Errorf("zero-value SplitPane Ratio = %.4f, want 0.5", sp.Ratio)
	}

	// Out-of-bounds ratios and tiny/zero viewports must clamp safely without panicking.
	for _, r := range []float32{-0.5, 0, 0.02, 0.99, 1.5} {
		sp2 := SplitPane{Ratio: r}
		for _, sz := range []image.Point{{0, 0}, {2, 2}, {400, 300}} {
			ops.Reset()
			gtx := newTestContext(&ops, &router, sz.X, sz.Y, 1.0)
			d := sp2.Layout(gtx, th, nil, nil)
			if d.Size != sz {
				t.Errorf("SplitPane(ratio=%.2f, sz=%v) dims = %v, want %v", r, sz, d.Size, sz)
			}
			if sp2.Ratio < 0.12 || sp2.Ratio > 0.88 {
				t.Errorf("SplitPane(ratio=%.2f) clamped Ratio = %.4f, outside [0.12, 0.88]", r, sp2.Ratio)
			}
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
		if d.Size != tc.want {
			t.Errorf("SplitPane(%s) dims = %v, want %v", tc.name, d.Size, tc.want)
		}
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
	if dims.Size.X != viewportW {
		t.Fatalf("TabBar width = %d, want %d", dims.Size.X, viewportW)
	}
	if dims.Size.Y <= 0 || dims.Size.Y >= viewportH {
		t.Fatalf("TabBar height = %d, want (0, %d)", dims.Size.Y, viewportH)
	}
	if act.Kind != TabNone {
		t.Fatalf("initial TabAction = %+v, want TabNone", act)
	}
	if len(tb.btns) != 2 {
		t.Fatalf("len(tb.btns) = %d, want 2", len(tb.btns))
	}

	// Verify keyboard focus ring paths on select, close, and new buttons.
	for _, tag := range []any{&tb.btns["a.s"].selectBtn, &tb.btns["a.s"].closeBtn, &tb.newBtn} {
		ops.Reset()
		gtx := newTestContext(&ops, &router, viewportW, viewportH, 1.0)
		gtx.Execute(key.FocusCmd{Tag: tag})
		_, _ = tb.Layout(gtx, th, items)
		router.Frame(&ops)

		ops.Reset()
		gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
		if !gtx.Focused(tag) {
			t.Errorf("expected button %T to receive focus", tag)
		}
		_, _ = tb.Layout(gtx, th, items)
		router.Frame(&ops)
	}

	// Select b.s.
	tb.btns["b.s"].selectBtn.Click()
	_, act = render(items)
	if act != (TabAction{Kind: TabSelect, ID: "b.s"}) {
		t.Errorf("select action = %+v, want {TabSelect b.s}", act)
	}

	// Close a.s.
	tb.btns["a.s"].closeBtn.Click()
	_, act = render(items)
	if act != (TabAction{Kind: TabClose, ID: "a.s"}) {
		t.Errorf("close action = %+v, want {TabClose a.s}", act)
	}

	// Close takes precedence over select if both fire on the same tab.
	tb.btns["a.s"].selectBtn.Click()
	tb.btns["a.s"].closeBtn.Click()
	_, act = render(items)
	if act != (TabAction{Kind: TabClose, ID: "a.s"}) {
		t.Errorf("close-vs-select precedence action = %+v, want {TabClose a.s}", act)
	}

	// New tab via + button.
	tb.newBtn.Click()
	_, act = render(items)
	if act != (TabAction{Kind: TabNew}) {
		t.Errorf("new tab action = %+v, want {TabNew}", act)
	}

	// Removing a.s must prune its button state from tb.btns.
	remaining := items[1:]
	_, act = render(remaining)
	if act.Kind != TabNone {
		t.Errorf("post-prune action = %+v, want TabNone", act)
	}
	if _, exists := tb.btns["a.s"]; exists {
		t.Errorf("expected closed tab \"a.s\" to be pruned from tb.btns")
	}
	if len(tb.btns) != 1 {
		t.Errorf("len(tb.btns) after prune = %d, want 1", len(tb.btns))
	}

	// Zero-value TabBar with empty items must work safely without panicking
	// and match the uniform row height of a populated TabBar.
	var zeroTB TabBar
	ops.Reset()
	gtx := newTestContext(&ops, &router, viewportW, viewportH, 1.0)
	zDims, zAct := zeroTB.Layout(gtx, th, nil)
	router.Frame(&ops)
	if zDims.Size.X != viewportW || zDims.Size.Y <= 0 {
		t.Errorf("zero-value empty TabBar dims = %v, want (%d, >0)", zDims.Size, viewportW)
	}
	if zDims.Size.Y != dims.Size.Y {
		t.Errorf("empty TabBar height = %d, want uniform height %d", zDims.Size.Y, dims.Size.Y)
	}
	if zAct.Kind != TabNone {
		t.Errorf("zero-value empty TabBar action = %+v, want TabNone", zAct)
	}

	// Tabs without ENTRY badge must have the exact same row height as tabs with ENTRY.
	plainDims, _ := render([]TabItem{
		{ID: "plain.s", Title: "plain.s", Active: true},
	})
	if plainDims.Size.Y != dims.Size.Y {
		t.Errorf("plain TabBar height = %d, want %d (matching ENTRY tab bar)", plainDims.Size.Y, dims.Size.Y)
	}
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

	if tabADims.Size.Y != rowH || tabBDims.Size.Y != rowH {
		t.Fatalf("tab heights = (%d, %d), want both equal to TabBar height %d", tabADims.Size.Y, tabBDims.Size.Y, rowH)
	}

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
	if got := clickAt(selectX, midY); got != (TabAction{Kind: TabSelect, ID: "b.s"}) {
		t.Errorf("pointer click on b.s title at (%.1f, %.1f) = %+v, want {TabSelect b.s}", selectX, midY, got)
	}

	// Click tab a.s close button ("×") near its right edge -> TabClose("a.s").
	closeX := float32(tabADims.Size.X) - 12
	if got := clickAt(closeX, midY); got != (TabAction{Kind: TabClose, ID: "a.s"}) {
		t.Errorf("pointer click on a.s close button at (%.1f, %.1f) = %+v, want {TabClose a.s}", closeX, midY, got)
	}

	// Click trailing "+" button near the right edge of the TabBar -> TabNew.
	newX := float32(viewportW) - 16
	if got := clickAt(newX, midY); got != (TabAction{Kind: TabNew}) {
		t.Errorf("pointer click on + button at (%.1f, %.1f) = %+v, want {TabNew}", newX, midY, got)
	}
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
		if pos := tb.list.Position; i < pos.First || i >= pos.First+pos.Count || (i == pos.First && pos.Offset != 0) {
			t.Errorf("tab %d is not in view: %+v", i, pos)
		}
	}
}
