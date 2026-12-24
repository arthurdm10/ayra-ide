package config

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDefaultConfigAndNormalization(t *testing.T) {
	def := DefaultConfig()
	if def.Version != 1 {
		t.Fatalf("DefaultConfig().Version = %d, want 1", def.Version)
	}
	if def.Theme != "tokyo-night" {
		t.Fatalf("DefaultConfig().Theme = %q, want %q", def.Theme, "tokyo-night")
	}
	if def.Toolchain.DefaultAssembler != "gas" {
		t.Fatalf("DefaultConfig().Toolchain.DefaultAssembler = %q, want %q", def.Toolchain.DefaultAssembler, "gas")
	}
	if def.Toolchain.RunTimeoutSec != 5 {
		t.Fatalf("DefaultConfig().Toolchain.RunTimeoutSec = %d, want 5", def.Toolchain.RunTimeoutSec)
	}
	if def.Editor.TabWidth != 4 || !def.Editor.SoftTabs {
		t.Fatalf("DefaultConfig().Editor = %+v, want TabWidth=4 SoftTabs=true", def.Editor)
	}

	sections := AllFontSections()
	wantSections := []FontSection{
		SectionMenu,
		SectionWorkspace,
		SectionEditor,
		SectionRegisters,
		SectionStack,
		SectionMemory,
		SectionConsole,
	}
	if !slices.Equal(sections, wantSections) {
		t.Fatalf("AllFontSections() = %v, want %v", sections, wantSections)
	}

	for _, sec := range sections {
		fc := def.FontFor(sec)
		if fc.Family == "" {
			t.Errorf("section %q has empty default font family", sec)
		}
		if fc.Size < 8.0 {
			t.Errorf("section %q default size = %v, want >= 8.0", sec, fc.Size)
		}
		if fc.LineHeight < 1.0 {
			t.Errorf("section %q default line_height = %v, want >= 1.0", sec, fc.LineHeight)
		}
		if sec.Label() == "" {
			t.Errorf("section %q has empty label", sec)
		}
		wantMono := sec != SectionMenu && sec != SectionWorkspace
		if sec.IsMonospaceDefault() != wantMono {
			t.Errorf("section %q IsMonospaceDefault() = %v, want %v", sec, sec.IsMonospaceDefault(), wantMono)
		}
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
	if normZero.Version != 1 {
		t.Errorf("Normalize zero Version = %d, want 1", normZero.Version)
	}
	if normZero.Theme != "tokyo-night" {
		t.Errorf("Normalize blank Theme = %q, want %q", normZero.Theme, "tokyo-night")
	}
	if normZero.Accessibility.UIScale != 1.0 {
		t.Errorf("Normalize UIScale(0) = %v, want 1.0", normZero.Accessibility.UIScale)
	}
	if normZero.Accessibility.FocusRingWidthDp != 1.0 {
		t.Errorf("Normalize FocusRingWidthDp(0) = %v, want 1.0", normZero.Accessibility.FocusRingWidthDp)
	}
	if normZero.Toolchain.DefaultAssembler != "gas" {
		t.Errorf("Normalize DefaultAssembler(unknown) = %q, want %q", normZero.Toolchain.DefaultAssembler, "gas")
	}
	if normZero.Toolchain.RunTimeoutSec != 0 {
		t.Errorf("Normalize RunTimeoutSec(0) = %d, want 0 (no limit)", normZero.Toolchain.RunTimeoutSec)
	}
	negTimeout := def.Clone()
	negTimeout.Toolchain.RunTimeoutSec = -1
	if got := Normalize(negTimeout).Toolchain.RunTimeoutSec; got != 0 {
		t.Errorf("Normalize RunTimeoutSec(-1) = %d, want 0", got)
	}
	if normZero.Editor.TabWidth != 1 {
		t.Errorf("Normalize TabWidth(0) = %d, want 1", normZero.Editor.TabWidth)
	}

	// Verify negative UIScale/FocusRingWidthDp and low positive UIScale clamping.
	negCfg := def.Clone()
	negCfg.Accessibility.UIScale = -2.0
	negCfg.Accessibility.FocusRingWidthDp = -3.0
	normNeg := Normalize(negCfg)
	if normNeg.Accessibility.UIScale != 1.0 {
		t.Errorf("Normalize UIScale(-2.0) = %v, want 1.0", normNeg.Accessibility.UIScale)
	}
	if normNeg.Accessibility.FocusRingWidthDp != 1.0 {
		t.Errorf("Normalize FocusRingWidthDp(-3.0) = %v, want 1.0", normNeg.Accessibility.FocusRingWidthDp)
	}

	lowCfg := def.Clone()
	lowCfg.Accessibility.UIScale = 0.25
	normLow := Normalize(lowCfg)
	if normLow.Accessibility.UIScale != 0.75 {
		t.Errorf("Normalize UIScale(0.25) = %v, want 0.75", normLow.Accessibility.UIScale)
	}

	// Verify upper/lower clamping on fonts, scale, focus ring, timeout, tab width, and EffectiveFontSize.
	clamped := def.Clone()
	clamped.Accessibility.UIScale = 5.0
	clamped.Accessibility.FocusRingWidthDp = 9.0
	clamped.Toolchain.RunTimeoutSec = 999
	clamped.Editor.TabWidth = 32
	clamped.SetFont(SectionEditor, FontConfig{Family: "", Size: 2.0, LineHeight: 0.5})
	clamped.SetFont(SectionMenu, FontConfig{Family: "  ", Size: 99.0, LineHeight: 5.0})

	norm := Normalize(clamped)
	if norm.Accessibility.UIScale != 2.5 {
		t.Errorf("Normalize UIScale(5.0) = %v, want 2.5", norm.Accessibility.UIScale)
	}
	if norm.Accessibility.FocusRingWidthDp != 4.0 {
		t.Errorf("Normalize FocusRingWidthDp(9.0) = %v, want 4.0", norm.Accessibility.FocusRingWidthDp)
	}
	if norm.Toolchain.RunTimeoutSec != 120 {
		t.Errorf("Normalize RunTimeoutSec(999) = %d, want 120", norm.Toolchain.RunTimeoutSec)
	}
	if norm.Editor.TabWidth != 16 {
		t.Errorf("Normalize TabWidth(32) = %d, want 16", norm.Editor.TabWidth)
	}

	edFont := norm.FontFor(SectionEditor)
	if edFont.Family != "Go Mono" {
		t.Errorf("Normalize empty editor Family = %q, want %q", edFont.Family, "Go Mono")
	}
	if edFont.Size != 8.0 {
		t.Errorf("Normalize editor Size(2.0) = %v, want 8.0", edFont.Size)
	}
	if edFont.LineHeight != 1.0 {
		t.Errorf("Normalize editor LineHeight(0.5) = %v, want 1.0", edFont.LineHeight)
	}

	menuFont := norm.FontFor(SectionMenu)
	if menuFont.Family != "Go" {
		t.Errorf("Normalize empty menu Family = %q, want %q", menuFont.Family, "Go")
	}
	if menuFont.Size != 48.0 {
		t.Errorf("Normalize menu Size(99.0) = %v, want 48.0", menuFont.Size)
	}
	if menuFont.LineHeight != 2.5 {
		t.Errorf("Normalize menu LineHeight(5.0) = %v, want 2.5", menuFont.LineHeight)
	}

	if got := norm.EffectiveFontSize(SectionEditor); got != 8.0 {
		t.Errorf("EffectiveFontSize(SectionEditor) = %v, want 8.0 (UIScale is not applied)", got)
	}
	if got := norm.EffectiveFontSize(SectionMenu); got != 48.0 {
		t.Errorf("EffectiveFontSize(SectionMenu) = %v, want 48.0 (clamped)", got)
	}

	// Verify unknown FontSection fallback behavior.
	unknown := FontSection("custom-unknown")
	if unknown.Label() != "custom-unknown" {
		t.Errorf("unknown.Label() = %q, want %q", unknown.Label(), "custom-unknown")
	}
	if def.FontFor(unknown) != def.Fonts.Editor {
		t.Errorf("FontFor(unknown) = %+v, want editor font %+v", def.FontFor(unknown), def.Fonts.Editor)
	}
	unchanged := def.Clone()
	unchanged.SetFont(unknown, FontConfig{Family: "Ignored", Size: 30, LineHeight: 2.0})
	if !reflect.DeepEqual(unchanged, def) {
		t.Errorf("SetFont(unknown) mutated config: got %+v, want %+v", unchanged, def)
	}

	// Verify Clone deep-copies ThemeOverrides.
	orig := DefaultConfig()
	orig.ThemeOverrides = map[string]string{"bg": "#000000"}
	copied := orig.Clone()
	copied.ThemeOverrides["bg"] = "#ffffff"
	if orig.ThemeOverrides["bg"] != "#000000" {
		t.Errorf("Clone mutated original ThemeOverrides: got %q, want %q", orig.ThemeOverrides["bg"], "#000000")
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "does-not-exist", "config.json")
	gotMissing, warnings, err := Load(missingPath)
	if err != nil {
		t.Fatalf("Load(missing) returned error: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("Load(missing) returned unexpected warnings: %v", warnings)
	}
	if !reflect.DeepEqual(gotMissing, DefaultConfig()) {
		t.Fatalf("Load(missing) = %+v, want DefaultConfig() %+v", gotMissing, DefaultConfig())
	}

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

	path := filepath.Join(t.TempDir(), "asm-ide", "config.json")
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save(%q) failed: %v", path, err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) failed: %v", path, err)
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Errorf("saved config.json missing trailing newline")
	}

	// Ensure atomic save left no temporary files behind.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Errorf("unexpected files in config dir: %v", entries)
	}

	loaded, warnings, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) failed: %v", path, err)
	}
	if len(warnings) != 0 {
		t.Fatalf("Load(%q) returned unexpected warnings: %v", path, warnings)
	}
	if !reflect.DeepEqual(loaded, cfg) {
		t.Fatalf("Load(%q) mismatch:\ngot:  %+v\nwant: %+v", path, loaded, cfg)
	}
}

func TestLoadCorruptedJSONFallsBackToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{not valid json"), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	got, warnings, err := Load(path)
	if err != nil {
		t.Fatalf("Load(corrupted) returned error: %v, want nil", err)
	}
	if len(warnings) == 0 {
		t.Fatalf("Load(corrupted) returned no warnings, want at least one")
	}
	if !reflect.DeepEqual(got, DefaultConfig()) {
		t.Fatalf("Load(corrupted) = %+v, want DefaultConfig() %+v", got, DefaultConfig())
	}
}

func TestLoadPartialJSONPreservesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	partial := `{"theme": "gruvbox-dark", "fonts": {"editor": {"size": 18}}}`
	if err := os.WriteFile(path, []byte(partial), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	got, warnings, err := Load(path)
	if err != nil {
		t.Fatalf("Load(partial) returned error: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("Load(partial) returned unexpected warnings: %v", warnings)
	}

	want := DefaultConfig()
	want.Theme = "gruvbox-dark"
	want.Fonts.Editor.Size = 18
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load(partial) mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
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
			if got := cfg.EffectiveFontSize(SectionEditor); got != def.Fonts.Editor.Size {
				t.Errorf("EffectiveFontSize(%s) = %v, want %v", tc.name, got, def.Fonts.Editor.Size)
			}

			// Normalize replaces all non-finite floats with safe defaults.
			norm := Normalize(cfg)
			if !reflect.DeepEqual(norm, def) {
				t.Errorf("Normalize(%s) = %+v, want DefaultConfig() %+v", tc.name, norm, def)
			}

			// Save normalizes before encoding so json/v2 never errors on non-finite floats.
			path := filepath.Join(t.TempDir(), "config.json")
			if err := Save(path, cfg); err != nil {
				t.Fatalf("Save(%s) failed: %v", tc.name, err)
			}
			loaded, warnings, err := Load(path)
			if err != nil {
				t.Fatalf("Load after Save(%s) failed: %v", tc.name, err)
			}
			if len(warnings) != 0 {
				t.Fatalf("Load after Save(%s) returned warnings: %v", tc.name, warnings)
			}
			if !reflect.DeepEqual(loaded, def) {
				t.Errorf("Load after Save(%s) = %+v, want DefaultConfig() %+v", tc.name, loaded, def)
			}
		})
	}
}

func TestLoadDirectoryReturnsError(t *testing.T) {
	dir := t.TempDir()
	got, warnings, err := Load(dir)
	if err == nil {
		t.Fatalf("Load(dir) returned nil error, want non-nil I/O error")
	}
	if len(warnings) != 0 {
		t.Fatalf("Load(dir) returned unexpected warnings: %v", warnings)
	}
	if !reflect.DeepEqual(got, DefaultConfig()) {
		t.Fatalf("Load(dir) = %+v, want DefaultConfig() %+v", got, DefaultConfig())
	}
}

func TestDefaultPaths(t *testing.T) {
	cfgPath, themesDir, err := DefaultPaths()
	if err != nil {
		t.Fatalf("DefaultPaths() failed: %v", err)
	}
	if !strings.HasSuffix(cfgPath, filepath.Join("asm-ide", "config.json")) {
		t.Errorf("configPath = %q, want suffix %q", cfgPath, filepath.Join("asm-ide", "config.json"))
	}
	if !strings.HasSuffix(themesDir, filepath.Join("asm-ide", "themes")) {
		t.Errorf("themesDir = %q, want suffix %q", themesDir, filepath.Join("asm-ide", "themes"))
	}
}

func TestLoadBacksUpCorruptConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	raw := []byte(`{"theme":`)
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, warnings, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load corrupt config returned error: %v", err)
	}
	if !reflect.DeepEqual(got, DefaultConfig()) {
		t.Fatalf("Load corrupt config = %+v, want defaults", got)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], ".corrupt-") {
		t.Fatalf("warnings = %v, want one warning mentioning .corrupt-", warnings)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("config.json still exists after Load (err=%v)", err)
	}
	matches, err := filepath.Glob(filepath.Join(dir, "config.json.corrupt-*"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("corrupt backups = %v (err=%v), want exactly 1", matches, err)
	}
	backupBytes, err := os.ReadFile(matches[0])
	if err != nil || string(backupBytes) != string(raw) {
		t.Fatalf("backup content = %q (err=%v), want %q", string(backupBytes), err, string(raw))
	}

	// A subsequent Save writes a fresh config.json and leaves the backup intact.
	if err := Save(cfgPath, DefaultConfig()); err != nil {
		t.Fatalf("Save after backup: %v", err)
	}
	backupBytesAfter, err := os.ReadFile(matches[0])
	if err != nil || string(backupBytesAfter) != string(raw) {
		t.Fatalf("backup modified after Save: %q (err=%v)", string(backupBytesAfter), err)
	}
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
			if math.Abs(float64(got-tc.want)) > 1e-6 {
				t.Errorf("StepUIScale(%v, %d) = %v, want %v", tc.scale, tc.steps, got, tc.want)
			}
		})
	}
}

func TestEffectiveFontSizeIgnoresUIScale(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig()
	cfg.Accessibility.UIScale = 2
	for _, tc := range []struct{ size, want float32 }{{14, 14}, {60, 48}, {4, 8}} {
		cfg.Fonts.Editor.Size = tc.size
		if got := cfg.EffectiveFontSize(SectionEditor); got != tc.want {
			t.Errorf("EffectiveFontSize(size %v) = %v, want %v", tc.size, got, tc.want)
		}
	}
}

func TestConfigJSONRoundTripReduceMotion(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.json")
	cfg := DefaultConfig()
	cfg.Accessibility.ReduceMotion = true
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, _, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !got.Accessibility.ReduceMotion {
		t.Error("ReduceMotion = false after Save/Load, want true")
	}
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
		if got := Normalize(cfg).KeymapPreset; got != want {
			t.Errorf("Normalize(%q).KeymapPreset = %q, want %q", in, got, want)
		}
	}
}

func TestLoadLegacyConfigDefaultsM6Fields(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.json")
	legacy := `{"version":1,"theme":"tokyo-night","accessibility":{"ui_scale":1.2,"focus_ring_width_dp":2,"high_contrast":false}}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, warnings, err := Load(path)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("Load = %v, %v", warnings, err)
	}
	if cfg.KeymapPreset != KeymapVSCode || cfg.Accessibility.ReduceMotion || cfg.Accessibility.DimUnfocused {
		t.Errorf("legacy defaults = %q reduce=%v dim=%v, want vscode false false",
			cfg.KeymapPreset, cfg.Accessibility.ReduceMotion, cfg.Accessibility.DimUnfocused)
	}
	if cfg.Accessibility.UIScale != 1.2 {
		t.Errorf("UIScale = %v, want 1.2 kept", cfg.Accessibility.UIScale)
	}
	if !cfg.Debug.ABICheck || cfg.Editor.ShowMachineCode {
		t.Errorf("legacy defaults abi_check=%v show_machine_code=%v, want true false",
			cfg.Debug.ABICheck, cfg.Editor.ShowMachineCode)
	}
}

func TestDebugAnnotationsConfig(t *testing.T) {
	if !DefaultConfig().Debug.Annotations {
		t.Error("annotations is off by default")
	}
	for body, want := range map[string]bool{
		`{"version":1,"debug":{"annotations":false}}`: false,
		`{"version":1,"debug":{"abi_check":false}}`:   true,
		`{"version":1}`: true,
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, _, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Debug.Annotations != want {
			t.Errorf("%s: annotations = %v, want %v", body, cfg.Debug.Annotations, want)
		}
	}
}

func TestNormalizeAssembler(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{" Clang ", "clang"}, {"NASM", "nasm"}, {"gas", "gas"}, {"unknown", "gas"},
	} {
		cfg := DefaultConfig()
		cfg.Toolchain.DefaultAssembler = tt.in
		if got := Normalize(cfg).Toolchain.DefaultAssembler; got != tt.want {
			t.Errorf("DefaultAssembler %q normalized to %q, want %q", tt.in, got, tt.want)
		}
	}
}
