package components

import (
	"image"
	"image/color"
	"testing"

	"asm-ide/internal/config"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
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
			if th.Palette.Dark != tc.wantDark {
				t.Fatalf("theme %q Dark = %v, want %v", tc.id, th.Palette.Dark, tc.wantDark)
			}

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
			if hDims.Size.X != viewportW || hDims.Size.Y <= 0 {
				t.Errorf("HDivider dims = %v, want (%d, >0)", hDims.Size, viewportW)
			}

			// VDivider
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			vDims := VDivider(gtx, th.Palette.Border)
			if vDims.Size.X <= 0 || vDims.Size.Y != viewportH {
				t.Errorf("VDivider dims = %v, want (>0, %d)", vDims.Size, viewportH)
			}

			// CompactButton (filled) — unfocused and focused
			var btnFilled widget.Clickable
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			bfDims := CompactButton(gtx, th, config.SectionMenu, &btnFilled, "Run", th.Palette.Success, true)
			if bfDims.Size.X <= 0 || bfDims.Size.Y <= 0 {
				t.Errorf("CompactButton(filled) dims = %v, want non-zero", bfDims.Size)
			}
			gtx.Execute(key.FocusCmd{Tag: &btnFilled})
			router.Frame(&ops)

			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			if !gtx.Focused(&btnFilled) {
				t.Errorf("expected filled CompactButton to receive focus after FocusCmd")
			}
			bfFocusedDims := CompactButton(gtx, th, config.SectionMenu, &btnFilled, "Run", th.Palette.Success, true)
			if bfFocusedDims.Size.X <= 0 || bfFocusedDims.Size.Y <= 0 {
				t.Errorf("CompactButton(filled, focused) dims = %v, want non-zero", bfFocusedDims.Size)
			}
			router.Frame(&ops)

			// CompactButton (outlined)
			var btnOutlined widget.Clickable
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			boDims := CompactButton(gtx, th, config.SectionMenu, &btnOutlined, "Step", th.Palette.Accent, false)
			if boDims.Size.X <= 0 || boDims.Size.Y <= 0 {
				t.Errorf("CompactButton(outlined) dims = %v, want non-zero", boDims.Size)
			}
			router.Frame(&ops)

			// Pill
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			pillDims := Pill(gtx, th, config.SectionRegisters, "ZF", th.Palette.FlagOnBg, th.Palette.FlagOnFg)
			if pillDims.Size.X <= 0 || pillDims.Size.Y <= 0 {
				t.Errorf("Pill dims = %v, want non-zero", pillDims.Size)
			}

			// PanelHeader (with and without subtitle)
			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			hdrDims := PanelHeader(gtx, th, config.SectionRegisters, "REGISTERS", "x86-64")
			if hdrDims.Size.X != viewportW || hdrDims.Size.Y <= 0 {
				t.Errorf("PanelHeader(with subtitle) dims = %v, want (%d, >0)", hdrDims.Size, viewportW)
			}

			ops.Reset()
			gtx = newTestContext(&ops, &router, viewportW, viewportH, 1.0)
			hdrNoSubDims := PanelHeader(gtx, th, config.SectionConsole, "CONSOLE", "")
			if hdrNoSubDims.Size.X != viewportW || hdrNoSubDims.Size.Y <= 0 {
				t.Errorf("PanelHeader(empty subtitle) dims = %v, want (%d, >0)", hdrNoSubDims.Size, viewportW)
			}

			// TextField — unfocused (hint) and focused (with text)
			var ed widget.Editor
			ops.Reset()
			gtx = newTestContext(&ops, &router, 200, viewportH, 1.0)
			tfHintDims := TextField(gtx, th, config.SectionConsole, &ed, "#7aa2f7")
			if tfHintDims.Size.X <= 0 || tfHintDims.Size.Y <= 0 {
				t.Errorf("TextField(hint) dims = %v, want non-zero", tfHintDims.Size)
			}
			if !ed.SingleLine {
				t.Errorf("TextField did not enforce ed.SingleLine = true")
			}
			gtx.Execute(key.FocusCmd{Tag: &ed})
			router.Frame(&ops)

			ed.SetText("#ff9e64")
			ops.Reset()
			gtx = newTestContext(&ops, &router, 200, viewportH, 1.0)
			if !gtx.Focused(&ed) {
				t.Errorf("expected TextField editor to receive focus after FocusCmd")
			}
			tfFocusedDims := TextField(gtx, th, config.SectionConsole, &ed, "#7aa2f7")
			if tfFocusedDims.Size.X <= 0 || tfFocusedDims.Size.Y <= 0 {
				t.Errorf("TextField(focused) dims = %v, want non-zero", tfFocusedDims.Size)
			}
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
	if fgDims.Size.X != headerW || fgDims.Size.Y <= 0 {
		t.Fatalf("panelHeaderContent dims = %v, want (%d, >0)", fgDims.Size, headerW)
	}

	ops.Reset()
	gtx = newTestContext(&ops, &router, headerW, 100, 1.0)
	fgNoSubDims := panelHeaderContent(gtx, th, config.SectionConsole, "CONSOLE", "")
	if fgNoSubDims.Size.X != headerW || fgNoSubDims.Size.Y <= 0 {
		t.Fatalf("panelHeaderContent(no subtitle) dims = %v, want (%d, >0)", fgNoSubDims.Size, headerW)
	}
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
			if dims.Size.X <= 0 || dims.Size.Y <= 0 {
				t.Fatalf("CompactButton dims = %v, want non-zero", dims.Size)
			}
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
			if !btn.Hovered() {
				t.Errorf("expected CompactButton to be hovered after pointer.Move inside bounds")
			}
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
			if !btn.Clicked(gtx) {
				t.Errorf("expected CompactButton.Clicked(gtx) to return true after press+release")
			}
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
	if selDims.Size.X <= 0 || selDims.Size.Y <= 0 {
		t.Errorf("TextField(selected) dims = %v, want non-zero", selDims.Size)
	}
	if !ed.SingleLine {
		t.Errorf("TextField should enforce ed.SingleLine = true")
	}
	if ed.SelectionLen() != 7 {
		t.Errorf("SelectionLen = %d, want 7", ed.SelectionLen())
	}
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
		if hDims.Size.X > sz.X || hDims.Size.Y > sz.Y {
			t.Errorf("HDivider(%v) exceeded constraints: %v", sz, hDims.Size)
		}

		ops.Reset()
		gtx = newTestContext(&ops, &router, sz.X, sz.Y, 1.0)
		vDims := VDivider(gtx, th.Palette.Border)
		if vDims.Size.X > sz.X || vDims.Size.Y > sz.Y {
			t.Errorf("VDivider(%v) exceeded constraints: %v", sz, vDims.Size)
		}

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
	if darkHover.R <= darkTh.Palette.HeaderBg.R || darkHover.G <= darkTh.Palette.HeaderBg.G || darkHover.B <= darkTh.Palette.HeaderBg.B {
		t.Errorf("dark hover %+v should be lighter than HeaderBg %+v", darkHover, darkTh.Palette.HeaderBg)
	}
	if darkHover.A != darkTh.Palette.HeaderBg.A {
		t.Errorf("dark hover alpha = %d, want %d", darkHover.A, darkTh.Palette.HeaderBg.A)
	}

	lightTh := resolveTestTheme("high-contrast-light", 1.0)
	lightHover := adjustHover(lightTh.Palette.HeaderBg, lightTh.Palette.Dark, hoverContrastDelta)
	if lightHover.R >= lightTh.Palette.HeaderBg.R || lightHover.G >= lightTh.Palette.HeaderBg.G || lightHover.B >= lightTh.Palette.HeaderBg.B {
		t.Errorf("light hover %+v should be darker than HeaderBg %+v", lightHover, lightTh.Palette.HeaderBg)
	}
	if lightHover.A != lightTh.Palette.HeaderBg.A {
		t.Errorf("light hover alpha = %d, want %d", lightHover.A, lightTh.Palette.HeaderBg.A)
	}

	// Verify channel clamping at 255 and 0.
	white := color.NRGBA{R: 250, G: 255, B: 245, A: 0x80}
	if got := adjustHover(white, true, 20); got != (color.NRGBA{R: 255, G: 255, B: 255, A: 0x80}) {
		t.Errorf("lighten clamp = %+v, want {255 255 255 128}", got)
	}
	black := color.NRGBA{R: 5, G: 0, B: 10, A: 0x80}
	if got := adjustHover(black, false, 20); got != (color.NRGBA{R: 0, G: 0, B: 0, A: 0x80}) {
		t.Errorf("darken clamp = %+v, want {0 0 0 128}", got)
	}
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

	if b2 <= b1 {
		t.Errorf("CompactButton height did not scale with UIScale: 1.0=%d, 1.5=%d", b1, b2)
	}
	if p2 <= p1 {
		t.Errorf("Pill height did not scale with UIScale: 1.0=%d, 1.5=%d", p1, p2)
	}
	if h2 <= h1 {
		t.Errorf("PanelHeader height did not scale with UIScale: 1.0=%d, 1.5=%d", h1, h2)
	}
	if t2 <= t1 {
		t.Errorf("TextField height did not scale with UIScale: 1.0=%d, 1.5=%d", t1, t2)
	}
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
			if dims := DrawIcon(gtx, id, 16, th.Palette.Accent); dims.Size.X <= 0 || dims.Size.Y <= 0 {
				t.Errorf("DrawIcon(%d) dims = %v, want positive size", id, dims.Size)
			}
		})
	}

	var iconBtn, withIconBtn widget.Clickable
	ops.Reset()
	if d := CompactIconButton(newTestContext(&ops, &router, 200, 100, 1.0), th, config.SectionWorkspace, &iconBtn, IconRefresh, th.Palette.Accent, false); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Errorf("CompactIconButton dims = %v, want positive size", d.Size)
	}
	ops.Reset()
	if d := CompactButtonWithIcon(newTestContext(&ops, &router, 200, 100, 1.0), th, config.SectionMenu, &withIconBtn, IconPlay, "Run", th.Palette.Success, true); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Errorf("CompactButtonWithIcon dims = %v, want positive size", d.Size)
	}
	ops.Reset()
	if d := IconPill(newTestContext(&ops, &router, 200, 100, 1.0), th, config.SectionRegisters, IconDelta, th.Palette.HeaderBg, th.Palette.RegChanged); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Errorf("IconPill dims = %v, want positive size", d.Size)
	}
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
	if d1.Size != image.Pt(16, 16) || d2.Size != image.Pt(32, 32) {
		t.Fatalf("DrawIcon Sp scaling = %v and %v, want (16,16) and (32,32)", d1.Size, d2.Size)
	}

	for _, maxSz := range []image.Point{{0, 100}, {100, 0}, {0, 0}} {
		ops.Reset()
		if d := DrawIcon(makeGtx(maxSz.X, maxSz.Y, 1.0, 1.0), IconPlay, unit.Sp(16), th.Palette.Accent); d.Size != (image.Point{}) {
			t.Errorf("DrawIcon with max=%v returned %v, want (0,0)", maxSz, d.Size)
		}
	}
}

func TestSteadyCaretRect(t *testing.T) {
	t.Parallel()

	got := SteadyCaretRect(f32.Pt(10.4, 20), 14, 1)
	if want := image.Rect(9, 6, 11, 25); got != want {
		t.Errorf("SteadyCaretRect = %v, want %v", got, want)
	}
}
