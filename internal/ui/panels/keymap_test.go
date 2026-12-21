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
