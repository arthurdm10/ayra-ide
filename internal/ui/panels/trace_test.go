package panels

import (
	"strings"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const traceSrc = ".text\n.globl _start\n_start:\n    mov $3, %rcx\nagain:\n    dec %rcx\n    jnz again\n"

// traceShell is a shell on traceSrc with the caret on 1-based line.
func traceShell(t *testing.T, line int) *testShell {
	t.Helper()
	ts := newTestShell(t, nil)
	ts.shell.editor.SetText(traceSrc)
	ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, traceSrc)
	ts.frame()
	ts.caretTo(line)
	return ts
}

func (ts *testShell) caretTo(line int) {
	ts.t.Helper()
	at := 0
	for range line - 1 {
		at += strings.IndexByte(traceSrc[at:], '\n') + 1
	}
	ts.shell.editor.SetCaret(at, at)
	ts.focus(ts.shell.editor)
}

func (ts *testShell) openTrace() {
	ts.t.Helper()
	ts.press(key.NameF9, key.ModCtrl|key.ModShift)
	ts.frame()
	ts.frame()
	require.Equal(ts.t, inspectorTabTrace, ts.shell.activeInspectorTab, "want the Trace tab")
	require.True(ts.t, ts.focused(&ts.shell.traceCols), "want the Trace tab with its columns focused")
}

// submitTrace types columns in the focused field and presses Enter.
func (ts *testShell) submitTrace(columns string) app.TraceState {
	ts.t.Helper()
	ts.shell.traceCols.SetText(columns)
	ts.press(key.NameReturn, 0)
	ts.frame()
	return ts.ctrl.Snapshot().Trace
}

func TestTraceLineCommandOpensPanel(t *testing.T) {
	for _, preset := range []string{config.KeymapVSCode, config.KeymapJetBrains, config.KeymapGDB} {
		t.Run(preset, func(t *testing.T) {
			ts := traceShell(t, 6)
			ts.shell.applyKeymap(preset, nil)
			ts.openTrace()
			snap := ts.ctrl.Snapshot()
			want := tabTitleByID(snap, snap.ActiveTabID) + ":6 · values just before the line runs"
			assert.Equal(t, want, ts.shell.traceWhere(snap), "traceWhere")
		})
	}
}

func TestTracePanelSetsTrace(t *testing.T) {
	ts := traceShell(t, 6)
	ts.openTrace()
	ts.shell.traceSkip.SetText("4")
	ts.shell.traceCond.SetText("$rcx < 3")
	tr := ts.submitTrace("rcx, [rsi]")
	require.Equal(t, "rcx, [rsi]", tr.Spec.Columns)
	require.Equal(t, 6, tr.Spec.Line)
	require.Equal(t, 4, tr.Spec.Skip)
	require.Equal(t, "$rcx < 3", tr.Spec.Condition)
	require.Empty(t, ts.shell.traceErr)
	got := ts.submitTrace("counter")
	assert.Equal(t, tr.ID, got.ID, "a refused edit changed the trace")
	assert.Equal(t, tr.Spec, got.Spec, "a refused edit changed the trace")
	assert.Contains(t, ts.shell.traceErr, "[counter]", "error = %q, want the hint about [counter]", ts.shell.traceErr)
	ts.shell.traceSkip.SetText("99999999999999999999")
	huge := ts.submitTrace("rcx")
	assert.Equal(t, tr.ID, huge.ID, "huge skip: trace %+v, want it refused", huge.Spec)
	assert.NotEmpty(t, ts.shell.traceErr, "huge skip: want it refused")

	ts.shell.btnTraceClear.Click()
	ts.frame()
	if assert.Zero(t, ts.ctrl.Snapshot().Trace.ID, "after Clear") {
		assert.Empty(t, ts.shell.traceErr, "after Clear")
	}
}

func TestTraceShortcutOnSameLineKeepsColumns(t *testing.T) {
	ts := traceShell(t, 6)
	ts.openTrace()
	ts.shell.traceSkip.SetText("2")
	ts.shell.traceCond.SetText("$rcx < 3")
	ts.submitTrace("rcx, ZF")
	ts.shell.traceCols.SetText("half an edi")
	ts.shell.traceSkip.SetText("")
	ts.shell.traceCond.SetText("")
	ts.caretTo(6)
	ts.openTrace()
	cols, skip := ts.shell.traceCols.Text(), ts.shell.traceSkip.Text()
	assert.Equal(t, "rcx, ZF", cols)
	assert.Equal(t, "2", skip)
	assert.Equal(t, "$rcx < 3", ts.shell.traceCond.Text())
}

// tracedRows gives the running session n rows of one column.
func tracedRows(t *testing.T, ts *testShell, n int) app.TraceState {
	t.Helper()
	ts.openTrace()
	id := ts.submitTrace("rcx").ID
	waitUntilTrue(t, "session", func() bool {
		ts.dbg.mu.Lock()
		defer ts.dbg.mu.Unlock()
		return ts.dbg.events != nil
	})
	for i := range n {
		ts.dbg.sendEvent(debug.Event{Kind: debug.EventTrace, Trace: debug.TraceHit{ID: id, Values: []uint64{uint64(i)}}})
	}
	waitForCondition(t, 5*time.Second, "rows", func() bool { return len(ts.ctrl.Snapshot().Trace.Rows) == n })
	return ts.ctrl.Snapshot().Trace
}

func TestTraceCopyPanel(t *testing.T) {
	ts := traceShell(t, 6)
	tr := tracedRows(t, ts, 2)
	runInPalette(ts, "Copy Inspector Panel")
	want := app.FormatTraceText(tr, ts.ctrl.Snapshot().RegisterFormat)
	_, got, ok := ts.router.WriteClipboard()
	assert.True(t, ok, "clipboard = %q, %v; want %q", got, ok, want)
	assert.Equal(t, want, string(got), "clipboard = %q, %v; want %q", got, ok, want)
	assert.Equal(t, 3, strings.Count(want, "\n"), "clipboard = %q, %v; want %q", got, ok, want)
}

func TestTraceNeedsSourceTab(t *testing.T) {
	ts := mainDisasm(t)
	ts.command(app.CmdTraceLine)
	assert.Equal(t, "[disasm] Trace This Line… needs a source tab", ts.lastLog(), "log")
	assert.NotEqual(t, inspectorTabTrace, ts.shell.activeInspectorTab, "the Trace tab opened for a line the user cannot see")
}

func TestTracePanelFocusCycles(t *testing.T) {
	ts := traceShell(t, 6)
	ts.openTrace()
	for name, ed := range map[string]any{"columns": &ts.shell.traceCols, "skip": &ts.shell.traceSkip, "condition": &ts.shell.traceCond} {
		ts.focus(ed)
		ts.shell.lastPanel = panelEditor
		got := ts.shell.focusedPanel(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h))
		assert.Equal(t, panelInspector, got, "%s focused: panel %v, want the inspector", name, got)
	}
}

func TestTraceLayoutWithManyRows(t *testing.T) {
	ts := traceShell(t, 6)
	tracedRows(t, ts, app.MaxTraceRows)
	ts.frame()
	n := ts.shell.traceList.Position.Count
	assert.NotEqual(t, 0, n)
	assert.Less(t, n, 200)
	got, want := ts.shell.traceStatus(ts.ctrl.Snapshot()), "First 10000 rows. Raise Skip or set a condition to see later ones."
	assert.Equal(t, want, got, "status")
}

func TestTraceStatus(t *testing.T) {
	ts := traceShell(t, 6)
	snap := ts.ctrl.Snapshot()
	snap.Trace = app.TraceState{ID: 1, Spec: app.TraceSpec{DocID: snap.ActiveTabID, Line: 6}}
	for n, want := range map[int]string{0: "No rows yet. A row is added each time the line is reached.", 1: "1 row", 2: "2 rows"} {
		snap.Trace.Rows = make([]app.TraceRow, n)
		assert.Equal(t, want, ts.shell.traceStatus(snap), "%d rows", n)
	}

	// With another line chosen but not traced yet, the rows are still line 6's.
	snap.Trace.Rows = make([]app.TraceRow, 2)
	ts.shell.traceDoc, ts.shell.traceLine = snap.ActiveTabID, 4
	got, want := ts.shell.traceStatus(snap), tabTitleByID(snap, snap.ActiveTabID)+":6 · 2 rows"
	assert.Equal(t, want, got, "another line chosen")
}

func TestTraceRendersAcrossThemes(t *testing.T) {
	ts := traceShell(t, 6)
	ts.shell.activeInspectorTab = inspectorTabTrace
	ts.frame() // the hint, with no trace
	tracedRows(t, ts, 3)
	id := ts.ctrl.Snapshot().Trace.ID
	ts.dbg.sendEvent(debug.Event{Kind: debug.EventTrace, Trace: debug.TraceHit{ID: id}}) // unreadable
	for _, w := range []int{1280, 700} {
		ts.w = w
		for _, theme := range []string{"high-contrast-light", "cvd-safe-dark"} {
			ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = theme })
			ts.frame()
		}
	}
}
