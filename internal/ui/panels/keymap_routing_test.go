package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startDebugSession starts a stub debug session and waits until it stops.
func (ts *testShell) startDebugSession() {
	ts.t.Helper()
	ts.ctrl.StartDebug(ts.shell.editor.Text())
	waitUntilTrue(ts.t, "debug session stopped", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().DebugState == app.DebugStopped
	})
}

func presetShell(t *testing.T, preset string) *testShell {
	return newTestShell(t, func(c *config.Config) { c.KeymapPreset = preset })
}

// TestEveryBindingRoutesFromEveryFocusTarget presses every global chord of
// every preset with each kind of widget focused and checks the shortcut
// reaches the dispatcher, so no focused widget swallows a command key.
func TestEveryBindingRoutesFromEveryFocusTarget(t *testing.T) {
	for _, preset := range config.KeymapPresets() {
		ts := presetShell(t, preset)
		s := ts.shell
		s.activeInspectorTab = inspectorTabMemory
		ts.startDebugSession()

		var got []app.CommandID
		s.dispatchHook = func(id app.CommandID) { got = append(got, id) }

		targets := map[string]event.Tag{
			"editor":       s.editor,
			"memInput":     &s.memInput,
			"programInput": &s.consoleInput,
			"registers":    &s.regFocus,
		}
		for name, tag := range targets {
			ts.focus(tag)
			require.True(t, ts.focused(tag), "%s/%s: focus did not move", preset, name)
			for _, b := range app.Bindings(preset) {
				if b.PanelOnly {
					continue
				}
				keyName, mods, err := parseKey(b.Key)
				require.NoError(t, err)
				got = got[:0]
				ts.press(keyName, mods)
				if assert.Len(t, got, 1, "%s/%s: %s routed", preset, name, b.Key) {
					assert.Equal(t, b.ID, got[0], "%s/%s: %s routed", preset, name, b.Key)
				}
				// Keep the focus target: a chord must not have moved it away.
				if !ts.focused(tag) {
					ts.focus(tag)
				}
			}
		}
	}
}

func TestPresetSwitchRebindsAtRuntime(t *testing.T) {
	ts := presetShell(t, config.KeymapVSCode)
	s := ts.shell
	ts.startDebugSession()
	ts.focus(s.editor)

	ts.press(key.NameF10, 0)
	waitUntilTrue(t, "F10 step over under vscode", func() bool { ts.frame(); return ts.dbg.nexts.Load() == 1 })

	ts.ctrl.UpdateConfig(func(c *config.Config) { c.KeymapPreset = config.KeymapJetBrains })
	ts.frame()
	waitUntilTrue(t, "stopped", func() bool { ts.frame(); return ts.ctrl.Snapshot().DebugState == app.DebugStopped })
	ts.press(key.NameF10, 0)
	ts.frame()
	got := ts.dbg.nexts.Load()
	require.Equal(t, int32(1), got, "F10 under jetbrains stepped over (nexts=%d), want it unbound", got)
	ts.press(key.NameF8, 0)
	waitUntilTrue(t, "F8 step over under jetbrains", func() bool { ts.frame(); return ts.dbg.nexts.Load() == 2 })

	assert.Equal(t, "Step Over (F8)", s.keyLabel("Step Over", app.CmdStepOver), "keyLabel")
}

func TestGDBSingleKeysOnlyInPanels(t *testing.T) {
	ts := presetShell(t, config.KeymapGDB)
	s := ts.shell
	s.activeInspectorTab = inspectorTabMemory
	ts.startDebugSession()

	ts.focus(&s.regFocus)
	ts.press("I", 0)
	waitUntilTrue(t, "I steps into", func() bool { ts.frame(); return ts.dbg.steps.Load() == 1 })
	waitUntilTrue(t, "stopped", func() bool { ts.frame(); return ts.ctrl.Snapshot().DebugState == app.DebugStopped })
	ts.press("O", 0)
	waitUntilTrue(t, "O steps over", func() bool { ts.frame(); return ts.dbg.nexts.Load() == 1 })
	waitUntilTrue(t, "stopped", func() bool { ts.frame(); return ts.ctrl.Snapshot().DebugState == app.DebugStopped })
	ts.press("F", 0) // no caller frame: the disabled reason is logged, StepOut is not called
	ts.frame()
	got := ts.dbg.stepOuts.Load()
	assert.Zero(t, got, "F stepOuts = %d, want 0 while Step Out is disabled", got)
	ts.press("C", 0)
	waitUntilTrue(t, "C continues", func() bool { ts.frame(); return ts.dbg.continues.Load() == 1 })

	// Restart the session; typing into a text field must dispatch nothing.
	ts.ctrl.StopDebug()
	waitUntilTrue(t, "idle", func() bool { ts.frame(); return ts.ctrl.Snapshot().DebugState == app.DebugIdle })
	ts.startDebugSession()
	ts.focus(s.editor)
	ts.press("F", key.ModCtrl)
	ts.frame()
	counters := func() [4]int32 {
		return [4]int32{ts.dbg.steps.Load(), ts.dbg.nexts.Load(), ts.dbg.continues.Load(), ts.dbg.stepOuts.Load()}
	}
	before := counters()
	for name, tag := range map[string]event.Tag{
		"editor":       s.editor,
		"memInput":     &s.memInput,
		"programInput": &s.consoleInput,
		"findInput":    &s.findBar.findInput,
	} {
		ts.focus(tag)
		require.True(t, ts.focused(tag), "%s: focus did not move", name)
		for _, k := range []key.Name{"I", "O", "C", "F"} {
			ts.press(k, 0)
		}
		ts.frame()
		after := counters()
		assert.Equal(t, before, after, "%s: letters dispatched debugger commands: %v -> %v", name, before, after)
	}
}

func TestSettingsSelectsKeymapPreset(t *testing.T) {
	ts, _ := openSettingsTab(t, tabKeybindings, nil)

	cur := config.KeymapVSCode
	for _, want := range []string{config.KeymapJetBrains, config.KeymapGDB, config.KeymapVSCode} {
		ts.clickLabel(config.KeymapPresetName(cur), 0)
		ts.clickAt(center(ts.lastBounds(config.KeymapPresetName(want))))
		require.Equal(t, want, ts.ctrl.Snapshot().Config.KeymapPreset, "preset after choosing")
		cur = want
	}
}

func TestCtrlEnterRunsThroughLineWithoutEditing(t *testing.T) {
	ts := presetShell(t, config.KeymapVSCode)
	s := ts.shell
	before := s.editor.Text()
	ts.focus(s.editor)
	require.True(t, ts.focused(s.editor), "editor did not gain focus")

	ts.press(key.NameReturn, key.ModCtrl)
	waitUntilTrue(t, "debug session started", func() bool {
		ts.frame()
		return ts.dbg.starts.Load() == 1
	})
	require.Equal(t, before, s.editor.Text(), "editor text changed after Ctrl+Enter")
}

func TestCustomKeyAppliesAtRuntime(t *testing.T) {
	ts := presetShell(t, config.KeymapVSCode)
	s := ts.shell
	var got []app.CommandID
	s.dispatchHook = func(id app.CommandID) { got = append(got, id) }
	ts.focus(s.editor)

	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Keybindings = map[string]string{string(app.CmdStepOver): "Ctrl+J"} })
	ts.frame()
	ts.press("J", key.ModCtrl)
	ts.press(key.NameF10, 0)
	assert.Equal(t, []app.CommandID{app.CmdStepOver}, got, "Ctrl+J runs Step Over and F10 nothing")
	assert.Equal(t, "Step Over (Ctrl+J)", s.keyLabel("Step Over", app.CmdStepOver))

	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Keybindings = nil })
	ts.frame()
	got = nil
	ts.press(key.NameF10, 0)
	assert.Equal(t, []app.CommandID{app.CmdStepOver}, got, "F10 is back")
}

func TestExplorerPromptKeepsItsKeysFromCustomBindings(t *testing.T) {
	ts := newTestShell(t, func(c *config.Config) {
		c.Keybindings = map[string]string{string(app.CmdRun): "Ctrl+W", string(app.CmdPalette): "Ctrl+J"}
	})
	var got []app.CommandID
	ts.shell.dispatchHook = func(id app.CommandID) { got = append(got, id) }
	ts.shell.explorer.OpenNewFilePrompt()
	ts.frame()
	ts.frame()
	ts.press("W", key.ModCtrl)
	assert.Empty(t, got, "Ctrl+W belongs to the prompt")
	ts.press("J", key.ModCtrl)
	assert.Equal(t, []app.CommandID{app.CmdPalette}, got)
}
