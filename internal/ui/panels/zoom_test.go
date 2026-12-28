package panels

import (
	"math"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestZoomShortcutsPersist(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)

	near := func(got, want float32) bool { return math.Abs(float64(got-want)) < 1e-6 }

	ts.press("=", key.ModCtrl)
	ts.press("=", key.ModCtrl)
	got := ts.scale()
	require.True(t, near(got, 1.2), "UIScale after Ctrl+= x2 = %v, want 1.2", got)
	// The disk write runs on a background goroutine; wait for it.
	var saved config.Config
	for range 200 {
		saved, _, _ = config.Load(ts.cfgPath)
		if near(saved.Accessibility.UIScale, 1.2) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	assert.True(t, near(saved.Accessibility.UIScale, 1.2), "persisted UIScale = %v, want 1.2", saved.Accessibility.UIScale)

	ts.press("-", key.ModCtrl)
	got = ts.scale()
	assert.True(t, near(got, 1.1), "UIScale after Ctrl+- = %v, want 1.1", got)
	ts.press("0", key.ModCtrl)
	got = ts.scale()
	assert.True(t, near(got, 1.0), "UIScale after Ctrl+0 = %v, want 1.0", got)
}

func TestShellLaysOutAtScaleExtremes(t *testing.T) {
	for _, scale := range []float32{0.75, 2.5} {
		ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = scale })
		for range 3 {
			ts.ops.Reset()
			dims := ts.shell.Layout(newTestLayoutContext(&ts.ops, &ts.router, 1280, 800))
			ts.router.Frame(&ts.ops)
			require.Equal(t, 1280, dims.Size.X, "scale %v", scale)
			require.Equal(t, 800, dims.Size.Y, "scale %v", scale)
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

	require.Greater(t, before, float32(0), "caret Y at scale 1.0 = %v, want > 0", before)
	ratio := float64(after) / float64(before)
	assert.GreaterOrEqual(t, ratio, 1.8, "caret Y %v -> %v (x", before, after)
	assert.LessOrEqual(t, ratio, 2.2, "caret Y %v -> %v (x", before, after)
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
	d := two - 2*one
	assert.GreaterOrEqual(t, d, -1, "gutter width %d at 1x, %d at 2x, want 2x within 1px", one, two)
	assert.LessOrEqual(t, d, 1, "gutter width %d at 1x, %d at 2x, want 2x within 1px", one, two)
}

func TestSettingsTogglesReduceMotion(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.shell.SetSettingsOpen(true)
	ts.frame()

	ts.shell.settings.btnReduceMotion.Click()
	ts.frame()
	require.True(t, ts.ctrl.Snapshot().Config.Accessibility.ReduceMotion, "ReduceMotion not enabled after clicking the row")
	assert.True(t, ts.shell.th.ReduceMotion, "shell theme did not pick up ReduceMotion on the same frame")
	ts.shell.settings.btnReduceMotion.Click()
	ts.frame()
	assert.False(t, ts.ctrl.Snapshot().Config.Accessibility.ReduceMotion, "ReduceMotion still enabled after the second click")
}

func TestSteadyCaretLaysOutWithFocus(t *testing.T) {
	ts := newTestShell(t, func(c *config.Config) { c.Accessibility.ReduceMotion = true })
	ts.focus(ts.shell.editor)
	ts.shell.editor.SetText("mov rax, rbx")
	ts.focus(&ts.shell.consoleInput)
	ts.focus(&ts.shell.memInput)
	ts.focus(ts.shell.editor)
	require.True(t, ts.focused(ts.shell.editor), "editor lost focus")
}

// A blinking caret asks for the frame of its next blink, a steady one for none.
func TestReduceMotionStopsEditorCaretBlink(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		ts := newTestShell(t, func(c *config.Config) { c.Accessibility.ReduceMotion = reduce })
		ts.focus(ts.shell.editor)
		ts.settle()
		ts.router.WakeupTime() // forgets the requests of earlier frames
		ts.frame()
		_, asked := ts.router.WakeupTime()
		assert.Equal(t, !reduce, asked, "reduce_motion %v: a frame is asked for", reduce)
	}
}
