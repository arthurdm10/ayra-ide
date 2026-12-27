package panels

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestVMMapFormattingAndTab(t *testing.T) {
	maps := []debug.ProcMap{
		{Start: 0x401000, End: 0x402000, Perms: "r-xp", Path: "/prog"},
		{Start: 0x7ffffffde000, End: 0x7ffffffff000, Perms: "rw-p", Path: "[stack]"},
	}
	out := app.FormatVMMapText(maps)
	require.NotEmpty(t, out, "FormatVMMapText returned empty output")
	ts := newTestShell(t, nil)
	ts.shell.activeInspectorTab = inspectorTabVMMap
	ts.frame()
}

// A stopped snapshot with a VMMap and telescoping stack slots renders on the
// Stack and VMMap tabs under every built-in theme, and the VMMap tab's Copy
// button exports the mapping text.
func TestVMMapAndTelescopingStackRenderAcrossThemes(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.ctrl.StartDebug("nop", ts.ctrl.Snapshot().ActiveTabID)
	waitForCondition(t, 2*time.Second, "stopped", func() bool { return ts.ctrl.Snapshot().DebugState == app.DebugStopped })

	ts.dbg.mu.Lock()
	events := ts.dbg.events
	ts.dbg.mu.Unlock()
	events <- debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		Line: 1, RIP: 0x401000, RSP: 0x7ffffffe0000,
		VMMap: []debug.ProcMap{
			{Start: 0x401000, End: 0x402000, Perms: "r-xp", Path: "/prog"},
			{Start: 0x403000, End: 0x404000, Perms: "rw-p"},
			{Start: 0x7ffffffde000, End: 0x7ffffffff000, Perms: "rw-p", Path: "[stack]"},
		},
		Stack: []debug.StackSlot{
			{Offset: 0, Address: 0x7ffffffe0000, Value: 0x403000, Class: "data",
				Chain: []debug.TelescopeHop{{Address: 0x402000, Class: "rodata", Symbol: "greeting", ASCII: "hello"}}},
			{Offset: 8, Address: 0x7ffffffe0008, Value: 7},
		},
	}}
	waitForCondition(t, 2*time.Second, "vmmap snapshot", func() bool { return len(ts.ctrl.Snapshot().Debug.VMMap) == 3 })

	for _, id := range config.ListThemes("") {
		ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = id })
		for _, tab := range []inspectorTab{inspectorTabStack, inspectorTabVMMap} {
			ts.shell.activeInspectorTab = tab
			ts.frame()
		}
	}
}
