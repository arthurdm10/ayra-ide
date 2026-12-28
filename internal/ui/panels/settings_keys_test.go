package panels

import (
	"image"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/io/key"
)

// chord presses and releases a key with modifiers, as recording needs.
func (ts *testShell) chord(name key.Name, mods key.Modifiers) {
	ts.router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	ts.frame()
	ts.router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Release})
	ts.frame()
	ts.frame()
}

func (ts *testShell) customKeys() map[string]string {
	return ts.ctrl.Snapshot().Config.Keybindings
}

// recordFor finds id with the search field and clicks its key.
func recordFor(ts *testShell, id app.CommandID) {
	ts.t.Helper()
	k := &ts.shell.settings.keys
	k.search.SetText(string(id))
	ts.frame()
	ts.frame()
	label := ts.shell.keymap.KeyFor(id)
	if label == "" {
		label = "—"
	}
	ts.clickLabel(label, 0)
	ts.frame()
	require.Equal(ts.t, id, k.recording, "clicking the key did not start recording")
}

func TestSettingsTabs(t *testing.T) {
	marks := map[string]string{"Appearance": "Reduce Motion (steady caret)", "Colors": "Palette Token", "Fonts": "PER-SECTION TYPOGRAPHY", "Keybindings": "Keymap Preset"}
	for _, scale := range []float32{1, 1.5, 2.5} {
		ts, m := openSettingsTab(t, tabAppearance, func(c *config.Config) { c.Accessibility.UIScale = scale })
		for i, name := range settingsTabs {
			b := ts.lastBounds(name)
			assert.True(t, b.In(image.Rect(0, 0, ts.w, ts.h)), "scale %v: %s at %v is outside the window", scale, name, b)
			ts.clickAt(center(b))
			require.Equal(t, settingsTab(i), m.tab)
			shown := labels(&ts.router)
			for tab, mark := range marks {
				if tab == name {
					assert.Contains(t, shown, mark, "scale %v", scale)
				} else {
					assert.NotContains(t, shown, mark, "scale %v: %s shows a row of %s", scale, name, tab)
				}
			}
		}
	}
}

func TestSettingsTabByKeyboard(t *testing.T) {
	ts, m := openSettings(t)
	m.theme.Open()
	ts.frame()
	ts.frame()
	require.True(t, m.theme.IsOpen())
	ts.focus(&m.tabBtns[tabFonts])
	ts.tap(key.NameReturn)
	assert.Equal(t, tabFonts, m.tab)
	assert.False(t, m.theme.IsOpen(), "the list of the page that was left is still open")
}

func TestRecordKey(t *testing.T) {
	ts, m := openSettingsTab(t, tabKeybindings, nil)
	recordFor(ts, app.CmdStepOver)
	ts.chord("J", key.ModCtrl)
	assert.Empty(t, m.keys.recording)
	assert.Equal(t, map[string]string{"debug.stepOver": "Ctrl+J"}, ts.customKeys())
	saved, _, err := config.Load(ts.cfgPath)
	require.NoError(t, err)
	assert.Equal(t, "Ctrl+J", saved.Keybindings["debug.stepOver"])

	ts.clickLabel("Reset", 0)
	assert.Empty(t, ts.customKeys(), "Reset leaves the preset key")

	recordFor(ts, app.CmdStepOver)
	ts.chord("J", key.ModCtrl)
	ts.shell.SetSettingsOpen(false)
	ts.frame()
	var got []app.CommandID
	ts.shell.dispatchHook = func(id app.CommandID) { got = append(got, id) }
	ts.press("J", key.ModCtrl)
	assert.Equal(t, []app.CommandID{app.CmdStepOver}, got)
}

func TestRecordingSwallowsShortcuts(t *testing.T) {
	ts, m := openSettingsTab(t, tabKeybindings, nil)
	var got []app.CommandID
	ts.shell.dispatchHook = func(id app.CommandID) { got = append(got, id) }
	recordFor(ts, app.CmdStepOver)
	for range 3 { // key repeat
		ts.press(",", key.ModCtrl)
	}
	ts.chord(",", key.ModCtrl)
	assert.Empty(t, got, "a command ran while recording")
	assert.True(t, m.Open())
	assert.Equal(t, app.CmdSettingsToggle, m.keys.conflict.owner)

	ts.press(key.NameEscape, 0)
	assert.Empty(t, m.keys.conflict.id, "Escape closes the question first")
	assert.True(t, m.Open())
	ts.frame()
	assert.True(t, ts.focused(&m.keys.rows[app.CmdStepOver].change), "focus returns to the row")
	assert.Empty(t, ts.customKeys())
}

func TestRecordingEscapeAndBackspace(t *testing.T) {
	ts, m := openSettingsTab(t, tabKeybindings, nil)
	recordFor(ts, app.CmdStepOver)
	ts.press(key.NameEscape, 0)
	ts.chord(key.NameEscape, 0)
	assert.Empty(t, m.keys.recording)
	assert.True(t, m.Open(), "Escape closed Settings")
	assert.Empty(t, ts.customKeys())

	recordFor(ts, app.CmdStepOver)
	ts.chord(key.NameDeleteBackward, 0)
	assert.Equal(t, map[string]string{"debug.stepOver": ""}, ts.customKeys())
	assert.Empty(t, ts.shell.keymap.KeyFor(app.CmdStepOver))
}

func TestRecordingRefusesChords(t *testing.T) {
	ts, m := openSettingsTab(t, tabKeybindings, nil)
	recordFor(ts, app.CmdStepOver)
	for _, c := range []struct {
		name key.Name
		mods key.Modifiers
	}{{"C", key.ModCtrl}, {"J", 0}, {key.NameTab, 0}, {"J", key.ModSuper | key.ModCtrl}, {key.NameLeftArrow, key.ModCtrl}} {
		ts.chord(c.name, c.mods)
		assert.Equal(t, app.CmdStepOver, m.keys.recording, "%s: recording ended", c.name)
		assert.NotEmpty(t, m.keys.keyErr, "%s: no reason shown", c.name)
		assert.Contains(t, labels(&ts.router), m.keys.keyErr)
	}
	// Modifiers alone, and Shift let go before the key.
	ts.router.Queue(
		key.Event{Name: key.NameCtrl, State: key.Press},
		key.Event{Name: "*", Modifiers: key.ModCtrl | key.ModShift, State: key.Press},
		key.Event{Name: key.NameShift, Modifiers: key.ModCtrl, State: key.Release},
		key.Event{Name: "=", Modifiers: key.ModCtrl, State: key.Release},
	)
	ts.frame()
	assert.Equal(t, map[string]string{"debug.stepOver": "Ctrl+Shift+*"}, ts.customKeys())
}

func TestKeyConflict(t *testing.T) {
	ts, m := openSettingsTab(t, tabKeybindings, nil)
	recordFor(ts, app.CmdStepOver)
	ts.chord("F5", 0)
	require.Equal(t, keyConflict{app.CmdStepOver, app.CmdDebugContinue, "F5"}, m.keys.conflict)
	ts.clickLabel("Cancel", 0)
	assert.Empty(t, ts.customKeys(), "Cancel changed a key")

	// The rest needs no mouse: Enter records, Enter confirms.
	require.True(t, ts.focused(&m.keys.rows[app.CmdStepOver].change))
	ts.tap(key.NameReturn)
	ts.frame()
	require.Equal(t, app.CmdStepOver, m.keys.recording)
	ts.chord("F5", 0)
	require.True(t, ts.focused(&m.keys.btnReplace), "Replace has no focus")
	ts.tap(key.NameReturn)
	assert.Equal(t, map[string]string{"debug.stepOver": "F5"}, ts.customKeys())
	assert.Empty(t, ts.shell.keymap.KeyFor(app.CmdDebugContinue))

	// Continue shows no key; its Reset asks before taking F5 back.
	m.keys.search.SetText(string(app.CmdDebugContinue))
	ts.frame()
	ts.frame()
	ts.clickLabel("Reset", 0)
	require.Equal(t, app.CmdStepOver, m.keys.conflict.owner)
	ts.clickLabel("Replace", 0)
	assert.Empty(t, ts.customKeys())
	assert.Equal(t, "F5", ts.shell.keymap.KeyFor(app.CmdDebugContinue))
	assert.Equal(t, "F10", ts.shell.keymap.KeyFor(app.CmdStepOver))
}

func TestKeyConflictWithSecondChord(t *testing.T) {
	ts, m := openSettingsTab(t, tabKeybindings, nil)
	recordFor(ts, app.CmdStepOver)
	ts.chord("+", key.ModCtrl|key.ModShift)
	require.Equal(t, keyConflict{app.CmdStepOver, app.CmdZoomIn, "Ctrl+Shift++"}, m.keys.conflict)
	ts.clickLabel("Replace", 0)
	assert.Equal(t, map[string]string{"debug.stepOver": "Ctrl+Shift++"}, ts.customKeys())
	assert.Equal(t, "Ctrl+=", ts.shell.keymap.KeyFor(app.CmdZoomIn))
}

func TestRecordingEndsWhenFocusMoves(t *testing.T) {
	ts, m := openSettingsTab(t, tabKeybindings, nil)
	recordFor(ts, app.CmdStepOver)
	ts.focus(&m.keys.search)
	ts.frame()
	assert.Empty(t, m.keys.recording)
}

func TestKeySearchAndWarnings(t *testing.T) {
	ts, m := openSettingsTab(t, tabKeybindings, func(c *config.Config) {
		c.Keybindings = map[string]string{"run.run": "Q", "debug.stepInto": "Ctrl+J"}
	})
	m.keys.search.SetText("step into (si)")
	ts.frame()
	ts.frame()
	shown := labels(&ts.router)
	assert.Contains(t, shown, "Ctrl+J")
	assert.NotContains(t, shown, "Zoom In")
	assert.Contains(t, shown, "config.json: "+m.keymap.Warnings[0])

	m.btnResetDefaults.Click()
	ts.frame()
	assert.Empty(t, ts.customKeys(), "Reset Defaults keeps custom keys")
	assert.Equal(t, "F11", ts.shell.keymap.KeyFor(app.CmdStepInto))
}
