package panels

import (
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/config"

	"gioui.org/io/key"
)

func TestEveryPresetKeyParses(t *testing.T) {
	for _, preset := range config.KeymapPresets() {
		for _, b := range app.Bindings(preset) {
			if _, _, err := parseKey(b.Key); err != nil {
				t.Errorf("%s %s: %v", preset, b.ID, err)
			}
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
		if (err != nil) != tt.wantErr || name != tt.name || mods != tt.mods {
			t.Errorf("parseKey(%q) = (%q, %v, %v), want (%q, %v, err=%v)", tt.in, name, mods, err, tt.name, tt.mods, tt.wantErr)
		}
	}
}

func TestCommandKeymapAliasesEnterToReturn(t *testing.T) {
	for _, preset := range config.KeymapPresets() {
		byKey, filters, promptFilters := commandKeymap(preset, nil)
		for _, k := range []key.Name{key.NameReturn, key.NameEnter} {
			if got := byKey[shortcut{k, key.ModCtrl}]; got != app.CmdRunThroughLine {
				t.Errorf("%s: byKey[%q+Ctrl] = %q, want %q", preset, k, got, app.CmdRunThroughLine)
			}
			hasFilter := false
			for _, f := range filters {
				if kf, ok := f.(key.Filter); ok && kf.Name == k && kf.Required == key.ModCtrl {
					hasFilter = true
					break
				}
			}
			if !hasFilter {
				t.Errorf("%s: filters missing %q+Ctrl", preset, k)
			}
			hasPrompt := false
			for _, f := range promptFilters {
				if kf, ok := f.(key.Filter); ok && kf.Name == k && kf.Required == key.ModCtrl {
					hasPrompt = true
					break
				}
			}
			if !hasPrompt {
				t.Errorf("%s: promptFilters missing %q+Ctrl", preset, k)
			}
		}
	}
}
