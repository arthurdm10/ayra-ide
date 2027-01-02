package panels

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// machineSnap is a stop in 16-bit code with text on the screen.
func machineSnap() debug.Snapshot {
	screen := make([]uint16, debug.ScreenRows*debug.ScreenCols)
	for i, text := range []string{"Booting from Hard Disk...", "Hello"} {
		for j, ch := range []byte(text) {
			screen[i*debug.ScreenCols+j] = 0x0700 | uint16(ch)
		}
	}
	snap := debug.Snapshot{
		Line: 1, RIP: 0x7c10, RSP: 0x90fe, WordSize: 2, FramesReason: "call frames only in 64-bit code",
		Machine: &debug.MachineState{
			Bits:     16,
			Segments: []debug.Segment{{Name: "CS", Selector: 0x7c0, Base: 0x7c00}, {Name: "SS", Selector: 0x900, Base: 0x9000}},
			Control:  []debug.ControlRegister{{Name: "CR0", Value: 0x11, Fields: []debug.ControlField{{Name: "PE", Value: 1}}}, {Name: "CR3", Value: 0x1000}},
			Screen:   screen,
		},
	}
	for i := range 32 {
		snap.Stack = append(snap.Stack, debug.StackSlot{Offset: 2 * i, Address: snap.RSP + uint64(2*i), Value: 0x1200 + uint64(i)})
	}
	for _, name := range strings.Fields("RAX RBX RCX RDX RSI RDI RBP RSP R8 R9 R10 R11 R12 R13 R14 R15 RIP") {
		snap.Registers = append(snap.Registers, debug.RegisterEntry{Name: name, Value: 0x42})
	}
	return snap
}

func TestMachineView(t *testing.T) {
	ts := newTestShell(t, nil)
	has := func(l string) bool { return slices.Contains(labels(&ts.router), l) }
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000})
	ts.settle()
	ts.clickLabel(ts.shell.inspectorLabels.moreLabel, 0)
	ts.settle()
	assert.False(t, has("Screen"), "a program has no text screen")
	assert.False(t, has("16-bit real"))

	ts = newTestShell(t, nil)
	startStoppedWithRichSnap(t, ts, machineSnap())
	ts.settle()
	for _, want := range []string{"16-bit real", "CS 07C0 base 0x7C00", "SS 0900 base 0x9000", "CR0", "CR3"} {
		assert.True(t, has(want), "the CPU section does not show %q: %v", want, labels(&ts.router))
	}
	ts.clickLabel(ts.shell.inspectorLabels.moreLabel, 0)
	ts.settle()
	ts.clickLabel("Screen", 0)
	ts.settle()
	assert.Equal(t, inspectorTabScreen, ts.shell.activeInspectorTab)
	assert.True(t, has("Booting from Hard Disk..."))
	assert.True(t, has("Hello"))

	ts.shell.activeInspectorTab = inspectorTabStack
	ts.focus(ts.shell.editor)
	ts.command(app.CmdFocusScreen)
	ts.settle()
	assert.Equal(t, inspectorTabScreen, ts.shell.activeInspectorTab)
	assert.True(t, ts.router.Source().Focused(ts.shell.panelTag(panelInspector)))
	for _, id := range config.ListThemes("") {
		ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = id })
		ts.frame()
	}
}

// The tab is there for a machine project and for a machine only.
func TestScreenTabWithoutAMachine(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.command(app.CmdFocusScreen)
	ts.settle()
	assert.Equal(t, inspectorTabStack, ts.shell.activeInspectorTab)

	dir := t.TempDir()
	require.NoError(t, workspace.SaveProjectConfig(dir, workspace.ProjectConfig{Machine: workspace.MachineKernel}))
	ts.ctrl.OpenFolder(dir)
	waitUntilTrue(t, "the folder", func() bool { return ts.ctrl.Snapshot().Project.Machine != "" })
	ts.command(app.CmdFocusScreen)
	ts.settle()
	assert.Equal(t, inspectorTabScreen, ts.shell.activeInspectorTab, "a restart must not lose the tab")
}

func TestStackRowsByWordSize(t *testing.T) {
	for size, want := range map[int]string{0: "rsp+0x08", 2: "sp+0x02", 4: "esp+0x04", 8: "rsp+0x08"} {
		step := size
		if size == 0 {
			step = 8
		}
		d := debug.Snapshot{RSP: 0x1000, WordSize: size}
		for i := range 4 {
			d.Stack = append(d.Stack, debug.StackSlot{Offset: i * step, Address: 0x1000 + uint64(i*step), Value: uint64(i)})
		}
		rows := buildStackRows(&d)
		require.Len(t, rows, 4, "word size %d: no gaps and no slot left out", size)
		for i, r := range rows {
			assert.Equal(t, rowSlot, r.kind)
			assert.Equal(t, i, r.slot)
		}
		assert.Equal(t, want, strings.Fields(rows[1].text)[0])
		assert.Contains(t, app.FormatStackText(d), "["+want+"]")
	}
}
