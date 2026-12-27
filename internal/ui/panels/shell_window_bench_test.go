//go:build windowbench

package panels

import (
	"fmt"
	"image/color"
	"os"
	"slices"
	"testing"
	"time"

	gioapp "gioui.org/app"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"github.com/stretchr/testify/require"
)

const windowWarmFrames = 60

// How long the window may take to ask for a frame, and to accept one. Opening
// the window takes longer than a frame.
const (
	firstFrameTimeout = 5 * time.Second
	frameTimeout      = 500 * time.Millisecond
)

// The window every row draws in. It is opened once per process, and once it is
// gone windowGone says why and every later row fails.
var (
	sharedWindow *gioapp.Window
	windowGone   string
)

func benchWindow() *gioapp.Window {
	if sharedWindow == nil {
		sharedWindow = new(gioapp.Window)
		sharedWindow.Option(gioapp.Title("Ayra IDE — window benchmark"), gioapp.Size(unit.Dp(1280), unit.Dp(800)))
	}
	return sharedWindow
}

// watchFrame ends the process unless the returned timer is stopped in time. A
// compositor slows down or stops a window nobody can see, and the driver may
// then block in the buffer swap, where closing the window has no effect.
func watchFrame(timeout time.Duration) *time.Timer {
	return time.AfterFunc(timeout, func() {
		fmt.Fprintf(os.Stderr, "the benchmark window got no frame for %v: keep it visible on the current workspace, with the screen unlocked\n", timeout)
		os.Exit(1)
	})
}

// nextFrame waits for the window's next frame. It fails the benchmark when the
// window is gone.
func nextFrame(b *testing.B, win *gioapp.Window) gioapp.FrameEvent {
	b.Helper()
	if windowGone != "" {
		require.FailNow(b, windowGone)
	}
	for {
		switch e := win.Event().(type) {
		case gioapp.FrameEvent:
			return e
		case gioapp.DestroyEvent:
			windowGone = "the benchmark window was closed"
			if e.Err != nil {
				windowGone = "the benchmark window could not be shown: " + e.Err.Error()
			}
			require.FailNow(b, windowGone)
		}
	}
}

// timeWindow draws frames with draw and reports the median time of the layout
// and of the drawing step. The time between frames is left out: it is the
// compositor's pacing, not the IDE's cost.
func timeWindow(b *testing.B, draw func(gtx layout.Context, i int)) {
	timeout := frameTimeout
	if sharedWindow == nil {
		timeout = firstFrameTimeout
	}
	win := benchWindow()
	var (
		ops               op.Ops
		layouts, drawings []time.Duration
		last              gioapp.FrameEvent
		i                 int
	)
	frame := func() (laidOut, drawn time.Duration) {
		watchdog := watchFrame(timeout)
		defer func() { watchdog.Stop() }()
		timeout = frameTimeout
		last = nextFrame(b, win)
		watchdog.Stop() // a slow layout is a result, not a hidden window
		gtx := gioapp.NewContext(&ops, last)
		start := time.Now()
		draw(gtx, i)
		laidOut = time.Since(start)
		gtx.Execute(op.InvalidateCmd{})
		watchdog = watchFrame(timeout)
		start = time.Now()
		last.Frame(gtx.Ops)
		drawn = time.Since(start)
		i++
		return laidOut, drawn
	}
	for range windowWarmFrames {
		frame()
	}
	for b.Loop() {
		laidOut, drawn := frame()
		layouts, drawings = append(layouts, laidOut), append(drawings, drawn)
	}
	slices.Sort(layouts)
	slices.Sort(drawings)
	b.ReportMetric(0, "ns/op")
	b.ReportMetric(float64(layouts[len(layouts)/2]), "layout-ns/frame")
	b.ReportMetric(float64(drawings[len(drawings)/2]), "draw-ns/frame")
	b.ReportMetric(float64(last.Size.X), "px-wide")
	b.ReportMetric(float64(last.Size.Y), "px-high")
}

// BenchmarkWindowFrame draws each scenario in a real window. The empty row is
// what the window costs with no IDE in it.
func BenchmarkWindowFrame(b *testing.B) {
	b.Run("empty", func(b *testing.B) {
		timeWindow(b, func(gtx layout.Context, _ int) { paint.Fill(gtx.Ops, color.NRGBA{A: 0xff}) })
	})
	for _, sc := range frameScenarios {
		if sc.headlessOnly {
			continue
		}
		b.Run(sc.name, func(b *testing.B) {
			ts := sc.setup(b)
			timeWindow(b, func(gtx layout.Context, i int) {
				if sc.step != nil {
					sc.step(ts, i)
				}
				ts.shell.Layout(gtx)
			})
		})
	}
}
