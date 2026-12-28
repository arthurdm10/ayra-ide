package config

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultConfigAndNormalization(t *testing.T) {
	def := DefaultConfig()
	require.Equal(t, 1, def.Version, "DefaultConfig().Version")
	require.Equal(t, "tokyo-night", def.Theme, "DefaultConfig().Theme")
	require.Equal(t, "gas", def.Toolchain.DefaultAssembler, "DefaultConfig().Toolchain.DefaultAssembler")
	require.Equal(t, 5, def.Toolchain.RunTimeoutSec, "DefaultConfig().Toolchain.RunTimeoutSec")
	require.Equal(t, 4, def.Editor.TabWidth, "DefaultConfig().Editor = %+v, want TabWidth=4 SoftTabs=true", def.Editor)
	require.True(t, def.Editor.SoftTabs, "DefaultConfig().Editor = %+v, want TabWidth=4 SoftTabs=true", def.Editor)

	sections := AllFontSections()
	wantSections := []FontSection{
		SectionMenu,
		SectionWorkspace,
		SectionEditor,
		SectionRegisters,
		SectionStack,
		SectionMemory,
		SectionConsole,
		SectionExplain,
	}
	require.True(t, slices.Equal(sections, wantSections), "AllFontSections() = %v, want %v", sections, wantSections)

	for _, sec := range sections {
		fc := def.FontFor(sec)
		assert.NotEmpty(t, fc.Family, "section %q has empty default font family", sec)
		assert.GreaterOrEqual(t, fc.Size, float32(8.0), "section %q default size = %v, want >= 8.0", sec, fc.Size)
		assert.GreaterOrEqual(t, fc.LineHeight, float32(1.0), "section %q default line_height = %v, want >= 1.0", sec, fc.LineHeight)
		assert.NotEmpty(t, sec.Label(), "section %q has empty label", sec)
		wantMono := sec != SectionMenu && sec != SectionWorkspace
		assert.Equal(t, wantMono, sec.IsMonospaceDefault(), "section %q IsMonospaceDefault()", sec)
	}

	// Verify zero/negative UIScale resets to 1.0 and zero/negative FocusRingWidthDp becomes 1.0.
	zeroCfg := def.Clone()
	zeroCfg.Theme = "   "
	zeroCfg.Version = 0
	zeroCfg.Accessibility.UIScale = 0
	zeroCfg.Accessibility.FocusRingWidthDp = 0
	zeroCfg.Toolchain.DefaultAssembler = "unknown"
	zeroCfg.Toolchain.RunTimeoutSec = 0
	zeroCfg.Editor.TabWidth = 0
	normZero := Normalize(zeroCfg)
	assert.Equal(t, 1, normZero.Version, "Normalize zero Version")
	assert.Equal(t, "tokyo-night", normZero.Theme, "Normalize blank Theme")
	assert.Equal(t, float32(1.0), normZero.Accessibility.UIScale, "Normalize UIScale(0)")
	assert.Equal(t, float32(1.0), normZero.Accessibility.FocusRingWidthDp, "Normalize FocusRingWidthDp(0)")
	assert.Equal(t, "gas", normZero.Toolchain.DefaultAssembler, "Normalize DefaultAssembler(unknown)")
	assert.Equal(t, 0, normZero.Toolchain.RunTimeoutSec, "Normalize RunTimeoutSec(0) = %d, want 0 (no limit)", normZero.Toolchain.RunTimeoutSec)
	negTimeout := def.Clone()
	negTimeout.Toolchain.RunTimeoutSec = -1
	assert.Equal(t, 0, Normalize(negTimeout).Toolchain.RunTimeoutSec, "Normalize RunTimeoutSec(-1)")
	assert.Equal(t, 1, normZero.Editor.TabWidth, "Normalize TabWidth(0)")

	// Verify negative UIScale/FocusRingWidthDp and low positive UIScale clamping.
	negCfg := def.Clone()
	negCfg.Accessibility.UIScale = -2.0
	negCfg.Accessibility.FocusRingWidthDp = -3.0
	normNeg := Normalize(negCfg)
	assert.Equal(t, float32(1.0), normNeg.Accessibility.UIScale, "Normalize UIScale(-2.0)")
	assert.Equal(t, float32(1.0), normNeg.Accessibility.FocusRingWidthDp, "Normalize FocusRingWidthDp(-3.0)")

	lowCfg := def.Clone()
	lowCfg.Accessibility.UIScale = 0.25
	normLow := Normalize(lowCfg)
	assert.Equal(t, float32(0.75), normLow.Accessibility.UIScale, "Normalize UIScale(0.25)")

	// Verify upper/lower clamping on fonts, scale, focus ring, timeout, tab width, and EffectiveFontSize.
	clamped := def.Clone()
	clamped.Accessibility.UIScale = 5.0
	clamped.Accessibility.FocusRingWidthDp = 9.0
	clamped.Toolchain.RunTimeoutSec = 999
	clamped.Editor.TabWidth = 32
	clamped.SetFont(SectionEditor, FontConfig{Family: "", Size: 2.0, LineHeight: 0.5})
	clamped.SetFont(SectionMenu, FontConfig{Family: "  ", Size: 99.0, LineHeight: 5.0})

	norm := Normalize(clamped)
	assert.Equal(t, float32(2.5), norm.Accessibility.UIScale, "Normalize UIScale(5.0)")
	assert.Equal(t, float32(4.0), norm.Accessibility.FocusRingWidthDp, "Normalize FocusRingWidthDp(9.0)")
	assert.Equal(t, 120, norm.Toolchain.RunTimeoutSec, "Normalize RunTimeoutSec(999)")
	assert.Equal(t, 16, norm.Editor.TabWidth, "Normalize TabWidth(32)")

	edFont := norm.FontFor(SectionEditor)
	assert.Equal(t, "Go Mono", edFont.Family, "Normalize empty editor Family")
	assert.Equal(t, float32(8.0), edFont.Size, "Normalize editor Size(2.0)")
	assert.Equal(t, float32(1.0), edFont.LineHeight, "Normalize editor LineHeight(0.5)")

	menuFont := norm.FontFor(SectionMenu)
	assert.Equal(t, "Go", menuFont.Family, "Normalize empty menu Family")
	assert.Equal(t, float32(48.0), menuFont.Size, "Normalize menu Size(99.0)")
	assert.Equal(t, float32(2.5), menuFont.LineHeight, "Normalize menu LineHeight(5.0)")

	got := norm.EffectiveFontSize(SectionEditor)
	assert.Equal(t, float32(8.0), got, "EffectiveFontSize(SectionEditor) = %v, want 8.0 (UIScale is not applied)", got)
	got = norm.EffectiveFontSize(SectionMenu)
	assert.Equal(t, float32(48.0), got, "EffectiveFontSize(SectionMenu) = %v, want 48.0 (clamped)", got)

	// Verify unknown FontSection fallback behavior.
	unknown := FontSection("custom-unknown")
	assert.Equal(t, "custom-unknown", unknown.Label())
	assert.Equal(t, def.Fonts.Editor, def.FontFor(unknown), "FontFor(unknown), want editor font")
	unchanged := def.Clone()
	unchanged.SetFont(unknown, FontConfig{Family: "Ignored", Size: 30, LineHeight: 2.0})
	assert.Equal(t, def, unchanged, "SetFont(unknown) mutated config")

	// Verify Clone deep-copies ThemeOverrides.
	orig := DefaultConfig()
	orig.ThemeOverrides = map[string]string{"bg": "#000000"}
	copied := orig.Clone()
	copied.ThemeOverrides["bg"] = "#ffffff"
	assert.Equal(t, "#000000", orig.ThemeOverrides["bg"], "Clone mutated original ThemeOverrides")
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "does-not-exist", "config.json")
	gotMissing, warnings, err := Load(missingPath)
	require.NoError(t, err, "Load(missing) returned error")
	require.Empty(t, warnings, "Load(missing) returned unexpected warnings")
	require.Equal(t, DefaultConfig(), gotMissing, "Load(missing)")

	cfg := DefaultConfig()
	cfg.Theme = "gruvbox-dark"
	cfg.Accessibility.UIScale = 1.25
	cfg.Accessibility.HighContrast = true
	cfg.ThemeOverrides = map[string]string{
		"editor_bg": "#111213",
	}
	cfg.SetFont(SectionRegisters, FontConfig{
		Family:     "JetBrains Mono",
		Size:       15,
		LineHeight: 1.4,
	})

	path := filepath.Join(t.TempDir(), "ayra-ide", "config.json")
	require.NoError(t, Save(path, cfg), "Save(%q) failed", path)

	raw, err := os.ReadFile(path)
	require.NoError(t, err, "ReadFile(%q) failed", path)
	assert.True(t, strings.HasSuffix(string(raw), "\n"), "saved config.json missing trailing newline")

	// Ensure atomic save left no temporary files behind.
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err, "ReadDir failed")
	if assert.Len(t, entries, 1, "unexpected files in config dir") {
		assert.Equal(t, "config.json", entries[0].Name(), "unexpected files in config dir")
	}

	loaded, warnings, err := Load(path)
	require.NoError(t, err, "Load(%q) failed", path)
	require.Empty(t, warnings, "Load(%q) returned unexpected warnings", path)
	require.Equal(t, cfg, loaded, "Load(%q) mismatch", path)
}

func TestLoadCorruptedJSONFallsBackToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte("{not valid json"), 0o600), "WriteFile failed")

	got, warnings, err := Load(path)
	require.NoError(t, err, "Load(corrupted) returned error")
	require.NotEmpty(t, warnings, "Load(corrupted) returned no warnings, want at least one")
	require.Equal(t, DefaultConfig(), got, "Load(corrupted)")
}

func TestLoadPartialJSONPreservesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	partial := `{"theme": "gruvbox-dark", "fonts": {"editor": {"size": 18}}}`
	require.NoError(t, os.WriteFile(path, []byte(partial), 0o600), "WriteFile failed")

	got, warnings, err := Load(path)
	require.NoError(t, err, "Load(partial) returned error")
	require.Empty(t, warnings, "Load(partial) returned unexpected warnings")

	want := DefaultConfig()
	want.Theme = "gruvbox-dark"
	want.Fonts.Editor.Size = 18
	require.Equal(t, want, got, "Load(partial) mismatch")
}

func TestNonFiniteFloatHandling(t *testing.T) {
	def := DefaultConfig()
	cases := []struct {
		name string
		val  float32
	}{
		{name: "NaN", val: float32(math.NaN())},
		{name: "+Inf", val: float32(math.Inf(1))},
		{name: "-Inf", val: float32(math.Inf(-1))},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := def.Clone()
			cfg.Accessibility.UIScale = tc.val
			cfg.Accessibility.FocusRingWidthDp = tc.val
			cfg.SetFont(SectionEditor, FontConfig{
				Family:     "Go Mono",
				Size:       tc.val,
				LineHeight: tc.val,
			})

			// EffectiveFontSize on un-normalized non-finite inputs stays finite and matches default.
			assert.Equal(t, def.Fonts.Editor.Size, cfg.EffectiveFontSize(SectionEditor), "EffectiveFontSize(%s)", tc.name)

			// Normalize replaces all non-finite floats with safe defaults.
			norm := Normalize(cfg)
			assert.Equal(t, def, norm, "Normalize(%s) = %+v, want DefaultConfig() %+v", tc.name, norm, def)

			// Save normalizes before encoding so json/v2 never errors on non-finite floats.
			path := filepath.Join(t.TempDir(), "config.json")
			require.NoError(t, Save(path, cfg), "Save(%s) failed", tc.name)
			loaded, warnings, err := Load(path)
			require.NoError(t, err, "Load after Save(%s) failed", tc.name)
			require.Empty(t, warnings, "Load after Save(%s) returned warnings", tc.name)
			assert.Equal(t, def, loaded, "Load after Save(%s) = %+v, want DefaultConfig() %+v", tc.name, loaded, def)
		})
	}
}

func TestLoadDirectoryReturnsError(t *testing.T) {
	dir := t.TempDir()
	got, warnings, err := Load(dir)
	require.Error(t, err, "Load(dir) returned nil error, want non-nil I/O error")
	require.Empty(t, warnings, "Load(dir) returned unexpected warnings")
	require.Equal(t, DefaultConfig(), got, "Load(dir)")
}

func TestDefaultPaths(t *testing.T) {
	cfgPath, themesDir, err := DefaultPaths()
	require.NoError(t, err, "DefaultPaths() failed")
	assert.True(t, strings.HasSuffix(cfgPath, filepath.Join("ayra-ide", "config.json")), "configPath = %q, want suffix %q", cfgPath, filepath.Join("ayra-ide", "config.json"))
	assert.True(t, strings.HasSuffix(themesDir, filepath.Join("ayra-ide", "themes")), "themesDir = %q, want suffix %q", themesDir, filepath.Join("ayra-ide", "themes"))
}

func TestLoadBacksUpCorruptConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	raw := []byte(`{"theme":`)
	require.NoError(t, os.WriteFile(cfgPath, raw, 0o600), "WriteFile")

	got, warnings, err := Load(cfgPath)
	require.NoError(t, err, "Load corrupt config returned error")
	require.Equal(t, DefaultConfig(), got, "Load corrupt config = %+v, want defaults", got)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], ".corrupt-")
	_, err = os.Stat(cfgPath)
	require.True(t, os.IsNotExist(err), "config.json still exists after Load (err=%v)", err)
	matches, err := filepath.Glob(filepath.Join(dir, "config.json.corrupt-*"))
	require.NoError(t, err, "corrupt backups")
	require.Len(t, matches, 1, "corrupt backups")
	backupBytes, err := os.ReadFile(matches[0])
	require.NoError(t, err, "backup content")
	require.Equal(t, string(raw), string(backupBytes), "backup content")

	// A subsequent Save writes a fresh config.json and leaves the backup intact.
	require.NoError(t, Save(cfgPath, DefaultConfig()), "Save after backup")
	backupBytesAfter, err := os.ReadFile(matches[0])
	require.NoError(t, err, "backup modified after Save")
	require.Equal(t, string(raw), string(backupBytesAfter), "backup modified after Save")
}

func TestStepUIScale(t *testing.T) {
	t.Parallel()

	nan := float32(math.NaN())
	tests := []struct {
		name  string
		scale float32
		steps int
		want  float32
	}{
		{"up", 1.0, 1, 1.1},
		{"down", 1.0, -1, 0.9},
		{"clamp max", 2.5, 1, 2.5},
		{"clamp min", 0.8, -1, 0.75},
		{"nan", nan, 1, 1.1},
		{"zero steps", 1.2, 0, 1.2},
		{"in from floor", 0.75, 1, 0.8},
		{"out from above floor", 0.85, -1, 0.8},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := StepUIScale(tc.scale, tc.steps)
			assert.LessOrEqual(t, math.Abs(float64(got-tc.want)), 1e-6, "StepUIScale(%v, %d) = %v, want %v", tc.scale, tc.steps, got, tc.want)
		})
	}
}

func TestEffectiveFontSizeIgnoresUIScale(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig()
	cfg.Accessibility.UIScale = 2
	for _, tc := range []struct{ size, want float32 }{{14, 14}, {60, 48}, {4, 8}} {
		cfg.Fonts.Editor.Size = tc.size
		assert.Equal(t, tc.want, cfg.EffectiveFontSize(SectionEditor), "EffectiveFontSize(size %v)", tc.size)
	}
}

func TestConfigJSONRoundTripReduceMotion(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.json")
	cfg := DefaultConfig()
	cfg.Accessibility.ReduceMotion = true
	require.NoError(t, Save(path, cfg), "Save")
	got, _, err := Load(path)
	require.NoError(t, err, "Load")
	assert.True(t, got.Accessibility.ReduceMotion, "ReduceMotion = false after Save/Load, want true")
}

func TestNormalizeKeymapPreset(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ in, want string }{
		{"", KeymapVSCode},
		{" JetBrains ", KeymapJetBrains},
		{"gdb", KeymapGDB},
		{"emacs", KeymapVSCode},
	} {
		in, want := tc.in, tc.want
		cfg := DefaultConfig()
		cfg.KeymapPreset = in
		assert.Equal(t, want, Normalize(cfg).KeymapPreset, "Normalize(%q).KeymapPreset", in)
	}
}

func TestLoadLegacyConfigDefaultsM6Fields(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.json")
	legacy := `{"version":1,"theme":"tokyo-night","accessibility":{"ui_scale":1.2,"focus_ring_width_dp":2,"high_contrast":false}}`
	require.NoError(t, os.WriteFile(path, []byte(legacy), 0o600))
	cfg, warnings, err := Load(path)
	require.NoError(t, err)
	require.Empty(t, warnings)
	assert.Equal(t, KeymapVSCode, cfg.KeymapPreset, "legacy defaults = %q reduce=%v dim=%v, want vscode false false", cfg.KeymapPreset, cfg.Accessibility.ReduceMotion, cfg.Accessibility.DimUnfocused)
	assert.False(t, cfg.Accessibility.ReduceMotion, "legacy defaults = %q reduce=%v dim=%v, want vscode false false", cfg.KeymapPreset, cfg.Accessibility.ReduceMotion, cfg.Accessibility.DimUnfocused)
	assert.False(t, cfg.Accessibility.DimUnfocused, "legacy defaults = %q reduce=%v dim=%v, want vscode false false", cfg.KeymapPreset, cfg.Accessibility.ReduceMotion, cfg.Accessibility.DimUnfocused)
	assert.Equal(t, float32(1.2), cfg.Accessibility.UIScale, "UIScale = %v, want 1.2 kept", cfg.Accessibility.UIScale)
	assert.True(t, cfg.Debug.ABICheck, "legacy defaults abi_check=%v show_machine_code=%v, want true false", cfg.Debug.ABICheck, cfg.Editor.ShowMachineCode)
	assert.False(t, cfg.Editor.ShowMachineCode, "legacy defaults abi_check=%v show_machine_code=%v, want true false", cfg.Debug.ABICheck, cfg.Editor.ShowMachineCode)
}

func TestDebugAnnotationsConfig(t *testing.T) {
	assert.True(t, DefaultConfig().Debug.Annotations, "annotations is off by default")
	for body, want := range map[string]bool{
		`{"version":1,"debug":{"annotations":false}}`: false,
		`{"version":1,"debug":{"abi_check":false}}`:   true,
		`{"version":1}`: true,
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		cfg, _, err := Load(path)
		require.NoError(t, err)
		assert.Equal(t, want, cfg.Debug.Annotations, "%s: annotations", body)
	}
}

func TestNormalizeAssembler(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{" Clang ", "clang"}, {"NASM", "nasm"}, {"gas", "gas"}, {"unknown", "gas"},
	} {
		cfg := DefaultConfig()
		cfg.Toolchain.DefaultAssembler = tt.in
		assert.Equal(t, tt.want, Normalize(cfg).Toolchain.DefaultAssembler, "DefaultAssembler %q normalized", tt.in)
	}
}

func TestKeybindingsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, Save(path, DefaultConfig()))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"keybindings"`, "the default config omits the field")

	cfg := DefaultConfig()
	cfg.Keybindings = map[string]string{"debug.stepOver": "Ctrl+J", "run.run": ""}
	require.NoError(t, Save(path, cfg))
	got, warnings, err := Load(path)
	require.NoError(t, err)
	assert.Empty(t, warnings)
	assert.Equal(t, cfg.Keybindings, got.Keybindings, "an empty chord must survive: it means no key")
}

func TestCloneCopiesKeybindings(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Keybindings = map[string]string{"run.run": "Ctrl+J"}
	clone := cfg.Clone()
	clone.Keybindings["run.run"] = "Ctrl+K"
	assert.Equal(t, "Ctrl+J", cfg.Keybindings["run.run"], "editing a clone changed the original")
}

func TestDefaultConfigAIOff(t *testing.T) {
	assert.Equal(t, AIConfig{Provider: AIProviderHTTP, BaseURL: DefaultAIBaseURL, TimeoutSec: 120}, DefaultConfig().AI)
}

func TestNormalizeAI(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{" http://localhost:1234/v1/ ", "http://localhost:1234/v1"},
		{"https://api.example.com/v1", "https://api.example.com/v1"},
		{"", DefaultAIBaseURL},
		{"ftp://host/v1", DefaultAIBaseURL},
		{"http://user:pw@host/v1", DefaultAIBaseURL}, // no credentials on disk or on screen
		{"http:///v1", DefaultAIBaseURL},
		{"not a url", DefaultAIBaseURL},
		{"https://host/v1?api_key=k", DefaultAIBaseURL},
		{"https://host/v1?", DefaultAIBaseURL},
		{"https://host/v1#x", DefaultAIBaseURL},
	} {
		cfg := DefaultConfig()
		cfg.AI.BaseURL = tc.in
		assert.Equal(t, tc.want, Normalize(cfg).AI.BaseURL, "BaseURL %q", tc.in)
	}
	for _, tc := range []struct{ in, want string }{
		{"", AIProviderHTTP},
		{" Claude ", AIProviderClaude},
		{"codex", AIProviderCodex},
		{"/bin/sh", AIProviderHTTP},
	} {
		cfg := DefaultConfig()
		cfg.AI.Provider = tc.in
		assert.Equal(t, tc.want, Normalize(cfg).AI.Provider, "Provider %q", tc.in)
	}
	cfg := DefaultConfig()
	cfg.AI.Model, cfg.AI.TimeoutSec = "  llama3.2 ", 0
	got := Normalize(cfg).AI
	assert.Equal(t, "llama3.2", got.Model)
	assert.Equal(t, 5, got.TimeoutSec)
	cfg.AI.TimeoutSec = 9999
	assert.Equal(t, 600, Normalize(cfg).AI.TimeoutSec)
}

// A config.json written before this milestone has no "ai" key.
func TestLoadWithoutAIKeyKeepsItOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"version":1,"theme":"tokyo-night"}`), 0o600))
	cfg, _, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, DefaultConfig().AI, cfg.AI)
}

// A config.json written before the AI Explain font existed keeps its own fonts
// and gets the default for the new section.
func TestLoadWithoutExplainFont(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"version":1,"fonts":{"console":{"family":"Go","size":20,"line_height":1.5}}}`), 0o600))
	cfg, _, err := Load(path)
	require.NoError(t, err)
	assert.InDelta(t, 20, cfg.Fonts.Console.Size, 0)
	assert.Equal(t, DefaultConfig().Fonts.Explain, cfg.Fonts.Explain)
}
