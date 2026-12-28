package app

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/arthurdm10/ayra-ide/internal/config"
)

func TestPresetsHaveNoConflicts(t *testing.T) {
	t.Parallel()

	for _, preset := range config.KeymapPresets() {
		seen := map[string]CommandID{}
		for _, b := range Bindings(preset) {
			prev, dup := seen[b.Key]
			assert.False(t, dup, "%s: key %q bound to both %s and %s", preset, b.Key, prev, b.ID)
			seen[b.Key] = b.ID
			if b.PanelOnly {
				continue
			}
			got, err := ValidateChord(b.Key)
			assert.NoError(t, err, "%s: %s", preset, b.ID)
			assert.Equal(t, b.Key, got, "%s: %s is not in canonical form", preset, b.ID)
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
		assert.Equal(t, want, PresetKey(config.KeymapJetBrains, id), "PresetKey(jetbrains, %s)", id)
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
	got := PresetKey(config.KeymapGDB, CmdStepOver)
	assert.Equal(t, "F10", got, "PresetKey(gdb, StepOver) = %q, want the VS Code F10", got)
}

func TestResolveKeymapWithoutCustomKeysIsThePreset(t *testing.T) {
	t.Parallel()

	for _, preset := range config.KeymapPresets() {
		km := ResolveKeymap(preset, nil)
		assert.Equal(t, Bindings(preset), km.Bindings(), preset)
		assert.Empty(t, km.Warnings, preset)
	}
}

func TestResolveKeymapCustomKeyBeatsPreset(t *testing.T) {
	t.Parallel()

	km := ResolveKeymap(config.KeymapVSCode, map[string]string{string(CmdStepOver): "f5"})
	assert.Equal(t, "F5", km.KeyFor(CmdStepOver))
	assert.Empty(t, km.KeyFor(CmdDebugContinue), "Continue must lose F5")
	owner, ok := km.Owner("F5")
	assert.True(t, ok)
	assert.Equal(t, CmdStepOver, owner)
	_, ok = km.Owner("F10")
	assert.False(t, ok, "nothing owns the key Step Over left")

	assert.Equal(t, "F5", ResolveKeymap(config.KeymapVSCode, nil).KeyFor(CmdDebugContinue), "Continue gets F5 back")
}

func TestResolveKeymapEmptyChordUnbinds(t *testing.T) {
	t.Parallel()

	km := ResolveKeymap(config.KeymapVSCode, map[string]string{string(CmdRun): ""})
	assert.Empty(t, km.KeyFor(CmdRun))
	assert.Empty(t, km.Warnings)
}

func TestResolveKeymapWarnsAndKeepsPresetKeys(t *testing.T) {
	t.Parallel()

	km := ResolveKeymap(config.KeymapVSCode, map[string]string{
		string(CmdRun):      "Q",
		string(CmdStepOver): "Ctrl+J",
		string(CmdStepInto): "ctrl+j",
		"no.such":           "Ctrl+K",
		"also.missing":      "Ctrl+K",
	})
	assert.Equal(t, "Ctrl+F5", km.KeyFor(CmdRun), "an invalid chord keeps the preset key")
	assert.Equal(t, "Ctrl+J", km.KeyFor(CmdStepOver), "the first command keeps a duplicate chord")
	assert.Empty(t, km.KeyFor(CmdStepInto))
	if assert.Len(t, km.Warnings, 4) {
		assert.Contains(t, km.Warnings[0], "run.run")
		assert.Contains(t, km.Warnings[1], "debug.stepInto")
		assert.Contains(t, km.Warnings[2], "also.missing")
		assert.Contains(t, km.Warnings[3], "no.such")
	}
}

func TestKeymapOwnerIgnoresPanelLetters(t *testing.T) {
	t.Parallel()

	_, ok := ResolveKeymap(config.KeymapGDB, nil).Owner("I")
	assert.False(t, ok)
}

func TestRebind(t *testing.T) {
	t.Parallel()

	const over, into = string(CmdStepOver), string(CmdStepInto)
	tests := []struct {
		name   string
		custom map[string]string
		id     CommandID
		chord  string
		want   map[string]string
	}{
		{"new key", nil, CmdStepOver, "Ctrl+J", map[string]string{over: "Ctrl+J"}},
		{"no key", nil, CmdStepOver, "", map[string]string{over: ""}},
		{"back to the preset", map[string]string{over: "Ctrl+J"}, CmdStepOver, "F10", map[string]string{}},
		{"no key where the preset has none", map[string]string{string(CmdClearTrace): "Ctrl+J"}, CmdClearTrace, "", map[string]string{}},
		{"from another custom key", map[string]string{into: "ctrl+j"}, CmdStepOver, "Ctrl+J", map[string]string{over: "Ctrl+J"}},
		{"two unbound commands stay unbound", map[string]string{into: ""}, CmdStepOver, "", map[string]string{into: "", over: ""}},
		{"preset key held by another custom key", map[string]string{into: "F10"}, CmdStepOver, "F10", map[string]string{}},
	}
	for _, tt := range tests {
		before := maps.Clone(tt.custom)
		assert.Equal(t, tt.want, Rebind(tt.custom, config.KeymapVSCode, tt.id, tt.chord), tt.name)
		assert.Equal(t, before, tt.custom, "%s: input changed", tt.name)
	}
}

func TestZoomInExtraChord(t *testing.T) {
	t.Parallel()

	const extra = "Ctrl+Shift++"
	zoomIn, palette := string(CmdZoomIn), string(CmdPalette)
	for _, preset := range config.KeymapPresets() {
		tests := []struct {
			name   string
			custom map[string]string
			key    string    // of zoom in
			owner  CommandID // of extra; "" for none
		}{
			{"preset", nil, "Ctrl+=", CmdZoomIn},
			{"own preset key written out", map[string]string{zoomIn: "Ctrl+="}, "Ctrl+=", CmdZoomIn},
			{"another command takes it", map[string]string{palette: extra}, "Ctrl+=", CmdPalette},
			{"zoom in rebound", map[string]string{zoomIn: "Ctrl+J"}, "Ctrl+J", ""},
			{"zoom in bound to it alone", map[string]string{zoomIn: extra}, extra, CmdZoomIn},
			{"zoom in unbound", map[string]string{zoomIn: ""}, "", ""},
			{"preset key taken", map[string]string{palette: "Ctrl+="}, "", ""},
		}
		for _, tt := range tests {
			km := ResolveKeymap(preset, tt.custom)
			assert.Empty(t, km.Warnings, "%s/%s", preset, tt.name)
			assert.Equal(t, tt.key, km.KeyFor(CmdZoomIn), "%s/%s", preset, tt.name)
			owner, _ := km.Owner(extra)
			assert.Equal(t, tt.owner, owner, "%s/%s", preset, tt.name)
		}
	}
}
