package panels

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// valueShell is a shell stopped with the Watch tab open and exprs watched as hex.
func valueShell(t testing.TB, exprs ...string) *testShell {
	t.Helper()
	ts := newTestShell(t, nil)
	for _, expr := range exprs {
		require.NoError(t, ts.ctrl.SetValue(workspace.SavedValue{}, workspace.SavedValue{Expr: expr, Type: app.ValueHex}))
	}
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000})
	ts.shell.activeInspectorTab = inspectorTabWatch
	ts.valuesRead()
	return ts
}

func (ts *testShell) valuesRead() {
	ts.t.Helper()
	waitUntilTrue(ts.t, "values read", func() bool { return !ts.ctrl.Snapshot().ValuesPending })
	ts.settle()
}

func (ts *testShell) enter() {
	ts.router.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	ts.settle()
}

// tab moves the focus as the window does for the Tab key.
func (ts *testShell) tab() {
	ts.router.MoveFocus(key.FocusForward)
	ts.router.RevealFocus(image.Rect(0, 0, ts.w, ts.h))
	ts.settle()
}

func (ts *testShell) watched() []workspace.SavedValue {
	var out []workspace.SavedValue
	for _, e := range ts.ctrl.Snapshot().Values {
		out = append(out, e.SavedValue)
	}
	return out
}

func TestValuesByKeyboard(t *testing.T) {
	ts := valueShell(t)
	v := &ts.shell.values
	assert.Contains(t, labels(&ts.router), "Add a register, a flag or memory to see its value at every stop.")

	ts.focus(&v.expr)
	v.expr.SetText("msg")
	ts.enter()
	assert.Empty(t, ts.watched())
	assert.Contains(t, labels(&ts.router), "msg is not a register or flag: write [msg] for its value or &msg for its address")
	v.expr.SetText("[msg]")
	ts.enter()
	hex := workspace.SavedValue{Expr: "[msg]", Type: app.ValueHex}
	require.Equal(t, []workspace.SavedValue{hex}, ts.watched())
	assert.Empty(t, v.err)
	assert.Empty(t, v.expr.Text())
	assert.True(t, ts.focused(&v.expr), "ready for the next one")

	// Enter on a row edits it; the type and the shape of an array are chosen by keys too.
	ts.focus(&v.rows[0])
	ts.enter()
	assert.Equal(t, "[msg]", v.expr.Text())
	assert.True(t, ts.focused(&v.expr))
	assert.Contains(t, labels(&ts.router), "Save hex")
	ts.focus(&v.kindBtns[4])
	ts.enter()
	ts.focus(&v.sizeBtns[2])
	ts.enter()
	assert.Contains(t, labels(&ts.router), "elements of 4 bytes:")
	ts.focus(&v.count)
	v.count.SetText("65")
	ts.enter()
	assert.Contains(t, v.err, "1 to 64 elements")
	assert.Equal(t, []workspace.SavedValue{hex}, ts.watched())
	v.count.SetText("3")
	ts.focus(&v.submit)
	ts.enter()
	arr := workspace.SavedValue{Expr: "[msg]", Type: app.ValueArray, Count: 3, Size: 4}
	require.Equal(t, []workspace.SavedValue{arr}, ts.watched())
	assert.Contains(t, labels(&ts.router), "Add array")
	assert.Contains(t, labels(&ts.router), "3 × 4B")

	ts.focus(&v.rows[0])
	ts.enter()
	v.expr.SetText("[other]")
	ts.press(key.NameEscape, 0)
	ts.settle()
	assert.Equal(t, []workspace.SavedValue{arr}, ts.watched())
	assert.Empty(t, v.expr.Text(), "Escape gives the edit up")
	assert.Contains(t, labels(&ts.router), "Add array")
}

func TestRemovingValuesKeepsTheFocus(t *testing.T) {
	ts := valueShell(t, "rax", "rbx", "rcx")
	v := &ts.shell.values
	ts.focus(&v.rows[1])
	ts.enter()
	ts.focus(&v.removes[1])
	ts.enter()
	assert.Empty(t, v.expr.Text(), "the entry in the form is gone")
	assert.True(t, ts.focused(&v.removes[1]))
	ts.enter()
	assert.True(t, ts.focused(&v.removes[0]))
	assert.Equal(t, []workspace.SavedValue{{Expr: "rax", Type: app.ValueHex}}, ts.watched())
	ts.enter()
	assert.True(t, ts.focused(&v.expr))
	assert.Empty(t, ts.watched())
}

func TestValuesShowMarksErrorsAndWhichStop(t *testing.T) {
	ts := valueShell(t, "rax")
	stop := func(line int) {
		seq := ts.ctrl.Snapshot().StopSeq
		ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: line, RIP: 0x401000 + uint64(line)}})
		waitUntilTrue(t, "stop", func() bool { return ts.ctrl.Snapshot().StopSeq > seq })
		ts.valuesRead()
	}
	assert.Contains(t, labels(&ts.router), "0x0")
	assert.NotContains(t, labels(&ts.router), "*")
	ts.dbg.evalAddr.Store(0x2A)
	stop(2)
	assert.Contains(t, labels(&ts.router), "0x2A")
	assert.Contains(t, labels(&ts.router), "*")

	ts.ctrl.HistoryStepBack()
	ts.settle()
	assert.Contains(t, labels(&ts.router), "current stop, not the past one")
	assert.Contains(t, labels(&ts.router), "0x2A")

	ts.dbg.evalFail.Store(true)
	stop(3)
	assert.Contains(t, labels(&ts.router), `No symbol "nosuch" in current context.`)
	assert.NotContains(t, labels(&ts.router), "*")

	ts.ctrl.StopDebug()
	ts.settle()
	assert.Contains(t, labels(&ts.router), "read when a program stops")
	assert.Contains(t, labels(&ts.router), "–")
}

// In a short pane every control is reached with Tab, which scrolls to it.
func TestTabReachesTheWatchpointsPastTheValues(t *testing.T) {
	exprs := make([]string, 20)
	for i := range exprs {
		exprs[i] = fmt.Sprintf("[rsi+%d]", i)
	}
	ts := valueShell(t, exprs...)
	ts.h = 500
	ts.settle()
	v := &ts.shell.values
	ts.focus(&v.expr)
	seen := map[any]bool{}
	for range 100 {
		ts.tab()
		for i := range exprs {
			seen[&v.rows[i]] = seen[&v.rows[i]] || ts.focused(&v.rows[i])
			seen[&v.removes[i]] = seen[&v.removes[i]] || ts.focused(&v.removes[i])
		}
		if ts.focused(&ts.shell.watchExprInput) {
			break
		}
	}
	require.True(t, ts.focused(&ts.shell.watchExprInput), "the watchpoints are out of reach")
	for tag, ok := range seen {
		assert.True(t, ok, "%T skipped", tag)
	}

	ts.shell.watchList.ScrollTo(0)
	ts.settle()
	require.NotContains(t, labels(&ts.router), "HARDWARE WATCH")
	runInPalette(ts, "focus watchpoints")
	ts.settle()
	assert.Contains(t, labels(&ts.router), "HARDWARE WATCH")
}

func TestCopyWatchTabHasTheValues(t *testing.T) {
	ts := valueShell(t, "rax")
	ts.focus(&ts.shell.subFocus)
	ts.command(app.CmdCopyPanel)
	assert.True(t, strings.Contains(ts.lastLog(), "watched values"), "%s", ts.lastLog())
}
