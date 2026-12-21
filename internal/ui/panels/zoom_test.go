package panels

import (
	"math"
	"testing"
	"time"

	"asm-ide/internal/config"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/unit"
)

func TestZoomShortcutsPersist(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)

	near := func(got, want float32) bool { return math.Abs(float64(got-want)) < 1e-6 }

	ts.press("=", key.ModCtrl)
	ts.press("=", key.ModCtrl)
	if got := ts.scale(); !near(got, 1.2) {
		t.Fatalf("UIScale after Ctrl+= x2 = %v, want 1.2", got)
	}
	// The disk write runs on a background goroutine; wait for it.
	var saved config.Config
	for range 200 {
		saved, _, _ = config.Load(ts.cfgPath)
		if near(saved.Accessibility.UIScale, 1.2) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !near(saved.Accessibility.UIScale, 1.2) {
		t.Errorf("persisted UIScale = %v, want 1.2", saved.Accessibility.UIScale)
	}

	ts.press("-", key.ModCtrl)
	if got := ts.scale(); !near(got, 1.1) {
		t.Errorf("UIScale after Ctrl+- = %v, want 1.1", got)
	}
	ts.press("0", key.ModCtrl)
	if got := ts.scale(); !near(got, 1.0) {
		t.Errorf("UIScale after Ctrl+0 = %v, want 1.0", got)
	}
}

func TestShellLaysOutAtScaleExtremes(t *testing.T) {
	for _, scale := range []float32{0.75, 2.5} {
		ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = scale })
		for range 3 {
			ts.ops.Reset()
			dims := ts.shell.Layout(newTestLayoutContext(&ts.ops, &ts.router, 1280, 800))
			ts.router.Frame(&ts.ops)
			if dims.Size.X != 1280 || dims.Size.Y != 800 {
				t.Fatalf("scale %v: dims = %v, want 1280x800", scale, dims.Size)
			}
		}
	}
}

func TestEditorRelayoutsOnScaleChange(t *testing.T) {
	ts := newTestShell(t, nil)
	text := ""
	for range 40 {
		text += "    mov rax, rbx\n"
	}
	ts.shell.editor.SetText(text)
	ts.focus(ts.shell.editor)
	// Put the caret at the start of line 20 (17 runes per line).
	ts.shell.editor.SetCaret(20*17, 20*17)
	ts.frame()
	ts.frame()
	before := ts.shell.editor.CaretCoords().Y

	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.UIScale = 2.0 })
	ts.frame()
	ts.frame()
	after := ts.shell.editor.CaretCoords().Y

	if before <= 0 {
		t.Fatalf("caret Y at scale 1.0 = %v, want > 0", before)
	}
	if ratio := float64(after) / float64(before); ratio < 1.8 || ratio > 2.2 {
		t.Errorf("caret Y %v -> %v (x%.2f), want about x2", before, after, ratio)
	}
}

func TestBreakpointGutterWidthFollowsMetric(t *testing.T) {
	t.Parallel()

	g := NewBreakpointGutter(nil, nil)
	m := unit.Metric{PxPerDp: 1, PxPerSp: 1}
	width := func(m unit.Metric) int {
		gtx := layout.Context{Metric: m}
		return gtx.Dp(g.Width(gtx, nil, text.Parameters{}, 0))
	}
	one, two := width(m), width(uitheme.ScaleMetric(m, 2))
	if d := two - 2*one; d < -1 || d > 1 {
		t.Errorf("gutter width %d at 1x, %d at 2x, want 2x within 1px", one, two)
	}
}

func TestSettingsTogglesReduceMotion(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.shell.SetSettingsOpen(true)
	ts.frame()

	ts.shell.settings.btnReduceMotion.Click()
	ts.frame()
	if !ts.ctrl.Snapshot().Config.Accessibility.ReduceMotion {
		t.Fatal("ReduceMotion not enabled after clicking the row")
	}
	if !ts.shell.th.ReduceMotion {
		t.Error("shell theme did not pick up ReduceMotion on the same frame")
	}
	ts.shell.settings.btnReduceMotion.Click()
	ts.frame()
	if ts.ctrl.Snapshot().Config.Accessibility.ReduceMotion {
		t.Error("ReduceMotion still enabled after the second click")
	}
}

func TestSteadyCaretLaysOutWithFocus(t *testing.T) {
	ts := newTestShell(t, func(c *config.Config) { c.Accessibility.ReduceMotion = true })
	ts.focus(ts.shell.editor)
	ts.shell.editor.SetText("mov rax, rbx")
	ts.focus(&ts.shell.consoleInput)
	ts.focus(&ts.shell.memInput)
	ts.focus(ts.shell.editor)
	if !ts.focused(ts.shell.editor) {
		t.Fatal("editor lost focus")
	}
}
