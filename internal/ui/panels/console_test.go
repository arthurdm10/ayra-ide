package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsoleFiltersAndContextualInput(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.ctrl.ClearLogs()
	ts.ctrl.AppendLog("build succeeded")
	ts.ctrl.AppendLog("│ hello world")
	ts.ctrl.AppendLog("[step] mov rax, 1")
	ts.ctrl.AppendLog("[debug] hit breakpoint")
	ts.ctrl.AppendLog("ERROR: something broke")
	ts.settle()

	// Idle state hides stdin bar until toggled or running.
	assert.False(t, ts.router.Source().Focused(&s.consoleInput))
	assert.False(t, s.consoleInputShown(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), ts.ctrl.Snapshot()))
	assert.NotContains(t, labels(&ts.router), "stdin")

	// Clicking Input pins and reveals the input bar.
	ts.clickLabel("Input", 0)
	ts.settle()
	assert.True(t, s.consoleInputPinned)
	assert.Contains(t, labels(&ts.router), "stdin")

	// Clicking Input again while idle collapses it.
	ts.clickLabel("Input", 0)
	ts.settle()
	assert.False(t, s.consoleInputPinned)
	assert.NotContains(t, labels(&ts.router), "stdin")

	// Channel filters show only matching entries.
	ts.clickLabel("Program I/O", 0)
	ts.settle()
	got := labels(&ts.router)
	assert.Contains(t, got, "│ hello world")
	assert.NotContains(t, got, "[step] mov rax, 1")
	assert.NotContains(t, got, "ERROR: something broke")

	ts.clickLabel("Debugger", 0)
	ts.settle()
	got = labels(&ts.router)
	assert.Contains(t, got, "[step] mov rax, 1")
	assert.Contains(t, got, "[debug] hit breakpoint")
	assert.NotContains(t, got, "│ hello world")
	assert.NotContains(t, got, "ERROR: something broke")

	ts.clickLabel("Errors", 0)
	ts.settle()
	got = labels(&ts.router)
	assert.Contains(t, got, "ERROR: something broke")
	assert.NotContains(t, got, "│ hello world")
	assert.NotContains(t, got, "[step] mov rax, 1")

	// Empty filter result shows clear placeholder message.
	ts.ctrl.ClearLogs()
	ts.ctrl.AppendLog("│ only program output")
	ts.settle()
	assert.Contains(t, labels(&ts.router), "No matching console entries.")

	// CmdConsoleFocus reveals stdin even while idle (disabled until a session runs).
	ts.command(app.CmdConsoleFocus)
	ts.settle()
	require.True(t, s.consoleInputPinned)
	assert.Contains(t, labels(&ts.router), "stdin")

	// Active debug session shows input bar automatically even when unpinned and allows focus.
	s.consoleInputPinned = false
	ts.startDebugSession()
	ts.settle()
	assert.Contains(t, labels(&ts.router), "stdin")
	ts.command(app.CmdConsoleFocus)
	ts.settle()
	assert.True(t, ts.focused(&s.consoleInput))
}
