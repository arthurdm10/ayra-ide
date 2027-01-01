package panels

import (
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openBreakpointDialog(ts *testShell, line0 int, opts app.BreakpointOptions) string {
	id := ts.ctrl.Snapshot().ActiveTabID
	ts.shell.bpDialog.Open(id, line0, opts)
	ts.frame()
	return id
}

func TestBreakpointDialogSaveAppliesOptions(t *testing.T) {
	ts := newTestShell(t, nil)
	d := ts.shell.bpDialog
	id := openBreakpointDialog(ts, 2, app.BreakpointOptions{})

	d.cond.SetText("$rcx == 2")
	d.skip.SetText("2")
	ts.focus(&d.cond)
	ts.press(key.NameReturn, 0)

	got, ok := ts.ctrl.BreakpointAt(id, 2)
	require.True(t, ok, "BreakpointAt = %+v, %v", got, ok)
	require.Equal(t, app.BreakpointOptions{Condition: "$rcx == 2", IgnoreCount: 2}, got, "BreakpointAt = %+v, %v", got, ok)
	require.False(t, d.IsOpen(), "dialog still open after saving")
}

func TestBreakpointDialogBlocksInvalidLog(t *testing.T) {
	ts := newTestShell(t, nil)
	d := ts.shell.bpDialog
	id := openBreakpointDialog(ts, 2, app.BreakpointOptions{})

	d.logs = true
	d.logMsg.SetText("{")
	ts.frame()
	require.Equal(t, statusError, d.statusKind)
	require.NotEmpty(t, d.status)
	ts.focus(&d.logMsg)
	ts.press(key.NameReturn, 0)
	require.True(t, d.IsOpen(), "dialog closed despite an invalid log message")
	require.False(t, ts.ctrl.HasBreakpoint(id, 2), "an invalid draft created a breakpoint")
}

func TestBreakpointDialogIsCentered(t *testing.T) {
	ts := newTestShell(t, nil)
	openBreakpointDialog(ts, 15, app.BreakpointOptions{})
	top, bottom := ts.tipBounds("New breakpoint on line "), ts.lastBounds("Save")
	require.InDelta(t, ts.h, top.Min.Y+bottom.Max.Y, 4, "title at %v, buttons at %v, window height %d", top, bottom, ts.h)
	fields := ts.lastBounds(ts.shell.bpDialog.code) // those of the list it is in, as wide as the panel
	require.InDelta(t, ts.w, fields.Min.X+fields.Max.X, 4, "at %v, window width %d", fields, ts.w)
}

func TestBreakpointDialogEscCancels(t *testing.T) {
	ts := newTestShell(t, nil)
	d := ts.shell.bpDialog
	id := ts.ctrl.Snapshot().ActiveTabID
	orig := app.BreakpointOptions{Condition: "$rax == 1"}
	require.NoError(t, ts.ctrl.SetBreakpointOptions(id, 2, orig))
	openBreakpointDialog(ts, 2, orig)
	d.cond.SetText("$rax == 99")
	ts.frame()
	ts.press(key.NameEscape, 0)

	require.False(t, d.IsOpen(), "Esc did not close the dialog")
	got, _ := ts.ctrl.BreakpointAt(id, 2)
	require.Equal(t, orig, got, "options = %+v after Esc, want %+v", got, orig)
}

func TestBreakpointDialogRemove(t *testing.T) {
	ts := newTestShell(t, nil)
	d := ts.shell.bpDialog
	id := ts.ctrl.Snapshot().ActiveTabID
	ts.ctrl.ToggleBreakpoint(id, 2)
	openBreakpointDialog(ts, 2, app.BreakpointOptions{})

	d.btnRemove.Click()
	ts.frame()
	require.False(t, ts.ctrl.HasBreakpoint(id, 2), "Remove left the breakpoint in place")
	require.False(t, d.IsOpen(), "dialog still open after Remove")
}

func TestBreakpointDialogShowsLiveCheck(t *testing.T) {
	t.Run("idle", func(t *testing.T) {
		ts := newTestShell(t, nil)
		d := ts.shell.bpDialog
		openBreakpointDialog(ts, 2, app.BreakpointOptions{})
		d.logs = true
		d.logMsg.SetText("{$rax}")
		waitUntilTrue(t, "static answer", func() bool {
			ts.frame()
			return d.status == "Checked when the debugger next stops"
		})
	})

	t.Run("stopped", func(t *testing.T) {
		ts := newTestShell(t, nil)
		ts.ctrl.StartDebug("mov $0, %eax\n", ts.ctrl.Snapshot().ActiveTabID)
		waitUntilTrue(t, "debug stopped", func() bool {
			ts.frame()
			return ts.ctrl.Snapshot().DebugState == app.DebugStopped
		})
		ts.dbg.evalFail.Store(true)
		d := ts.shell.bpDialog
		openBreakpointDialog(ts, 2, app.BreakpointOptions{})
		d.logs = true
		d.logMsg.SetText("{nosuch}")
		waitUntilTrue(t, "live error", func() bool {
			ts.frame()
			return d.statusKind == statusError && strings.Contains(d.status, "nosuch")
		})
		ts.dbg.evalFail.Store(false)
		d.logs = true
		d.logMsg.SetText("{f()}")
		waitUntilTrue(t, "note on a call", func() bool {
			ts.frame()
			return d.statusKind == statusNote && strings.Contains(d.status, "may call a function")
		})
		d.logs = true
		d.logMsg.SetText("{$rax}")
		waitUntilTrue(t, "live success", func() bool {
			ts.frame()
			return d.statusKind == statusOK
		})
	})
}

func TestBreakpointDialogWarnsAboutAMissingDollar(t *testing.T) {
	const warning = "GDB needs a $ before a register: write $rcx"
	ts := newTestShell(t, nil)
	d := ts.shell.bpDialog
	id := openBreakpointDialog(ts, 2, app.BreakpointOptions{})
	d.cond.SetText("rcx == 2")
	ts.settle()
	require.Equal(t, statusWarning, d.statusKind)
	require.Contains(t, labels(&ts.router), warning)

	d.cond.SetText("$rcx == 2")
	ts.settle()
	require.NotContains(t, labels(&ts.router), warning)
	require.Equal(t, "Checked when the debugger next stops", d.status)

	d.cond.SetText("rcx == 2") // a symbol can have that name
	ts.settle()
	d.btnSave.Click()
	ts.settle()
	got, ok := ts.ctrl.BreakpointAt(id, 2)
	require.True(t, ok, "the warning kept the breakpoint from being saved")
	require.Equal(t, "rcx == 2", got.Condition)
}

// The warning can be about a symbol that exists, so GDB's own error stays visible.
func TestBreakpointDialogShowsTheWarningAndTheError(t *testing.T) {
	d := &BreakpointDialog{checkSeq: 1}
	const hint, gdb = "GDB needs a $ before a register: write $cl", `No symbol "nosuch" in current context.`
	text, kind := d.statusLine(nil, app.BreakpointCheck{Seq: 1, Live: true, Hint: hint, Err: gdb})
	require.Equal(t, hint+"\n"+gdb, text)
	require.Equal(t, statusWarning, kind)
	text, _ = d.statusLine(nil, app.BreakpointCheck{Seq: 1, Hint: hint})
	require.Equal(t, hint, text)
}

func TestBreakpointGutterDisabledHover(t *testing.T) {
	ts := newTestShell(t, nil)
	id := ts.ctrl.Snapshot().ActiveTabID
	ts.ctrl.UpdateTabContent(id, strings.Repeat("nop\n", 5))
	require.NoError(t, ts.ctrl.SetBreakpointOptions(id, 2, app.BreakpointOptions{Disabled: true, Condition: "$rcx == 2"}))
	ts.frame()
	hi := ts.shell.bpGutter.HandleHover(2)
	require.NotNil(t, hi)
	require.Equal(t, "Breakpoint (disabled) · if $rcx == 2\nCtrl+click to edit it", hi.Text)

	require.NoError(t, ts.ctrl.SetBreakpointOptions(id, 3, app.BreakpointOptions{IgnoreCount: 4, LogMessage: "n={$rax}"}))
	hi = ts.shell.bpGutter.HandleHover(3)
	require.NotNil(t, hi)
	require.Equal(t, "Breakpoint · skip 4 · log: n={$rax}\nCtrl+click to edit it", hi.Text)
}

func TestBreakpointGutterCtrlClickOpensDialog(t *testing.T) {
	ts := newTestShell(t, nil)
	id := ts.ctrl.Snapshot().ActiveTabID
	g := ts.shell.bpGutter
	require.True(t, g.HandleClick(2, pointer.Mouse, 1, key.ModCtrl), "Ctrl+click was not handled")
	require.True(t, ts.shell.bpDialog.IsOpen(), "Ctrl+click did not open the dialog")
	require.False(t, ts.ctrl.HasBreakpoint(id, 2), "Ctrl+click toggled the breakpoint")
	ts.shell.bpDialog.Close()
	require.True(t, g.HandleClick(2, pointer.Mouse, 1, 0), "a plain click should still toggle the breakpoint")
	require.True(t, ts.ctrl.HasBreakpoint(id, 2), "a plain click should still toggle the breakpoint")
}

func TestEditBreakpointCommandOpensDialogOnCaretLine(t *testing.T) {
	ts := newTestShell(t, nil)
	snap := ts.ctrl.Snapshot()
	gtx := newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)
	ts.shell.dispatch(gtx, app.CmdEditBreakpoint, snap)
	require.True(t, ts.shell.bpDialog.IsOpen(), "CmdEditBreakpoint did not open the dialog")
	ts.shell.bpDialog.Close()

	id := snap.ActiveTabID
	ts.ctrl.ToggleBreakpoint(id, 0)
	ts.shell.dispatch(gtx, app.CmdToggleBreakpointEnabled, snap)
	got, _ := ts.ctrl.BreakpointAt(id, 0)
	require.True(t, got.Disabled, "CmdToggleBreakpointEnabled left the breakpoint enabled: %+v", got)
}

func TestBreakpointDialogCancelAndRemoveRestoreBackground(t *testing.T) {
	for _, tc := range []struct {
		name  string
		click func(*BreakpointDialog)
	}{
		{"cancel", func(d *BreakpointDialog) { d.btnCancel.Click() }},
		{"remove without breakpoint", func(d *BreakpointDialog) { d.btnRemove.Click() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestShell(t, nil)
			d := ts.shell.bpDialog
			openBreakpointDialog(ts, 2, app.BreakpointOptions{})

			tc.click(d)
			ts.frame()
			require.False(t, d.IsOpen(), "%s did not close the dialog", tc.name)
			// Execute FocusCmd + InvalidateCmd queued by Shell.Layout.
			ts.frame()
			require.True(t, ts.focused(ts.shell.editor), "editor did not regain focus after %s", tc.name)
			id := ts.ctrl.Snapshot().ActiveTabID
			ts.press(key.Name("F9"), 0)
			require.True(t, ts.ctrl.HasBreakpoint(id, 0), "F9 did not toggle breakpoint after %s", tc.name)
		})
	}
}

// Logging is a choice of its own: its message is kept but not saved while the
// breakpoint is set to stop, and is needed while it is set to log.
func TestBreakpointDialogStopOrLog(t *testing.T) {
	ts := newTestShell(t, nil)
	d := ts.shell.bpDialog
	id := ts.ctrl.Snapshot().ActiveTabID
	orig := app.BreakpointOptions{LogMessage: "n={$rax}"}
	require.NoError(t, ts.ctrl.SetBreakpointOptions(id, 15, orig))
	openBreakpointDialog(ts, 15, orig)
	require.True(t, d.logs, "a logpoint opens as one")
	assert.Contains(t, labels(&ts.router), "xor rax, rax", "the code of the line")

	ts.clickLabel("Stop", 0)
	ts.settle()
	ts.clickLabel("Save", 0)
	ts.settle()
	got, _ := ts.ctrl.BreakpointAt(id, 15)
	assert.Equal(t, app.BreakpointOptions{}, got)

	openBreakpointDialog(ts, 15, got)
	ts.clickLabel("Log a message", 0)
	ts.settle()
	assert.True(t, ts.focused(&d.logMsg), "the message is next to write")
	assert.Equal(t, statusNote, d.statusKind, "not written yet is no error")
	ts.clickLabel("Save", 0)
	ts.settle()
	assert.True(t, d.IsOpen(), "saved a logpoint without a message")
	d.logMsg.SetText("hit")
	ts.clickLabel("Enabled", 0)
	ts.settle()
	ts.clickLabel("Save", 0)
	ts.settle()
	got, _ = ts.ctrl.BreakpointAt(id, 15)
	assert.Equal(t, app.BreakpointOptions{Disabled: true, LogMessage: "hit"}, got)
}

// In a window too short for all of it, the fields scroll and the buttons stay.
func TestBreakpointDialogFitsAShortWindow(t *testing.T) {
	ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = 2.5 })
	ts.resize(1280, 800)
	openBreakpointDialog(ts, 2, app.BreakpointOptions{LogMessage: "hit"})
	ts.settle()
	assert.LessOrEqual(t, ts.lastBounds("Save").Max.Y, 800)
	assert.GreaterOrEqual(t, ts.tipBounds("New breakpoint on line ").Min.Y, 0)
}
