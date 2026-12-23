package panels

import (
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/config"

	"gioui.org/io/event"
	"gioui.org/io/key"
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
			if !ts.focused(tag) {
				t.Fatalf("%s/%s: focus did not move", preset, name)
			}
			for _, b := range app.Bindings(preset) {
				if b.PanelOnly {
					continue
				}
				keyName, mods, err := parseKey(b.Key)
				if err != nil {
					t.Fatal(err)
				}
				got = got[:0]
				ts.press(keyName, mods)
				if len(got) != 1 || got[0] != b.ID {
					t.Errorf("%s/%s: %s routed %v, want [%s]", preset, name, b.Key, got, b.ID)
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
	if got := ts.dbg.nexts.Load(); got != 1 {
		t.Fatalf("F10 under jetbrains stepped over (nexts=%d), want it unbound", got)
	}
	ts.press(key.NameF8, 0)
	waitUntilTrue(t, "F8 step over under jetbrains", func() bool { ts.frame(); return ts.dbg.nexts.Load() == 2 })

	if got, want := s.keyLabel("Step Over", app.CmdStepOver), "Step Over (F8)"; got != want {
		t.Errorf("keyLabel = %q, want %q", got, want)
	}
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
	if got := ts.dbg.stepOuts.Load(); got != 0 {
		t.Errorf("F stepOuts = %d, want 0 while Step Out is disabled", got)
	}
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
		if !ts.focused(tag) {
			t.Fatalf("%s: focus did not move", name)
		}
		for _, k := range []key.Name{"I", "O", "C", "F"} {
			ts.press(k, 0)
		}
		ts.frame()
		if after := counters(); after != before {
			t.Errorf("%s: letters dispatched debugger commands: %v -> %v", name, before, after)
		}
	}
}

func TestSettingsCyclesKeymapPreset(t *testing.T) {
	ts := presetShell(t, config.KeymapVSCode)
	ts.shell.SetSettingsOpen(true)
	ts.frame()

	for _, want := range []string{config.KeymapJetBrains, config.KeymapGDB, config.KeymapVSCode} {
		ts.shell.settings.btnNextKeymap.Click()
		ts.frame()
		if got := ts.ctrl.Snapshot().Config.KeymapPreset; got != want {
			t.Fatalf("preset after next = %q, want %q", got, want)
		}
	}
	ts.shell.settings.btnPrevKeymap.Click()
	ts.frame()
	if got := ts.ctrl.Snapshot().Config.KeymapPreset; got != config.KeymapGDB {
		t.Errorf("preset after prev = %q, want gdb", got)
	}
}

func TestCtrlEnterRunsThroughLineWithoutEditing(t *testing.T) {
	ts := presetShell(t, config.KeymapVSCode)
	s := ts.shell
	before := s.editor.Text()
	ts.focus(s.editor)
	if !ts.focused(s.editor) {
		t.Fatal("editor did not gain focus")
	}

	ts.press(key.NameReturn, key.ModCtrl)
	waitUntilTrue(t, "debug session started", func() bool {
		ts.frame()
		return ts.dbg.starts.Load() == 1
	})
	if got := s.editor.Text(); got != before {
		t.Fatalf("editor text changed after Ctrl+Enter:\ngot:\n%s\nwant:\n%s", got, before)
	}
}
