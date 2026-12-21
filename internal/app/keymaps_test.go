package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"asm-ide/internal/config"
)

// reservedChords are keys another widget owns: focus traversal and completion,
// the editing chords gvcode and Gio's widget.Editor filter, bare navigation
// keys, and the Linux VT switch chords.
func reservedChords() map[string]bool {
	r := map[string]bool{}
	for _, k := range []string{
		"Tab", "Shift+Tab", "Ctrl+Space",
		"Ctrl+A", "Ctrl+C", "Ctrl+V", "Ctrl+X", "Ctrl+Z", "Ctrl+Shift+Z", "Ctrl+Y",
		"←", "→", "↑", "↓", "⇱", "⇲", "⇞", "⇟",
	} {
		r[k] = true
	}
	for i := 1; i <= 12; i++ {
		r[fmt.Sprintf("Ctrl+Alt+F%d", i)] = true
	}
	return r
}

func TestPresetsHaveNoConflicts(t *testing.T) {
	t.Parallel()

	reserved := reservedChords()
	for _, preset := range config.KeymapPresets() {
		seen := map[string]CommandID{}
		for _, b := range Bindings(preset) {
			if prev, dup := seen[b.Key]; dup {
				t.Errorf("%s: key %q bound to both %s and %s", preset, b.Key, prev, b.ID)
			}
			seen[b.Key] = b.ID
			if reserved[b.Key] {
				t.Errorf("%s: %s uses reserved chord %q", preset, b.ID, b.Key)
			}
			if !strings.Contains(b.Key, "+") && len([]rune(b.Key)) == 1 && !b.PanelOnly {
				t.Errorf("%s: %s binds bare key %q outside a panel", preset, b.ID, b.Key)
			}
		}
	}
}

func TestJetBrainsPresetKeys(t *testing.T) {
	t.Parallel()

	for id, want := range map[CommandID]string{
		CmdStepOver:         "F8",
		CmdStepInto:         "F7",
		CmdToggleBreakpoint: "Ctrl+F8",
		CmdFileSave:         "Ctrl+S", // inherited from VS Code
		CmdDebugContinue:    "F9",
	} {
		if got := KeyFor(config.KeymapJetBrains, id); got != want {
			t.Errorf("KeyFor(jetbrains, %s) = %q, want %q", id, got, want)
		}
	}
}

func TestUnknownPresetFallsBackToVSCode(t *testing.T) {
	t.Parallel()

	if !slices.Equal(Bindings("emacs"), Bindings(config.KeymapVSCode)) {
		t.Error(`Bindings("emacs") differs from Bindings("vscode")`)
	}
}

func TestGDBPresetAddsPanelLetters(t *testing.T) {
	t.Parallel()

	extra := 0
	for _, b := range Bindings(config.KeymapGDB) {
		if b.PanelOnly {
			extra++
		}
	}
	if extra != 4 {
		t.Errorf("gdb panel-only bindings = %d, want 4", extra)
	}
	if got := KeyFor(config.KeymapGDB, CmdStepOver); got != "F10" {
		t.Errorf("KeyFor(gdb, StepOver) = %q, want the VS Code F10", got)
	}
}
