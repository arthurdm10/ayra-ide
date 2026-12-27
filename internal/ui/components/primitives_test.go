package components

import (
	"image"
	"image/color"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestContext(ops *op.Ops, router *input.Router, maxW, maxH int, pxPerDp float32) layout.Context {
	return layout.Context{
		Ops:    ops,
		Source: router.Source(),
		Metric: unit.Metric{PxPerDp: pxPerDp, PxPerSp: pxPerDp},
		Constraints: layout.Constraints{
			Max: image.Pt(maxW, maxH),
		},
	}
}

func resolveTestTheme(themeID string, uiScale float32) *uitheme.ResolvedTheme {
	cfg := config.DefaultConfig()
	cfg.Theme = themeID
	cfg.Accessibility.UIScale = uiScale
	return uitheme.Resolve(cfg, "", nil)
}

func TestPrimitivesSmokeAcrossThemes(t *testing.T) {
	t.Parallel()

	themes := []struct {
		id       string
		wantDark bool
	}{
		{id: "tokyo-night", wantDark: true},
		{id: "high-contrast-light", wantDark: false},
	}

	const (
		viewportW = 640
		viewportH = 360
	)

	for _, tc := range themes {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()

			th := resolveTestTheme(tc.id, 1.0)
			require.Equal(t, tc.wantDark, th.Palette.Dark, "theme %q Dark", tc.id)

			var router input.Router
			var ops op.Ops

			// FillRect
			ops.Reset()
			gtx := newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			FillRect(gtx, th.Palette.PanelBg)

			// HDivider
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			hDims := HDivider(gtx, th.Palette.Border)
			assert.Equal(t, viewportW, hDims.Size.X, "HDivider dims")
			assert.Positive(t, hDims.Size.Y, "HDivider dims")

			// VDivider
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			vDims := VDivider(gtx, th.Palette.Border)
			assert.Positive(t, vDims.Size.X, "VDivider dims")
			assert.Equal(t, viewportH, vDims.Size.Y, "VDivider dims")

			// CompactButton (filled) — unfocused and focused
			var btnFilled widget.Clickable
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			bfDims := CompactButton(gtx, th, config.SectionMenu, &btnFilled, "Run", th.Palette.Success, true)
			assert.Positive(t, bfDims.Size.X, "CompactButton(filled) dims")
			assert.Positive(t, bfDims.Size.Y, "CompactButton(filled) dims")
			gtx.Execute(key.FocusCmd{Tag: &btnFilled})
			router.Frame(&ops)

			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			assert.True(t, gtx.Focused(&btnFilled), "expected filled CompactButton to receive focus after FocusCmd")
			bfFocusedDims := CompactButton(gtx, th, config.SectionMenu, &btnFilled, "Run", th.Palette.Success, true)
			assert.Positive(t, bfFocusedDims.Size.X, "CompactButton(filled, focused) dims")
			assert.Positive(t, bfFocusedDims.Size.Y, "CompactButton(filled, focused) dims")
			router.Frame(&ops)

			// CompactButton (outlined)
			var btnOutlined widget.Clickable
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			boDims := CompactButton(gtx, th, config.SectionMenu, &btnOutlined, "Step", th.Palette.Accent, false)
			assert.Positive(t, boDims.Size.X, "CompactButton(outlined) dims")
			assert.Positive(t, boDims.Size.Y, "CompactButton(outlined) dims")
			router.Frame(&ops)

			// Pill
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			pillDims := Pill(gtx, th, config.SectionRegisters, "ZF", th.Palette.FlagOnBg, th.Palette.FlagOnFg)
			assert.Positive(t, pillDims.Size.X)
			assert.Positive(t, pillDims.Size.Y)

			// PanelHeader (with and without subtitle)
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			hdrDims := PanelHeader(gtx, th, config.SectionRegisters, "REGISTERS", "x86-64")
			assert.Equal(t, viewportW, hdrDims.Size.X, "PanelHeader(with subtitle) dims")
			assert.Positive(t, hdrDims.Size.Y, "PanelHeader(with subtitle) dims")

			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			hdrNoSubDims := PanelHeader(gtx, th, config.SectionConsole, "CONSOLE", "")
			assert.Equal(t, viewportW, hdrNoSubDims.Size.X, "PanelHeader(empty subtitle) dims")
			assert.Positive(t, hdrNoSubDims.Size.Y, "PanelHeader(empty subtitle) dims")

			// TextField — unfocused (hint) and focused (with text)
			var ed widget.Editor
			ops.Reset()
			gtx = newTestContext(&ops, &router, 200, viewportH, 1.0)
			tfHintDims := TextField(gtx, th, config.SectionConsole, &ed, "#7aa2f7")
			assert.Positive(t, tfHintDims.Size.X, "TextField(hint) dims")
			assert.Positive(t, tfHintDims.Size.Y, "TextField(hint) dims")
			assert.True(t, ed.SingleLine, "TextField did not enforce ed.SingleLine = true")
			gtx.Execute(key.FocusCmd{Tag: &ed})
			router.Frame(&ops)

			ed.SetText("#ff9e64")
			ops.Reset()
			gtx = newTestContext(&ops, &router, 200, viewportH, 1.0)
			assert.True(t, gtx.Focused(&ed), "expected TextField editor to receive focus after FocusCmd")
			tfFocusedDims := TextField(gtx, th, config.SectionConsole, &ed, "#7aa2f7")
			assert.Positive(t, tfFocusedDims.Size.X, "TextField(focused) dims")
			assert.Positive(t, tfFocusedDims.Size.Y, "TextField(focused) dims")
			router.Frame(&ops)
		})
	}
}

func TestPanelHeaderFullWidthFlexAlignment(t *testing.T) {
	t.Parallel()

	th := resolveTestTheme("tokyo-night", 1.0)
	var router input.Router
	var ops op.Ops

	const headerW = 520
	// Verify the foreground flex row itself spans the full width even when
	// gtx.Constraints.Min.X == 0 (regression check against zero-width Flexed collapse).
	ops.Reset()
	gtx := newTestContext(&ops, &router, headerW, 100, 1.0)
	fgDims := panelHeaderContent(gtx, th, config.SectionRegisters, "REGISTERS", "x86-64")
	require.Equal(t, headerW, fgDims.Size.X, "panelHeaderContent dims")
	require.Positive(t, fgDims.Size.Y, "panelHeaderContent dims")

	ops.Reset()
	gtx = newTestContext(&ops, &router, headerW, 100, 1.0)
	fgNoSubDims := panelHeaderContent(gtx, th, config.SectionConsole, "CONSOLE", "")
	require.Equal(t, headerW, fgNoSubDims.Size.X, "panelHeaderContent(no subtitle) dims")
	require.Positive(t, fgNoSubDims.Size.Y, "panelHeaderContent(no subtitle) dims")
}

func TestCompactButtonHoverAndClick(t *testing.T) {
	t.Parallel()

	for _, themeID := range []string{"tokyo-night", "high-contrast-light"} {
		t.Run(themeID, func(t *testing.T) {
			t.Parallel()

			th := resolveTestTheme(themeID, 1.0)
			var router input.Router
			var ops op.Ops
			var btn widget.Clickable

			// Initial layout to register pointer hit area.
			ops.Reset()
			gtx := newTestContext(&ops, &router, 400, 200, 1.0)
			dims := CompactButton(gtx, th, config.SectionMenu, &btn, "Debug", th.Palette.Accent, false)
			require.Positive(t, dims.Size.X, "CompactButton dims")
			require.Positive(t, dims.Size.Y, "CompactButton dims")
			router.Frame(&ops)

			center := f32.Pt(float32(dims.Size.X)/2, float32(dims.Size.Y)/2)

			// Hover pointer over button center.
			router.Queue(pointer.Event{
				Kind:     pointer.Move,
				Source:   pointer.Mouse,
				Position: center,
			})
			ops.Reset()
			gtx = newTestContext(&ops, &router, 400, 200, 1.0)
			_ = CompactButton(gtx, th, config.SectionMenu, &btn, "Debug", th.Palette.Accent, false)
			assert.True(t, btn.Hovered(), "expected CompactButton to be hovered after pointer.Move inside bounds")
			router.Frame(&ops)

			// Press and release to trigger a click.
			router.Queue(
				pointer.Event{
					Kind:     pointer.Press,
					Source:   pointer.Mouse,
					Buttons:  pointer.ButtonPrimary,
					Position: center,
				},
				pointer.Event{
					Kind:     pointer.Release,
					Source:   pointer.Mouse,
					Position: center,
				},
			)
			ops.Reset()
			gtx = newTestContext(&ops, &router, 400, 200, 1.0)
			assert.True(t, btn.Clicked(gtx), "expected CompactButton.Clicked(gtx) to return true after press+release")
			_ = CompactButton(gtx, th, config.SectionMenu, &btn, "Debug", th.Palette.Accent, false)
			router.Frame(&ops)
		})
	}
}

func TestTextFieldSelectionAndZeroEdgeCases(t *testing.T) {
	t.Parallel()

	th := resolveTestTheme("tokyo-night", 1.0)
	var router input.Router
	var ops op.Ops

	// Active text selection with unfocused and focused states.
	var ed widget.Editor
	ed.SetText("#7aa2f7")
	ed.SetCaret(0, 7)
	ed.PaintSelectionWhenUnfocused = true

	ops.Reset()
	gtx := newTestContext(&ops, &router, 200, 100, 1.0)
	selDims := TextField(gtx, th, config.SectionConsole, &ed, "#000000")
	assert.Positive(t, selDims.Size.X, "TextField(selected) dims")
	assert.Positive(t, selDims.Size.Y, "TextField(selected) dims")
	assert.True(t, ed.SingleLine, "TextField should enforce ed.SingleLine = true")
	assert.Equal(t, 7, ed.SelectionLen())
	router.Frame(&ops)

	// Zero-size and tiny constraints across all primitives must not panic.
	for _, sz := range []image.Point{{0, 0}, {2, 2}} {
		var btn widget.Clickable
		var emptyEd widget.Editor

		ops.Reset()
		gtx = newTestContext(&ops, &router, sz.X, sz.Y, 1.0)
		FillRect(gtx, th.Palette.Bg)

		ops.Reset()
		gtx = newTestContext(&ops, &router, sz.X, sz.Y, 1.0)
		hDims := HDivider(gtx, th.Palette.Border)
		assert.LessOrEqual(t, hDims.Size.X, sz.X)
		assert.LessOrEqual(t, hDims.Size.Y, sz.Y)

		ops.Reset()
		gtx = newTestContext(&ops, &router, sz.X, sz.Y, 1.0)
		vDims := VDivider(gtx, th.Palette.Border)
		assert.LessOrEqual(t, vDims.Size.X, sz.X)
		assert.LessOrEqual(t, vDims.Size.Y, sz.Y)

		ops.Reset()
		gtx = newTestContext(&ops, &router, sz.X, sz.Y, 1.0)
		_ = CompactButton(gtx, th, config.SectionMenu, &btn, "", th.Palette.Accent, true)

		ops.Reset()
		gtx = newTestContext(&ops, &router, sz.X, sz.Y, 1.0)
		_ = Pill(gtx, th, config.SectionRegisters, "", th.Palette.FlagOffBg, th.Palette.FlagOffFg)

		ops.Reset()
		gtx = newTestContext(&ops, &router, sz.X, sz.Y, 1.0)
		_ = PanelHeader(gtx, th, config.SectionConsole, "", "")

		ops.Reset()
		gtx = newTestContext(&ops, &router, sz.X, sz.Y, 1.0)
		_ = TextField(gtx, th, config.SectionConsole, &emptyEd, "")
	}
}

func TestAdjustHoverDarkAndLightContrast(t *testing.T) {
	t.Parallel()

	darkTh := resolveTestTheme("tokyo-night", 1.0)
	darkHover := adjustHover(darkTh.Palette.HeaderBg, darkTh.Palette.Dark, hoverContrastDelta)
	assert.Greater(t, darkHover.R, darkTh.Palette.HeaderBg.R)
	assert.Greater(t, darkHover.G, darkTh.Palette.HeaderBg.G)
	assert.Greater(t, darkHover.B, darkTh.Palette.HeaderBg.B)
	assert.Equal(t, darkTh.Palette.HeaderBg.A, darkHover.A, "dark hover alpha")

	lightTh := resolveTestTheme("high-contrast-light", 1.0)
	lightHover := adjustHover(lightTh.Palette.HeaderBg, lightTh.Palette.Dark, hoverContrastDelta)
	assert.Less(t, lightHover.R, lightTh.Palette.HeaderBg.R)
	assert.Less(t, lightHover.G, lightTh.Palette.HeaderBg.G)
	assert.Less(t, lightHover.B, lightTh.Palette.HeaderBg.B)
	assert.Equal(t, lightTh.Palette.HeaderBg.A, lightHover.A, "light hover alpha")

	// Verify channel clamping at 255 and 0.
	white := color.NRGBA{R: 250, G: 255, B: 245, A: 0x80}
	got := adjustHover(white, true, 20)
	assert.Equal(t, color.NRGBA{R: 255, G: 255, B: 255, A: 0x80}, got, "lighten clamp = %+v, want {255 255 255 128}", got)
	black := color.NRGBA{R: 5, G: 0, B: 10, A: 0x80}
	got = adjustHover(black, false, 20)
	assert.Equal(t, color.NRGBA{R: 0, G: 0, B: 0, A: 0x80}, got, "darken clamp = %+v, want {0 0 0 128}", got)
}

func TestPrimitivesRespondToUIScale(t *testing.T) {
	t.Parallel()

	th := resolveTestTheme("tokyo-night", 1.0)

	var router input.Router
	var ops op.Ops
	var btn widget.Clickable
	var ed widget.Editor
	ed.SetText("#7aa2f7")

	// UI scale lives in the Gio metric, so scaling the metric must grow the
	// primitives while the theme stays at its unscaled sizes.
	ctx := func(w, h int, scale float32) layout.Context {
		gtx := newTestContext(&ops, &router, w, h, 1.0)
		gtx.Metric = uitheme.ScaleMetric(gtx.Metric, scale)
		return gtx
	}
	measure := func(scale float32) (btnH, pillH, hdrH, tfH int) {
		ops.Reset()
		btnH = CompactButton(ctx(400, 200, scale), th, config.SectionMenu, &btn, "Build", th.Palette.Accent, true).Size.Y
		ops.Reset()
		pillH = Pill(ctx(400, 200, scale), th, config.SectionRegisters, "CF", th.Palette.FlagOnBg, th.Palette.FlagOnFg).Size.Y
		ops.Reset()
		hdrH = PanelHeader(ctx(400, 200, scale), th, config.SectionRegisters, "REGISTERS", "64-bit").Size.Y
		ops.Reset()
		tfH = TextField(ctx(200, 200, scale), th, config.SectionConsole, &ed, "#000000").Size.Y
		return btnH, pillH, hdrH, tfH
	}

	b1, p1, h1, t1 := measure(1.0)
	b2, p2, h2, t2 := measure(1.5)

	assert.Greater(t, b2, b1, "CompactButton height did not scale with UIScale: 1.0")
	assert.Greater(t, p2, p1, "Pill height did not scale with UIScale: 1.0")
	assert.Greater(t, h2, h1, "PanelHeader height did not scale with UIScale: 1.0")
	assert.Greater(t, t2, t1, "TextField height did not scale with UIScale: 1.0")
}

func TestVectorIconsDecodeAndRender(t *testing.T) {
	t.Parallel()

	allIcons := []IconID{
		IconPlay,
		IconDebug,
		IconStop,
		IconRefresh,
		IconClose,
		IconAdd,
		IconRemove,
		IconChevronLeft,
		IconChevronRight,
		IconTreeExpanded,
		IconTreeCollapsed,
		IconDirtyDot,
		IconDelta,
	}

	th := uitheme.Resolve(config.DefaultConfig(), "", uitheme.NewFontRegistry())
	var router input.Router
	var ops op.Ops

	for _, id := range allIcons {
		t.Run("icon", func(t *testing.T) {
			t.Parallel()
			var localOps op.Ops
			var localRouter input.Router
			gtx := newTestContext(&localOps, &localRouter, 200, 100, 1.0)
			dims := DrawIcon(gtx, id, 16, th.Palette.Accent)
			assert.Positive(t, dims.Size.X, "DrawIcon(%d) dims", id)
			assert.Positive(t, dims.Size.Y, "DrawIcon(%d) dims", id)
		})
	}

	var iconBtn, withIconBtn widget.Clickable
	ops.Reset()
	d := CompactIconButton(newTestContext(&ops, &router, 200, 100, 1.0), th, config.SectionWorkspace, &iconBtn, IconRefresh, "Refresh", th.Palette.Accent, false)
	assert.Positive(t, d.Size.X, "CompactIconButton dims")
	assert.Positive(t, d.Size.Y, "CompactIconButton dims")
	ops.Reset()
	d = CompactButtonWithIcon(newTestContext(&ops, &router, 200, 100, 1.0), th, config.SectionMenu, &withIconBtn, IconPlay, "Run", th.Palette.Success, true)
	assert.Positive(t, d.Size.X, "CompactButtonWithIcon dims")
	assert.Positive(t, d.Size.Y, "CompactButtonWithIcon dims")
	ops.Reset()
	d = IconPill(newTestContext(&ops, &router, 200, 100, 1.0), th, config.SectionRegisters, IconDelta, th.Palette.HeaderBg, th.Palette.RegChanged)
	assert.Positive(t, d.Size.X, "IconPill dims")
	assert.Positive(t, d.Size.Y, "IconPill dims")
}

func TestDrawIconUsesSpScalingAndRespectsZeroBounds(t *testing.T) {
	t.Parallel()

	th := resolveTestTheme("tokyo-night", 1.0)
	var router input.Router
	var ops op.Ops

	makeGtx := func(maxW, maxH int, pxPerDp, pxPerSp float32) layout.Context {
		return layout.Context{
			Ops:    &ops,
			Source: router.Source(),
			Metric: unit.Metric{PxPerDp: pxPerDp, PxPerSp: pxPerSp},
			Constraints: layout.Constraints{
				Max: image.Pt(maxW, maxH),
			},
		}
	}

	ops.Reset()
	d1 := DrawIcon(makeGtx(200, 100, 1.0, 1.0), IconPlay, unit.Sp(16), th.Palette.Accent)
	ops.Reset()
	d2 := DrawIcon(makeGtx(200, 100, 1.0, 2.0), IconPlay, unit.Sp(16), th.Palette.Accent)
	require.Equal(t, image.Pt(16, 16), d1.Size, "DrawIcon Sp scaling")
	require.Equal(t, image.Pt(32, 32), d2.Size, "DrawIcon Sp scaling")

	for _, maxSz := range []image.Point{{0, 100}, {100, 0}, {0, 0}} {
		ops.Reset()
		assert.Equal(t, image.Point{}, DrawIcon(makeGtx(maxSz.X, maxSz.Y, 1.0, 1.0), IconPlay, unit.Sp(16), th.Palette.Accent).Size, "DrawIcon with max=%v", maxSz)
	}
}

func TestSteadyCaretRect(t *testing.T) {
	t.Parallel()

	got := SteadyCaretRect(f32.Pt(10.4, 20), 14, 1)
	assert.Equal(t, image.Rect(9, 6, 11, 25), got, "SteadyCaretRect")
}

func TestFlowWraps(t *testing.T) {
	box := func(w, h int) layout.Widget {
		return func(layout.Context) layout.Dimensions { return layout.Dimensions{Size: image.Pt(w, h)} }
	}
	var ops op.Ops
	var router input.Router
	gtx := newTestContext(&ops, &router, 100, 500, 1)
	assert.Equal(t, image.Pt(100, 10), Flow(gtx, 10, box(45, 10), box(45, 10)).Size, "exact fit")
	assert.Equal(t, image.Pt(96, 30), Flow(gtx, 10, box(46, 10), box(40, 10), box(46, 10)).Size, "third child wraps")
	assert.Equal(t, image.Pt(45, 10), Flow(gtx, 10, box(45, 10), box(0, 0)).Size, "empty child takes no gap")
	assert.Equal(t, image.Point{}, Flow(gtx, 10).Size)
	gtx.Constraints.Min.X = 100
	assert.Equal(t, image.Pt(100, 10), Flow(gtx, 10, box(45, 10)).Size, "fills the minimum width, so a parent does not center it")
}
