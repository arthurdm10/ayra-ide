package panels

import (
	"fmt"
	"image"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const lastBannerLine = "ZF=0  the result was not zero"

// withBanners adds the crash and flag banners to a stop.
func withBanners(snap *debug.Snapshot) {
	snap.Crash = &debug.CrashInfo{Signal: "SIGSEGV", Summary: "The program read memory it does not own.", Hint: "Check the address in the register."}
	snap.FlagReasons = []debug.FlagReason{
		{Flag: "CF", Insn: "sub rax, rbx", Reason: "the subtraction borrowed"},
		{Flag: "ZF", Insn: "sub rax, rbx", Reason: "the result was not zero"},
	}
}

func flagBanner(snap *debug.Snapshot) {
	snap.FlagReasons = []debug.FlagReason{{Flag: "ZF", Insn: "sub rax, rbx", Reason: "the result was not zero"}}
}

// bannersEnd reports whether the banners above the registers are
// scrolled to their first line, and whether their last one shows.
func (ts *testShell) bannersEnd() (atStart, atEnd bool) {
	pos := ts.shell.regCols.top.list.Position
	return pos.First == 0 && pos.Offset == 0, pos.OffsetLast >= 0
}

// wholeRegRows returns how many register rows show at their full height.
func (ts *testShell) wholeRegRows() int {
	pos := ts.shell.regList.Position
	if pos.Count > 0 && pos.OffsetLast < 0 {
		return pos.Count - 1
	}
	return pos.Count
}

func TestBannersLeaveMemoryRows(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{860, 540, 1}, {1280, 800, 1.5}} {
		for name, banners := range map[string]func(*debug.Snapshot){"flags": flagBanner, "crash": withBanners} {
			t.Run(fmt.Sprintf("%dx%d@%v/%s", tt.w, tt.h, tt.scale, name), func(t *testing.T) {
				ts := memoryShell(t, tt.w, tt.h, tt.scale, banners)
				assert.GreaterOrEqual(t, ts.wholeMemRows(), 2, "whole memory rows")
			})
		}
	}
}

// At rest a short inspector shows a whole register row, whose values wrap in a
// narrow column. Where a row is taller than the registers' half can be, it
// shows the row's first line.
func TestShortInspectorShowsARegisterRow(t *testing.T) {
	long := func(snap *debug.Snapshot) {
		for _, r := range placeholderRegEntries {
			snap.Registers = append(snap.Registers, debug.RegisterEntry{Name: r.Name, Value: 0x7fffffffe000})
		}
		snap.Registers[0].Value = 0x7fffffffe042
	}
	changed := func(snap *debug.Snapshot) {
		snap.Registers[0].Changed = true
		snap.Registers[0].PrevValue = 0x7fffffffe043
	}
	for _, tt := range []struct {
		w, h                int
		scale               float32
		whole, wholeChanged bool // with an unchanged row, and with one that also shows its previous value
	}{
		{860, 540, 1, true, true},
		{1280, 800, 1.5, true, true},
		{1280, 800, 2, true, false},
		{1280, 800, 2.5, false, false},
	} {
		for _, c := range []struct {
			name   string
			mutate []func(*debug.Snapshot)
			whole  bool
		}{
			{"plain", []func(*debug.Snapshot){long}, tt.whole},
			{"flags", []func(*debug.Snapshot){long, flagBanner}, tt.whole},
			{"crash", []func(*debug.Snapshot){long, withBanners}, tt.whole},
			{"changed", []func(*debug.Snapshot){long, changed, withBanners}, tt.wholeChanged},
		} {
			t.Run(fmt.Sprintf("%dx%d@%v/%s", tt.w, tt.h, tt.scale, c.name), func(t *testing.T) {
				ts := memoryShell(t, tt.w, tt.h, tt.scale, c.mutate...)
				if c.whole {
					assert.GreaterOrEqual(t, ts.wholeRegRows(), 1, "whole register rows")
				}
				line := int(float32(ts.shell.th.Section(config.SectionRegisters).LineHeight) * tt.scale)
				assert.GreaterOrEqual(t, ts.lastBounds("0x00007FFFFFFFE042").Dy(), line, "height shown of the value of RAX")
			})
		}
	}
}

func TestBannersLeaveTheLowerPaneAtHighZoom(t *testing.T) {
	for _, scale := range []float32{2, 2.5} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			ts := memoryShell(t, 4000, 2000, scale, withBanners)
			tab := ts.lastBounds("Memory").Dy()
			ts.resize(1280, 800)
			assert.Equal(t, tab, ts.lastBounds("Memory").Dy(), "height of the lower pane's tabs")
		})
	}
}

func TestBannerTextByKeyboardAndWheel(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{860, 540, 1}, {1280, 800, 1.5}, {1280, 800, 2}, {1280, 800, 2.5}} {
		t.Run(fmt.Sprintf("%dx%d@%v", tt.w, tt.h, tt.scale), func(t *testing.T) {
			ts := memoryShell(t, tt.w, tt.h, tt.scale, withBanners)
			check := func(start, end bool, msg string) {
				ts.settle()
				atStart, atEnd := ts.bannersEnd()
				assert.Equal(t, start, atStart, "%s: first line", msg)
				assert.Equal(t, end, atEnd, "%s: last line", msg)
			}
			check(true, false, "at first")

			top := &ts.shell.regCols.top.tag
			ts.focus(top)
			require.True(t, ts.focused(top), "the banners take the focus")
			ts.press(key.NameEnd, 0)
			check(false, true, "End")
			ts.press(key.NameHome, 0)
			check(true, false, "Home")
			for range 100 {
				ts.press(key.NameDownArrow, 0)
			}
			check(false, true, "down arrow")
			ts.press(key.NameHome, 0)
			ts.settle()

			// Just above the first register is in the banners.
			var row image.Point
			for _, n := range ts.router.AppendSemantics(nil) {
				if n.Desc.Label == "RAX" {
					row = n.Desc.Bounds.Min
				}
			}
			at := f32.Pt(float32(row.X+4), float32(row.Y)-8*tt.scale)
			ts.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: at, Scroll: f32.Pt(0, 4000)})
			check(false, true, "wheel")
		})
	}
}

// Tab has to bring a flag button that is scrolled away back into view.
func TestBannerAreaRevealsFocusedFlag(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 2.5, withBanners)
	ts.focus(&ts.shell.regCols.top.tag)
	ts.press(key.NameEnd, 0)
	ts.settle()
	ts.router.MoveFocus(key.FocusForward)
	ts.router.RevealFocus(image.Rect(0, 0, ts.w, ts.h))
	ts.settle()
	require.True(t, ts.focused(&ts.shell.flagBtns[0]), "Tab goes to the first flag")
	ts.assertShown(&ts.shell.flagBtns[0], "CF=0", ts.lastBounds("CF=0").Dy(), "focused flag")
	assert.Positive(t, ts.lastBounds("CF=0").Dy(), "focused flag")
}

func TestBannersAllShowInTallPane(t *testing.T) {
	plain := memoryShell(t, 1280, 800, 1).lastBounds("Memory").Min.Y
	ts := memoryShell(t, 1280, 800, 1, withBanners)
	assert.Greater(t, ts.lastBounds("Memory").Min.Y, plain, "both halves of the split share the cost")
	assert.Contains(t, labels(&ts.router), lastBannerLine)
	assert.Zero(t, ts.shell.regCols.top.list.Position, "the list is not used")
	ts.focus(&ts.shell.flagBtns[6])
	ts.router.MoveFocus(key.FocusForward)
	ts.settle()
	assert.True(t, ts.focused(&ts.shell.btnRegCopy), "nothing to scroll, so no Tab stop for the banners")
}

// In a short window the banners take from the registers only: the tabs below
// stay where they are.
func TestBannersDoNotMoveTheLowerPane(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{860, 540, 1}, {1280, 800, 1.5}, {1280, 800, 2}, {1280, 800, 2.5}} {
		t.Run(fmt.Sprintf("%dx%d@%v", tt.w, tt.h, tt.scale), func(t *testing.T) {
			plain := memoryShell(t, tt.w, tt.h, tt.scale).lastBounds("Memory")
			assert.Positive(t, plain.Dy(), "the lower pane has height")
			assert.Equal(t, plain, memoryShell(t, tt.w, tt.h, tt.scale, withBanners).lastBounds("Memory"))
		})
	}
}

// The divider below the banners still moves.
func TestInspectorDividerDragsBelowBanners(t *testing.T) {
	ts := memoryShell(t, 860, 540, 1, withBanners)
	before := ts.lastBounds("Memory").Min
	// The bar ends just above the tab bar's padding.
	grab := f32.Pt(float32(before.X+2), float32(before.Y-4-3))
	ts.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: grab})
	ts.frame()
	ts.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: grab.Sub(f32.Pt(0, 40))})
	ts.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: grab.Sub(f32.Pt(0, 40))})
	ts.settle()
	assert.Less(t, ts.lastBounds("Memory").Min.Y, before.Y, "the divider moved up")
}

// A window that grows until the banners stop scrolling leaves no banner region
// to focus, so the focus moves on to the registers below.
func TestBannerFocusMovesToRegistersWhenTheyFit(t *testing.T) {
	ts := memoryShell(t, 860, 540, 1, withBanners)
	ts.focus(&ts.shell.regCols.top.tag)
	require.True(t, ts.focused(&ts.shell.regCols.top.tag), "the banners take the focus")
	ts.resize(1280, 1600)
	assert.True(t, ts.focused(&ts.shell.regFocus), "the registers take the focus")
}

// The column headings scroll with the banners in a short column, so Tab has to
// bring them into view.
func TestShortInspectorRevealsFocusedColumnHeading(t *testing.T) {
	height := memoryShell(t, 4000, 2000, 2).lastBounds("HEX").Dy()
	ts := memoryShell(t, 1280, 800, 2, withBanners)
	hex := &ts.shell.regCols.btns[0]
	ts.focus(&ts.shell.btnRegCopy)
	ts.router.MoveFocus(key.FocusForward)
	ts.router.RevealFocus(image.Rect(0, 0, ts.w, ts.h))
	ts.settle()
	require.True(t, ts.focused(hex), "Tab goes from Copy to the first heading")
	ts.assertShown(hex, "HEX", height, "focused heading")
}
