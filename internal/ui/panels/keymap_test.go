package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEveryPresetKeyParses(t *testing.T) {
	for _, preset := range config.KeymapPresets() {
		for _, b := range app.Bindings(preset) {
			_, _, err := parseKey(b.Key)
			assert.NoError(t, err, "%s %s", preset, b.ID)
		}
	}
}

func TestParseKey(t *testing.T) {
	tests := []struct {
		in      string
		name    key.Name
		mods    key.Modifiers
		wantErr bool
	}{
		{"Ctrl+Shift+F5", "F5", key.ModCtrl | key.ModShift, false},
		{"F9", "F9", 0, false},
		{"Ctrl+,", ",", key.ModCtrl, false},
		{"Ctrl+`", "`", key.ModCtrl, false},
		{"Ctrl+Alt+S", "S", key.ModCtrl | key.ModAlt, false},
		{"Ctrl+Enter", key.NameReturn, key.ModCtrl, false},
		{"Ctrl+", "", 0, true},
		{"Hyper+F1", "", 0, true},
		{"", "", 0, true},
	}
	for _, tt := range tests {
		name, mods, err := parseKey(tt.in)
		assert.Equal(t, tt.wantErr, err != nil, "parseKey(%q) = (%q, %v, %v), want (%q, %v, err=%v)", tt.in, name, mods, err, tt.name, tt.mods, tt.wantErr)
		assert.Equal(t, tt.name, name, "parseKey(%q) = (%q, %v, %v), want (%q, %v, err=%v)", tt.in, name, mods, err, tt.name, tt.mods, tt.wantErr)
		assert.Equal(t, tt.mods, mods, "parseKey(%q) = (%q, %v, %v), want (%q, %v, err=%v)", tt.in, name, mods, err, tt.name, tt.mods, tt.wantErr)
	}
}

func TestCommandKeymapAliasesEnterToReturn(t *testing.T) {
	for _, preset := range config.KeymapPresets() {
		byKey, filters, promptFilters := commandKeymap(app.ResolveKeymap(preset, nil), nil)
		for _, k := range []key.Name{key.NameReturn, key.NameEnter} {
			assert.Equal(t, app.CmdRunThroughLine, byKey[shortcut{k, key.ModCtrl}], "%s: byKey[%q+Ctrl]", preset, k)
			hasFilter := false
			for _, f := range filters {
				if kf, ok := f.(key.Filter); ok && kf.Name == k && kf.Required == key.ModCtrl {
					hasFilter = true
					break
				}
			}
			assert.True(t, hasFilter, "%s: filters missing %q+Ctrl", preset, k)
			hasPrompt := false
			for _, f := range promptFilters {
				if kf, ok := f.(key.Filter); ok && kf.Name == k && kf.Required == key.ModCtrl {
					hasPrompt = true
					break
				}
			}
			assert.True(t, hasPrompt, "%s: promptFilters missing %q+Ctrl", preset, k)
		}
	}
}

func TestChordOfInvertsParseKey(t *testing.T) {
	for _, chord := range []string{
		"Ctrl+Shift+F5", "Shift+Alt+F", "Ctrl++", "Ctrl+Enter", "Ctrl+Tab", "Alt+Space", "Alt+Left", "Alt+Right",
		"Alt+Up", "Alt+Down", "Alt+Home", "Alt+End", "Ctrl+PageUp", "Ctrl+PageDown", "Alt+Backspace", "Ctrl+Alt+Delete",
	} {
		canon, err := app.ValidateChord(chord)
		require.NoError(t, err)
		name, mods, err := parseKey(canon)
		require.NoError(t, err)
		assert.Equal(t, chord, chordOf(name, mods))
	}
	assert.Equal(t, "Ctrl+Enter", chordOf(key.NameEnter, key.ModCtrl), "keypad Enter")
}
