package panels

import (
	"strings"
	"testing"
	"time"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"

	"gioui.org/io/key"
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
	if ts.shell.activeInspectorTab != inspectorTabTrace || !ts.focused(&ts.shell.traceCols) {
		ts.t.Fatalf("tab %v, columns focused %v; want the Trace tab with its columns focused",
			ts.shell.activeInspectorTab, ts.focused(&ts.shell.traceCols))
	}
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
			ts.shell.applyKeymap(preset)
			ts.openTrace()
			snap := ts.ctrl.Snapshot()
			want := tabTitleByID(snap, snap.ActiveTabID) + ":6 · values just before the line runs"
			if got := ts.shell.traceWhere(snap); got != want {
				t.Errorf("traceWhere = %q, want %q", got, want)
			}
		})
	}
}

func TestTracePanelSetsTrace(t *testing.T) {
	ts := traceShell(t, 6)
	ts.openTrace()
	ts.shell.traceSkip.SetText("4")
	tr := ts.submitTrace("rcx, [rsi]")
	if tr.Spec.Columns != "rcx, [rsi]" || tr.Spec.Line != 6 || tr.Spec.Skip != 4 || ts.shell.traceErr != "" {
		t.Fatalf("trace = %+v, error %q", tr.Spec, ts.shell.traceErr)
	}
	got := ts.submitTrace("counter")
	if got.ID != tr.ID || got.Spec != tr.Spec {
		t.Errorf("a refused edit changed the trace to %+v", got.Spec)
	}
	if !strings.Contains(ts.shell.traceErr, "[counter]") {
		t.Errorf("error = %q, want the hint about [counter]", ts.shell.traceErr)
	}
	ts.shell.traceSkip.SetText("99999999999999999999")
	if got := ts.submitTrace("rcx"); got.ID != tr.ID || ts.shell.traceErr == "" {
		t.Errorf("huge skip: trace %+v, error %q; want it refused", got.Spec, ts.shell.traceErr)
	}

	ts.shell.btnTraceClear.Click()
	ts.frame()
	if tr := ts.ctrl.Snapshot().Trace; tr.ID != 0 || ts.shell.traceErr != "" {
		t.Errorf("after Clear: trace %+v, error %q", tr, ts.shell.traceErr)
	}
}

func TestTraceShortcutOnSameLineKeepsColumns(t *testing.T) {
	ts := traceShell(t, 6)
	ts.openTrace()
	ts.shell.traceSkip.SetText("2")
	ts.submitTrace("rcx, ZF")
	ts.shell.traceCols.SetText("half an edi")
	ts.shell.traceSkip.SetText("")
	ts.caretTo(6)
	ts.openTrace()
	if cols, skip := ts.shell.traceCols.Text(), ts.shell.traceSkip.Text(); cols != "rcx, ZF" || skip != "2" {
		t.Errorf("fields = %q and %q, want the trace's own", cols, skip)
	}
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
	if _, got, ok := ts.router.WriteClipboard(); !ok || string(got) != want || strings.Count(want, "\n") != 3 {
		t.Errorf("clipboard = %q, %v; want %q", got, ok, want)
	}
}

func TestTraceNeedsSourceTab(t *testing.T) {
	ts := mainDisasm(t)
	ts.command(app.CmdTraceLine)
	if got := ts.lastLog(); got != "[disasm] Trace This Line… needs a source tab" {
		t.Errorf("log = %q", got)
	}
	if ts.shell.activeInspectorTab == inspectorTabTrace {
		t.Error("the Trace tab opened for a line the user cannot see")
	}
}

func TestTracePanelFocusCycles(t *testing.T) {
	ts := traceShell(t, 6)
	ts.openTrace()
	for name, ed := range map[string]any{"columns": &ts.shell.traceCols, "skip": &ts.shell.traceSkip} {
		ts.focus(ed)
		ts.shell.lastPanel = panelEditor
		if got := ts.shell.focusedPanel(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)); got != panelInspector {
			t.Errorf("%s focused: panel %v, want the inspector", name, got)
		}
	}
}

func TestTraceLayoutWithManyRows(t *testing.T) {
	ts := traceShell(t, 6)
	tracedRows(t, ts, app.MaxTraceRows)
	ts.frame()
	if n := ts.shell.traceList.Position.Count; n == 0 || n >= 200 {
		t.Errorf("%d rows laid out, want only the visible ones", n)
	}
	if got, want := ts.shell.traceStatus(ts.ctrl.Snapshot()), "First 10000 rows. Raise Skip to see later ones."; got != want {
		t.Errorf("status = %q, want %q", got, want)
	}
}

func TestTraceStatus(t *testing.T) {
	ts := traceShell(t, 6)
	snap := ts.ctrl.Snapshot()
	snap.Trace = app.TraceState{ID: 1, Spec: app.TraceSpec{DocID: snap.ActiveTabID, Line: 6}}
	for n, want := range map[int]string{0: "No rows yet. A row is added each time the line is reached.", 1: "1 row", 2: "2 rows"} {
		snap.Trace.Rows = make([]app.TraceRow, n)
		if got := ts.shell.traceStatus(snap); got != want {
			t.Errorf("%d rows: %q, want %q", n, got, want)
		}
	}

	// With another line chosen but not traced yet, the rows are still line 6's.
	snap.Trace.Rows = make([]app.TraceRow, 2)
	ts.shell.traceDoc, ts.shell.traceLine = snap.ActiveTabID, 4
	if got, want := ts.shell.traceStatus(snap), tabTitleByID(snap, snap.ActiveTabID)+":6 · 2 rows"; got != want {
		t.Errorf("another line chosen: %q, want %q", got, want)
	}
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
