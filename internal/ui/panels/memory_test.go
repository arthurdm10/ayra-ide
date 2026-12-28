package panels

import (
	"fmt"
	"image"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/widget"
	"github.com/stretchr/testify/assert"
)

// memoryShell is a stopped session with the Memory tab open.
func memoryShell(t *testing.T, w, h int, scale float32, mutate ...func(*debug.Snapshot)) *testShell {
	t.Helper()
	ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = scale })
	ts.w, ts.h = w, h
	snap := debug.Snapshot{Line: 1, RIP: 0x401000, RSP: 0x7fffffffe000}
	for _, f := range placeholderFlagEntries {
		snap.Flags = append(snap.Flags, debug.FlagEntry{Name: f.Name})
	}
	for _, f := range mutate {
		f(&snap)
	}
	startStoppedWithRichSnap(t, ts, snap)
	ts.shell.activeInspectorTab = inspectorTabMemory
	waitUntilTrue(t, "memory read", func() bool {
		ts.frame()
		return len(ts.ctrl.Snapshot().MemoryRegion.Data) > 0
	})
	ts.settle()
	return ts
}

// resize is what the window does when its size changes.
func (ts *testShell) resize(w, h int) {
	ts.w, ts.h = w, h
	ts.router.RevealFocus(image.Rect(0, 0, w, h))
	ts.settle()
}

// wholeMemRows returns how many memory rows show at their full height.
func (ts *testShell) wholeMemRows() int {
	pos := ts.shell.memList.Position
	if pos.Count > 0 && pos.OffsetLast < 0 {
		return pos.Count - 1
	}
	return pos.Count
}

// assertShown checks that btn, which holds label, is height px tall and that the
// pointer reaches its top and bottom edges, so nothing cuts or covers them.
func (ts *testShell) assertShown(btn *widget.Clickable, label string, height int, msg string, args ...any) {
	ts.t.Helper()
	msg = fmt.Sprintf(msg, args...)
	b := ts.lastBounds(label)
	assert.InDelta(ts.t, height, b.Dy(), 1, "%s: height of %s", msg, label)
	for _, y := range []int{b.Min.Y + 1, b.Max.Y - 2} {
		ts.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(center(b).X, float32(y))})
		ts.frame()
		assert.True(ts.t, btn.Hovered(), "%s: %s is hidden at y = %d", msg, label, y)
	}
}

// memControlRow is a row of controls in Tab order, and a button to measure it by.
type memControlRow struct {
	btn   *widget.Clickable
	label string
	tags  []event.Tag
}

func memControlRows(s *Shell) []memControlRow {
	return []memControlRow{
		{&s.btnMemRIP, "RIP", []event.Tag{&s.memInput, &s.btnMemRSP, &s.btnMemRBP, &s.btnMemRIP, &s.btnMemRSI, &s.btnMemRDI}},
		{&s.btnMemG2, "2B", []event.Tag{&s.btnMemG1, &s.btnMemG2, &s.btnMemG4, &s.btnMemG8, &s.btnMemASCII}},
		{&s.btnMemWrite, "Write", []event.Tag{&s.memWriteAddr, &s.memWriteHex, &s.btnMemWrite}},
	}
}

func TestMemoryRowsShowInShortPane(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{860, 540, 1}, {1280, 800, 1.5}} {
		t.Run(fmt.Sprintf("%dx%d@%v", tt.w, tt.h, tt.scale), func(t *testing.T) {
			ts := memoryShell(t, tt.w, tt.h, tt.scale)
			assert.GreaterOrEqual(t, ts.wholeMemRows(), 2, "whole memory rows")
		})
	}
}

func TestMemoryControlsAllShowInTallPane(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 1)
	height := ts.lastBounds("RIP").Dy()
	for _, r := range memControlRows(ts.shell) {
		ts.assertShown(r.btn, r.label, height, "tall pane")
	}
	assert.GreaterOrEqual(t, ts.wholeMemRows(), 5, "whole memory rows")
}

func TestMemoryControlsByKeyboardInShortPane(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{860, 540, 1}, {1280, 800, 1.5}} {
		t.Run(fmt.Sprintf("%dx%d@%v", tt.w, tt.h, tt.scale), func(t *testing.T) {
			ts := memoryShell(t, tt.w, tt.h, tt.scale)
			whole := ts.lastBounds("RIP").Dy()
			tab := func(dir key.FocusDirection) { // what the window does on Tab
				ts.router.MoveFocus(dir)
				ts.router.RevealFocus(image.Rect(0, 0, ts.w, ts.h))
				ts.settle()
			}
			rows := memControlRows(ts.shell)
			check := func(row, i int) {
				assert.True(t, ts.focused(rows[row].tags[i]), "row %d: control %d has the focus", row, i)
				ts.assertShown(rows[row].btn, rows[row].label, whole, "focus on control %d of row %d", i, row)
				assert.GreaterOrEqual(t, ts.wholeMemRows(), 2, "row %d: whole memory rows", row)
			}
			ts.focus(&ts.shell.memInput)
			for row, r := range rows {
				for i := range r.tags {
					check(row, i)
					if row < len(rows)-1 || i < len(r.tags)-1 {
						tab(key.FocusForward)
					}
				}
			}
			for range rows[2].tags {
				tab(key.FocusBackward)
			}
			check(1, len(rows[1].tags)-1)
		})
	}
}

func TestMemoryControlsKeepFocusAndTextOnResize(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 1)
	s := ts.shell
	whole := ts.lastBounds("Write").Dy()
	s.memInput.SetText("rsp+8")
	s.memWriteAddr.SetText("0x402000")
	ts.focus(&s.memWriteHex)
	ts.router.Queue(key.EditEvent{Text: "de ad"})
	ts.settle()

	for _, size := range [][2]int{{860, 540}, {1280, 800}, {860, 540}} {
		ts.resize(size[0], size[1])
		assert.True(t, ts.focused(&s.memWriteHex), "%v: the field lost the focus", size)
		ts.assertShown(&s.btnMemWrite, "Write", whole, "%v", size)
		assert.Equal(t, "rsp+8", s.memInput.Text(), "%v", size)
		assert.Equal(t, "0x402000", s.memWriteAddr.Text(), "%v", size)
		assert.Equal(t, "de ad", s.memWriteHex.Text(), "%v", size)
	}
	ts.press(key.NameReturn, 0)
	waitUntilTrue(t, "memory write", func() bool { return ts.dbg.writeMems.Load() == 1 })
}

func TestMemoryControlsScrollByWheel(t *testing.T) {
	ts := memoryShell(t, 860, 540, 1)
	s := ts.shell
	ts.focus(&s.memInput)
	at := ts.lastBounds("RIP")
	ts.assertShown(&s.btnMemRIP, "RIP", at.Dy(), "before scrolling")
	ts.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: center(at), Scroll: center(image.Rect(0, 0, 0, 400))})
	ts.settle()
	ts.assertShown(&s.btnMemWrite, "Write", at.Dy(), "scrolled down")
	assert.True(t, ts.focused(&s.memInput), "scrolling took the focus")
}
