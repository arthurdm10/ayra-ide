package panels

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/font"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const stackBase = 0x7ffc0000

// stackSnap is a stop with n stack slots that hold their own number.
func stackSnap(n int) debug.Snapshot {
	d := debug.Snapshot{RSP: stackBase, RBP: stackBase + 8}
	for i := range n {
		d.Stack = append(d.Stack, debug.StackSlot{Offset: 8 * i, Address: slotAddr(i), Value: uint64(i)})
	}
	return d
}

func slotAddr(i int) uint64 { return stackBase + 8*uint64(i) }

// frameSlots labels the slots from first on.
func frameSlots(first int, labels ...debug.SlotLabel) []debug.SlotLabel {
	for i := range labels {
		labels[i].Addr, labels[i].Value = slotAddr(first+i), uint64(first+i)
	}
	return labels
}

// framedSnap is a stop three calls deep. The last return address was overwritten
// and is beyond the 8 slots read.
func framedSnap() debug.Snapshot {
	d := stackSnap(8)
	d.Stack[3].Symbol, d.Stack[3].Class = "main+0x12", "code"
	d.Frames = []debug.CallFrame{
		{
			Func: "factorial", Low: slotAddr(0), ReturnSlot: slotAddr(3), ReturnAddr: 0x401012, ReturnSym: "main+0x12",
			Slots: frameSlots(0, debug.SlotLabel{Kind: debug.SlotLocal}, debug.SlotLabel{Kind: debug.SlotSaved, Reg: "rbx"},
				debug.SlotLabel{Kind: debug.SlotPushed, Reg: "rdi"}, debug.SlotLabel{Kind: debug.SlotReturn}),
		},
		{
			Low: slotAddr(4), ReturnSlot: slotAddr(5), ReturnAddr: 0x7f0000001234,
			Slots: frameSlots(4, debug.SlotLabel{}, debug.SlotLabel{Kind: debug.SlotReturn}),
		},
		{
			Func: "factorial", Low: slotAddr(6), ReturnSlot: slotAddr(68), ReturnAddr: 0x401012, ReturnSym: "main+0x12",
			Overwritten: true, Found: 0x4141414141414141,
			Slots: frameSlots(6, append([]debug.SlotLabel{{Kind: debug.SlotSaved, Reg: "rbx", Changed: true}},
				slices.Repeat([]debug.SlotLabel{{Kind: debug.SlotLocal}}, 61)...)...),
		},
		{
			Func: "_start", Low: slotAddr(69), ReturnSlot: slotAddr(69), Outermost: true,
			Slots: frameSlots(69, debug.SlotLabel{Kind: debug.SlotArgc}),
		},
	}
	return d
}

func rowTexts(rows []stackRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, strings.TrimSpace(strings.Join([]string{strings.TrimSpace(r.text), r.label, r.mark}, " | ")))
	}
	return out
}

func TestBuildStackRows(t *testing.T) {
	t.Run("frames", func(t *testing.T) {
		d := framedSnap()
		d.FramesReason = "more calls not shown"
		rows := buildStackRows(&d)
		assert.Equal(t, []string{
			"factorial | current |",
			"rsp+0x00 | local | ← rsp",
			"rsp+0x08 | saved rbx | ← rbp",
			"rsp+0x10 | pushed rdi |",
			"rsp+0x18 | returns to main+0x12 |",
			"called through a pointer | caller |",
			"rsp+0x20 | unknown |",
			"rsp+0x28 | returns to 0x7f0000001234 |",
			"factorial | caller |",
			"rsp+0x30 | saved rbx, changed since the last stop |",
			"rsp+0x38 | local |",
			"… 480 bytes not shown |  |",
			"rsp+0x220 | OVERWRITTEN, was main+0x12 at the last stop |",
			"_start | caller |",
			"rsp+0x228 | argc |",
			"Frames: more calls not shown |  |",
		}, rowTexts(rows))

		assert.Empty(t, rows[4].symbol+rows[4].chain, "the label says it already")
		assert.Equal(t, 3, rows[4].slot)
		over := rows[12]
		assert.True(t, over.danger)
		assert.Equal(t, uint64(0x4141414141414141), over.value)
		assert.Equal(t, slotAddr(68), over.addr)
		assert.Equal(t, 2, over.frame)
		assert.Equal(t, -1, over.slot)
		for i, r := range rows {
			assert.Equal(t, i == 12, r.danger, "row %d", i)
		}
	})

	t.Run("no frames", func(t *testing.T) {
		d := stackSnap(3)
		d.FramesReason = "no symbols for this code"
		d.Stack[1].Symbol = "helper"
		rows := buildStackRows(&d)
		assert.Equal(t, []string{
			"Frames: no symbols for this code |  |", "rsp+0x00 |  |", "rsp+0x08 |  |", "rsp+0x10 |  |",
		}, rowTexts(rows))
		assert.Contains(t, rows[2].symbol, "<helper>")
		assert.Equal(t, -1, rows[2].frame)
	})

	t.Run("slots above the last frame", func(t *testing.T) {
		d := stackSnap(3)
		d.RBP = d.RSP
		d.Frames = []debug.CallFrame{{Func: "_start", Low: slotAddr(0), ReturnSlot: slotAddr(0), Outermost: true,
			Slots: frameSlots(0, debug.SlotLabel{Kind: debug.SlotArgc})}}
		assert.Equal(t, []string{
			"_start | current |", "rsp+0x00 | argc | ← rsp, rbp", "rsp+0x08 |  |", "rsp+0x10 |  |",
		}, rowTexts(buildStackRows(&d)))

		// The program popped argc.
		d.Frames[0].ReturnSlot, d.Frames[0].Slots = d.RSP-8, nil
		assert.Equal(t, []string{
			"_start | current |", "rsp+0x00 |  | ← rsp, rbp", "rsp+0x08 |  |", "rsp+0x10 |  |",
		}, rowTexts(buildStackRows(&d)))
	})

	// After a 2-byte push the slots of the frame lie between those of rsp.
	t.Run("rsp not aligned", func(t *testing.T) {
		d := stackSnap(2)
		d.Frames = []debug.CallFrame{{Func: "f", Low: stackBase + 2, ReturnSlot: stackBase + 2, ReturnAddr: 0x401005, ReturnSym: "_start+0x5",
			Slots: []debug.SlotLabel{{Addr: stackBase + 2, Value: 0x401005, Kind: debug.SlotReturn}}}}
		rows := buildStackRows(&d)
		assert.Equal(t, []string{"f | current |", "… 2 bytes not shown |  |", "rsp+0x02 | returns to _start+0x5 |"}, rowTexts(rows))
		assert.Equal(t, uint64(0x401005), rows[2].value)
		assert.Equal(t, -1, rows[2].slot)
	})

	assert.Empty(t, buildStackRows(&debug.Snapshot{}))
}

func TestStackTabShowsFrames(t *testing.T) {
	ts := newTestShell(t, nil)
	snap := framedSnap()
	snap.Line, snap.RIP = 1, 0x401000
	startStoppedWithRichSnap(t, ts, snap)
	ts.resize(1280, 2400)
	for _, id := range config.ListThemes("") {
		ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = id })
		ts.shell.activeInspectorTab = inspectorTabStack
		ts.settle()
		drawn := strings.Join(labels(&ts.router), "\n")
		for _, want := range []string{
			"factorial", "CURRENT", "CALLER", "local  ← rsp", "saved rbx  ← rbp", "returns to main+0x12",
			"called through a pointer", "… 480 bytes not shown", "OVERWRITTEN, was main+0x12 at the last stop",
		} {
			assert.Contains(t, drawn, want, id)
		}
		assert.NotContains(t, drawn, "<main+0x12>", id)
	}

	for _, value := range []uint64{1, 7, 0x4141414141414141} {
		ts.shell.activeInspectorTab = inspectorTabStack
		ts.settle()
		ts.clickLabel(fmt.Sprintf("0x%X", value), 0)
		assert.Equal(t, inspectorTabMemory, ts.shell.activeInspectorTab)
		assert.Equal(t, fmt.Sprintf("0x%x", value), ts.shell.memInput.Text())
	}
}

// With no room beside the value, a label goes under it instead of wrapping letter
// by letter.
func TestStackTabNarrow(t *testing.T) {
	for scale, under := range map[float32]bool{1: false, 1.5: false, 2.5: true} {
		ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = scale })
		snap := framedSnap()
		snap.Line, snap.RIP = 1, 0x401000
		startStoppedWithRichSnap(t, ts, snap)
		ts.resize(1280, 6000)
		top := func(text string) int {
			nodes := ts.router.AppendSemantics(nil)
			i := slices.IndexFunc(nodes, func(n input.SemanticNode) bool { return n.Desc.Label == text })
			require.GreaterOrEqual(t, i, 0, "no %q on screen", text)
			return nodes[i].Desc.Bounds.Min.Y
		}
		value, line := top("0x3"), ts.lineHeight()
		assert.Equal(t, under, top("pushed rdi") > top("0x2")+line/2, "scale %v", scale)
		assert.Less(t, top("called through a pointer")-value, 9*line, "scale %v", scale)
	}
}

// stackTextWidth returns the width of text on one line of the Stack tab.
func (ts *testShell) stackTextWidth(text string) int {
	var ops op.Ops
	gtx := newTestLayoutContext(&ops, &ts.router, 1<<20, 1<<20)
	gtx.Metric.PxPerDp, gtx.Metric.PxPerSp = ts.scale(), ts.scale()
	gtx.Constraints.Min.X = 0
	return ts.shell.th.Label(config.SectionStack, font.Normal, text).Layout(gtx).Size.X
}

// A label must not take the room of what the value points at.
func TestStackTabLabelLeavesRoomForSymbols(t *testing.T) {
	const saved, over, chain = "  <message>", "  <print_secret>", ` → "a text of some length" [stack]`
	snap := framedSnap()
	snap.Line, snap.RIP = 1, 0x401000
	snap.Stack[1].Symbol, snap.Stack[1].Class = "message", "data"
	snap.Stack[2].Class, snap.Stack[2].Chain = "stack", []debug.TelescopeHop{{Address: 2, ASCII: "a text of some length"}}
	snap.Stack[3].Symbol = "print_secret"
	snap.Frames[0].Overwritten = true
	bare := snap
	bare.Frames = nil

	for _, size := range []struct {
		width int
		scale float32
	}{{1280, 1}, {1600, 1}, {1280, 1.5}, {4000, 1}} {
		t.Run(fmt.Sprintf("%d at %v", size.width, size.scale), func(t *testing.T) {
			var ts *testShell
			bounds := func(snap debug.Snapshot) func(string) image.Rectangle {
				ts = newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = size.scale })
				startStoppedWithRichSnap(t, ts, snap)
				ts.resize(size.width, 3000)
				nodes := ts.router.AppendSemantics(nil)
				return func(text string) image.Rectangle {
					i := slices.IndexFunc(nodes, func(n input.SemanticNode) bool { return n.Desc.Label == text })
					require.GreaterOrEqual(t, i, 0, "no %q on screen", text)
					return nodes[i].Desc.Bounds
				}
			}
			with, without := bounds(snap), bounds(bare)
			for _, symbol := range []string{saved, over} {
				// The bounds are the room for the text, which can be more than it needs.
				need := min(ts.stackTextWidth(symbol), without(symbol).Dx())
				assert.GreaterOrEqual(t, with(symbol).Dx(), need, symbol)
			}
			// With room for all of it, the label stays between the value and the rest.
			label := with("pushed rdi")
			if size.width == 4000 {
				assert.Less(t, label.Min.X, with(chain).Min.X)
				assert.Greater(t, with(chain).Min.X, without(chain).Min.X)
			} else {
				assert.Equal(t, without(chain).Min.X, with(chain).Min.X)
				assert.Greater(t, label.Min.Y, with(chain).Min.Y)
			}
		})
	}
}

// The rows follow the snapshot, and are built only when it changes.
func TestStackRowsUpdate(t *testing.T) {
	var v stackView
	snap := framedSnap()
	v.update(&snap)
	built := &v.rows[0]
	same := framedSnap()
	v.update(&same)
	assert.Same(t, built, &v.rows[0], "an equal snapshot built the rows again")

	for name, change := range map[string]func(*debug.Snapshot){
		"value": func(d *debug.Snapshot) { d.Stack[7].Value++ },
		"label": func(d *debug.Snapshot) { d.Frames[0].Slots[0].Kind = debug.SlotUnknown },
		"frame": func(d *debug.Snapshot) { d.Frames[2].Overwritten = false },
		"entry": func(d *debug.Snapshot) { d.Frames[0].Entry++ },
		"rbp":   func(d *debug.Snapshot) { d.RBP += 8 },
		"none":  func(d *debug.Snapshot) { *d = debug.Snapshot{} },
	} {
		next := framedSnap()
		change(&next)
		v.update(&next)
		require.Equal(t, buildStackRows(&next), v.rows, name)
	}
}

func countLabel(ts *testShell, text string) int {
	n := 0
	for _, l := range labels(&ts.router) {
		if l == text {
			n++
		}
	}
	return n
}

func TestStackGuardButton(t *testing.T) {
	snap := framedSnap()
	snap.Line, snap.RIP, snap.Frames[0].Entry = 1, 0x401000, 0x401000
	for _, r := range buildStackRows(&snap) {
		// Not on the pushed register, the unidentified frame or argc.
		want := r.label == "saved rbx" || r.label == "returns to main+0x12" || r.frame == 2 && (r.danger || strings.HasPrefix(r.label, "saved"))
		assert.Equal(t, want, r.guard != debug.StackGuard{}, "%s%s", r.text, r.label)
	}

	ts := newTestShell(t, nil)
	startStoppedWithRichSnap(t, ts, snap)
	ts.resize(1280, 2400)
	require.Equal(t, 4, countLabel(ts, "Guard"))

	guards := ts.shell.stack.guards
	rbx, ret := &guards[1], &guards[3]
	ts.focus(&ts.shell.stack.clicks[1])
	ts.router.MoveFocus(key.FocusForward) // what the window does for Tab
	ts.frame()
	require.True(t, ts.focused(rbx), "Tab goes from the value to its button")
	assert.True(t, ts.shell.lowerHasFocus(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)))
	pressSpace := func() {
		ts.router.Queue(key.Event{Name: key.NameSpace, State: key.Press}, key.Event{Name: key.NameSpace, State: key.Release})
		ts.frame()
	}
	pressSpace()
	waitUntilTrue(t, "guarded", func() bool { ts.frame(); return countLabel(ts, "Guarded") == 1 })
	assert.Equal(t, []debug.StackGuard{{Slot: slotAddr(1), Entry: 0x401000, ReturnSlot: slotAddr(3), Func: "factorial", What: "saved rbx"}},
		[]debug.StackGuard{ts.dbg.Watchpoints()[0].Spec.Guard})
	assert.Equal(t, 3, countLabel(ts, "Guard"))

	ts.focus(ret)
	pressSpace()
	waitUntilTrue(t, "both guarded", func() bool { ts.frame(); return countLabel(ts, "Guarded") == 2 })
	ts.ctrl.RemoveWatchpoint(1) // as the Watch tab does
	waitUntilTrue(t, "one removed", func() bool { ts.frame(); return countLabel(ts, "Guarded") == 1 })
	ts.focus(ret)
	pressSpace()
	waitUntilTrue(t, "none guarded", func() bool { ts.frame(); return countLabel(ts, "Guard") == 4 })

	none := func(when string) {
		ts.frame()
		assert.Zero(t, countLabel(ts, "Guard")+countLabel(ts, "Guarded"), when)
		assert.Contains(t, labels(&ts.router), "returns to main+0x12", when)
	}
	next := snap
	next.RIP++
	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: next})
	waitUntilTrue(t, "next stop", func() bool { return ts.ctrl.Snapshot().Debug.RIP == next.RIP })
	ts.ctrl.HistoryStepBack()
	require.GreaterOrEqual(t, ts.ctrl.Snapshot().HistoryCursor, 0)
	none("history")
	ts.ctrl.HistoryReturnToLive()
	ts.frame()
	require.Equal(t, 4, countLabel(ts, "Guard"))
	ts.dbg.sendEvent(debug.Event{Kind: debug.EventRunning})
	waitUntilTrue(t, "running", func() bool { return ts.ctrl.Snapshot().DebugState == app.DebugRunning })
	none("running")
}

// The button takes no room from the label, the value or what it points at, and
// rows do not move when it comes and goes.
func TestStackGuardButtonLeavesRoom(t *testing.T) {
	const symbol = "  <message>"
	snap := framedSnap()
	snap.Line, snap.RIP = 1, 0x401000
	snap.Stack[1] = debug.StackSlot{Address: slotAddr(1), Value: 1, Symbol: "message", Class: "stack",
		Chain: []debug.TelescopeHop{{Address: 2, ASCII: "a text of some length"}}}
	chain := stackChain(snap.Stack[1])
	for _, size := range []struct {
		width int
		scale float32
	}{{1280, 1}, {1280, 1.5}, {1280, 2.5}, {1600, 1}, {4000, 1}} {
		t.Run(fmt.Sprintf("%d at %v", size.width, size.scale), func(t *testing.T) {
			ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = size.scale })
			startStoppedWithRichSnap(t, ts, snap)
			ts.resize(size.width, 6000)
			all := func() (out []input.SemanticNode) {
				for _, n := range ts.router.AppendSemantics(nil) {
					if n.Desc.Label != "" {
						out = append(out, n)
					}
				}
				return out
			}
			bounds := func(text string) image.Rectangle {
				nodes := all()
				i := slices.IndexFunc(nodes, func(n input.SemanticNode) bool { return n.Desc.Label == text })
				require.GreaterOrEqual(t, i, 0, "no %q on screen", text)
				return nodes[i].Desc.Bounds
			}
			for _, text := range []string{"0x1", "saved rbx  ← rbp", "returns to main+0x12", "Guard"} {
				assert.GreaterOrEqual(t, bounds(text).Dx(), min(ts.stackTextWidth(text), bounds("0x1").Dx()), text)
			}
			places := func() (out []image.Point) {
				from := bounds("local  ← rsp").Min // the toolbar above can change its height
				for _, text := range []string{symbol, chain, "returns to main+0x12", "called through a pointer"} {
					out = append(out, bounds(text).Min.Sub(from))
				}
				return out
			}
			live := places()

			ts.dbg.sendEvent(debug.Event{Kind: debug.EventRunning})
			waitUntilTrue(t, "running", func() bool { return ts.ctrl.Snapshot().DebugState == app.DebugRunning })
			ts.frame()
			require.Zero(t, countLabel(ts, "Guard"))
			assert.Equal(t, live, places())
		})
	}
}

func TestGuardBanner(t *testing.T) {
	ts := newTestShell(t, nil)
	snap := framedSnap()
	snap.Line, snap.RIP = 1, 0x401000
	hit := debug.GuardHit{Guard: debug.StackGuard{Slot: slotAddr(3), ReturnSlot: slotAddr(3), Func: "copy", What: "return address"},
		Insn: "mov [rdi+rcx], al", File: "/tmp/x/copy.s", Line: 14, OldText: "main+0x12", New: 0x4141414141414141}
	snap.GuardHit = &hit
	startStoppedWithRichSnap(t, ts, snap)
	ts.resize(1280, 2400)
	drawn := labels(&ts.router)
	assert.Contains(t, drawn, "Return address of copy overwritten by  mov [rdi+rcx], al  (copy.s:14)")
	assert.Contains(t, drawn, "was main+0x12, now 0x4141414141414141")

	// A second hit replaces the first, and the next stop has no banner.
	hit.Insn, hit.File, hit.Line = "", "", 0
	snap.RIP++
	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: snap})
	waitUntilTrue(t, "second hit", func() bool { ts.frame(); return countLabel(ts, "Return address of copy overwritten") == 1 })
	snap.GuardHit = nil
	snap.RIP++
	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: snap})
	waitUntilTrue(t, "no banner", func() bool { ts.frame(); return countLabel(ts, "Return address of copy overwritten") == 0 })
	ts.ctrl.HistoryStepBack()
	ts.frame()
	assert.Equal(t, 1, countLabel(ts, "Return address of copy overwritten"), "history")
}

// The kind of memory comes after what a slot points at, where a narrow pane cuts it.
func TestStackChain(t *testing.T) {
	text := debug.StackSlot{Value: 2, Class: "stack", Chain: []debug.TelescopeHop{{Address: 2, ASCII: "PATH=/bin"}}}
	assert.Equal(t, ` → "PATH=/bin" [stack]`, stackChain(text))
	assert.Equal(t, " [code]", stackChain(debug.StackSlot{Value: 2, Class: "code"}))
	assert.Empty(t, stackChain(debug.StackSlot{Value: 2}))
}
