package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/arthurdm10/ayra-ide/internal/config"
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
			prev, dup := seen[b.Key]
			assert.False(t, dup, "%s: key %q bound to both %s and %s", preset, b.Key, prev, b.ID)
			seen[b.Key] = b.ID
			assert.False(t, reserved[b.Key], "%s: %s uses reserved chord %q", preset, b.ID, b.Key)
			assert.False(t, !strings.Contains(b.Key, "+") && len([]rune(b.Key)) == 1 && !b.PanelOnly, "%s: %s binds bare key %q outside a panel", preset, b.ID, b.Key)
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
		assert.Equal(t, want, KeyFor(config.KeymapJetBrains, id), "KeyFor(jetbrains, %s)", id)
	}
}

func TestUnknownPresetFallsBackToVSCode(t *testing.T) {
	t.Parallel()

	assert.True(t, slices.Equal(Bindings("emacs"), Bindings(config.KeymapVSCode)), `Bindings("emacs") differs from Bindings("vscode")`)
}

func TestGDBPresetAddsPanelLetters(t *testing.T) {
	t.Parallel()

	extra := 0
	for _, b := range Bindings(config.KeymapGDB) {
		if b.PanelOnly {
			extra++
		}
	}
	assert.Equal(t, 4, extra, "gdb panel-only bindings")
	got := KeyFor(config.KeymapGDB, CmdStepOver)
	assert.Equal(t, "F10", got, "KeyFor(gdb, StepOver) = %q, want the VS Code F10", got)
}
