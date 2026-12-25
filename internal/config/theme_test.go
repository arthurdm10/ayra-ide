package config

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseAndFormatHexColor(t *testing.T) {
	c6, err := ParseHexColor("#7aa2f7")
	require.NoError(t, err, "ParseHexColor(#7aa2f7) failed")
	want6 := color.NRGBA{R: 0x7a, G: 0xa2, B: 0xf7, A: 0xff}
	require.Equal(t, want6, c6, "ParseHexColor(#7aa2f7)")
	assert.Equal(t, "#7aa2f7", FormatHexColor(c6), "FormatHexColor(%+v)", c6)

	// Verify optional leading '#' and uppercase hex digits are accepted.
	cNoHash, err := ParseHexColor("7AA2F7")
	require.NoError(t, err, "ParseHexColor(7AA2F7) failed")
	assert.Equal(t, want6, cNoHash, "ParseHexColor(7AA2F7)")

	c8, err := ParseHexColor("#33467cc0")
	require.NoError(t, err, "ParseHexColor(#33467cc0) failed")
	want8 := color.NRGBA{R: 0x33, G: 0x46, B: 0x7c, A: 0xc0}
	require.Equal(t, want8, c8, "ParseHexColor(#33467cc0)")
	assert.Equal(t, uint8(0xc0), c8.A, "ParseHexColor(#33467cc0).A")
	assert.Equal(t, "#33467cc0", FormatHexColor(c8), "FormatHexColor(%+v)", c8)

	invalid := []string{
		"",
		"#",
		"not-a-color",
		"#12345",
		"#1234567",
		"#123456789",
		"#gggggg",
		"#12345z",
		"##112233",
	}
	for _, s := range invalid {
		_, err := ParseHexColor(s)
		assert.Error(t, err, "ParseHexColor(%q) succeeded, want error", s)
	}
}

func TestResolvePaletteHighContrastAndOverrides(t *testing.T) {
	// paper-light + HighContrast -> high-contrast-light (Dark: false).
	lightCfg := DefaultConfig()
	lightCfg.Theme = "paper-light"
	lightCfg.Accessibility.HighContrast = true
	lightPal, lightWarn := ResolvePalette(lightCfg, "")
	require.Empty(t, lightWarn, "ResolvePalette(paper-light + HC) warnings = %v, want none", lightWarn)
	assert.Equal(t, "high-contrast-light", lightPal.ID, "paper-light + HC ID")
	assert.False(t, lightPal.Dark, "high-contrast-light Dark = true, want false")

	// tokyo-night + HighContrast -> high-contrast-dark (Dark: true).
	darkCfg := DefaultConfig()
	darkCfg.Theme = "tokyo-night"
	darkCfg.Accessibility.HighContrast = true
	darkCfg.ThemeOverrides = map[string]string{
		"accent": "#ff00aa",
	}
	darkPal, darkWarn := ResolvePalette(darkCfg, "")
	require.Empty(t, darkWarn, "ResolvePalette(tokyo-night + HC + accent) warnings = %v, want none", darkWarn)
	assert.Equal(t, "high-contrast-dark", darkPal.ID, "tokyo-night + HC ID")
	assert.True(t, darkPal.Dark, "high-contrast-dark Dark = false, want true")
	wantAccent := color.NRGBA{R: 0xff, G: 0x00, B: 0xaa, A: 0xff}
	assert.Equal(t, wantAccent, darkPal.Accent, "Accent after override")
	assert.Equal(t, "#ff00aa", darkPal.TokenHex("accent"), "TokenHex(accent)")
	got := darkPal.TokenHex("unknown")
	assert.Empty(t, got, "TokenHex(unknown) = %q, want empty string", got)

	// Invalid override key or hex string appends warnings without failing.
	badOverridesCfg := DefaultConfig()
	badOverridesCfg.Theme = "gruvbox-dark"
	badOverridesCfg.ThemeOverrides = map[string]string{
		"not_a_token": "#112233",
		"accent":      "#gggggg",
		"success":     "#00ff00",
	}
	badPal, badWarn := ResolvePalette(badOverridesCfg, "")
	assert.Equal(t, "gruvbox-dark", badPal.ID, "badOverrides ID")
	assert.Len(t, badWarn, 2, "badOverrides warnings count")
	got = badPal.TokenHex("success")
	assert.Equal(t, "#00ff00", got, "valid override alongside invalid ones failed: TokenHex(success) = %q, want #00ff00", got)
}

func TestCustomThemeFileAndPathTraversalGuard(t *testing.T) {
	themesDir := t.TempDir()

	solarJSON := `{"name":"Solar","dark":true,"colors":{"bg":"#002b36","accent":"#268bd2"}}`
	require.NoError(t, os.WriteFile(filepath.Join(themesDir, "solar.json"), []byte(solarJSON), 0o600), "WriteFile(solar.json) failed")
	// Also place a second theme to check sorting, a built-in name collision to check dedup,
	// and non-json / unsafe filenames to verify filtering.
	require.NoError(t, os.WriteFile(filepath.Join(themesDir, "amber.json"), []byte(`{"name":"Amber","dark":false,"colors":{}}`), 0o600), "WriteFile(amber.json) failed")
	require.NoError(t, os.WriteFile(filepath.Join(themesDir, "tokyo-night.json"), []byte(`{"name":"Dup","dark":true}`), 0o600), "WriteFile(tokyo-night.json) failed")
	require.NoError(t, os.WriteFile(filepath.Join(themesDir, "bad name.json"), []byte(`{}`), 0o600), "WriteFile(bad name.json) failed")
	require.NoError(t, os.WriteFile(filepath.Join(themesDir, "notes.txt"), []byte("ignore"), 0o600), "WriteFile(notes.txt) failed")

	gotThemes := ListThemes(themesDir)
	wantThemes := []string{
		"tokyo-night",
		"gruvbox-dark",
		"paper-light",
		"cvd-safe-dark",
		"high-contrast-dark",
		"high-contrast-light",
		"amber",
		"solar",
	}
	require.True(t, slices.Equal(gotThemes, wantThemes), "ListThemes(%q) = %v, want %v", themesDir, gotThemes, wantThemes)

	// Custom theme solar resolves cleanly with zero warnings.
	solarCfg := DefaultConfig()
	solarCfg.Theme = "solar"
	solarPal, solarWarn := ResolvePalette(solarCfg, themesDir)
	require.Empty(t, solarWarn, "ResolvePalette(solar) warnings = %v, want none", solarWarn)
	assert.Equal(t, "solar", solarPal.ID, "ResolvePalette(solar) metadata = {ID:%q Name:%q Dark:%v}, want {solar Solar true}", solarPal.ID, solarPal.Name, solarPal.Dark)
	assert.Equal(t, "Solar", solarPal.Name, "ResolvePalette(solar) metadata = {ID:%q Name:%q Dark:%v}, want {solar Solar true}", solarPal.ID, solarPal.Name, solarPal.Dark)
	assert.True(t, solarPal.Dark, "ResolvePalette(solar) metadata = {ID:%q Name:%q Dark:%v}, want {solar Solar true}", solarPal.ID, solarPal.Name, solarPal.Dark)
	got := solarPal.TokenHex("bg")
	assert.Equal(t, "#002b36", got, "solar TokenHex(bg) = %q, want #002b36", got)
	got = solarPal.TokenHex("accent")
	assert.Equal(t, "#268bd2", got, "solar TokenHex(accent) = %q, want #268bd2", got)

	// Path traversal theme IDs produce a warning and safely fall back to tokyo-night.
	traversalIDs := []string{"../etc/passwd", "foo/bar", `a\b`, ".."}
	for _, id := range traversalIDs {
		cfg := DefaultConfig()
		cfg.Theme = id
		pal, warns := ResolvePalette(cfg, themesDir)
		assert.Equal(t, "tokyo-night", pal.ID, "ResolvePalette(%q) ID = %q, want tokyo-night", id, pal.ID)
		assert.NotEmpty(t, warns, "ResolvePalette(%q) returned no warnings, want at least one", id)
	}

	// All 29 keys returned by PaletteKeys() are round-trippable via ThemeOverrides and TokenHex.
	keys := PaletteKeys()
	require.Len(t, keys, 29, "len(PaletteKeys())")

	overrides := make(map[string]string, len(keys))
	for i, k := range keys {
		// Distinct deterministic color per token; mix opaque and translucent alpha.
		r := uint8(0x10 + i*5)
		g := uint8(0x20 + i*4)
		b := uint8(0x30 + i*3)
		a := uint8(0xff)
		if i%5 == 0 {
			a = 0x80
		}
		overrides[k] = FormatHexColor(color.NRGBA{R: r, G: g, B: b, A: a})
	}

	rtCfg := DefaultConfig()
	rtCfg.ThemeOverrides = overrides
	rtPal, rtWarn := ResolvePalette(rtCfg, themesDir)
	require.Empty(t, rtWarn, "round-trip overrides warnings = %v, want none", rtWarn)
	for _, k := range keys {
		wantHex := overrides[k]
		assert.Equal(t, wantHex, rtPal.TokenHex(k), "round-trip key %q: TokenHex", k)
	}
}

func TestBuiltinPalettesAndCustomEdgeCases(t *testing.T) {
	builtins := []string{
		"tokyo-night",
		"gruvbox-dark",
		"paper-light",
		"cvd-safe-dark",
		"high-contrast-dark",
		"high-contrast-light",
	}
	for _, id := range builtins {
		pal, ok := BuiltinPalette(id)
		require.True(t, ok, "BuiltinPalette(%q) ok = false, want true", id)
		assert.Equal(t, id, pal.ID, "BuiltinPalette(%q).ID = %q, want %q", id, pal.ID, id)
		assert.NotEmpty(t, pal.Name, "BuiltinPalette(%q).Name is empty", id)
		for _, k := range PaletteKeys() {
			assert.NotEmpty(t, pal.TokenHex(k), "BuiltinPalette(%q).TokenHex(%q) is empty", id, k)
		}
	}
	_, ok := BuiltinPalette("does-not-exist")
	assert.False(t, ok, "BuiltinPalette(does-not-exist) ok = true, want false")

	// Custom theme with base inheritance and malformed JSON recovery.
	themesDir := t.TempDir()
	baseTheme := `{"name":"Paper Custom","dark":false,"base":"paper-light","colors":{"accent":"#123456"}}`
	require.NoError(t, os.WriteFile(filepath.Join(themesDir, "paper_custom.json"), []byte(baseTheme), 0o600), "WriteFile(paper_custom.json) failed")
	brokenTheme := `{not valid json`
	require.NoError(t, os.WriteFile(filepath.Join(themesDir, "broken.json"), []byte(brokenTheme), 0o600), "WriteFile(broken.json) failed")

	cfg := DefaultConfig()
	cfg.Theme = "paper_custom"
	pal, warns := ResolvePalette(cfg, themesDir)
	require.Empty(t, warns, "ResolvePalette(paper_custom) warnings = %v, want none", warns)
	paper, _ := BuiltinPalette("paper-light")
	assert.Equal(t, paper.Bg, pal.Bg, "paper_custom Bg = %+v, want inherited paper-light Bg %+v", pal.Bg, paper.Bg)
	if pal.TokenHex("accent") != "#123456" {
		t.Errorf("paper_custom accent = %q, want #123456", pal.TokenHex("accent"))
	}

	brokenCfg := DefaultConfig()
	brokenCfg.Theme = "broken"
	brokenPal, brokenWarns := ResolvePalette(brokenCfg, themesDir)
	assert.Equal(t, "tokyo-night", brokenPal.ID, "ResolvePalette(broken) ID = %q, want tokyo-night", brokenPal.ID)
	assert.NotEmpty(t, brokenWarns, "ResolvePalette(broken) returned no warnings, want at least one")
}

func TestCustomThemeSecurityAndSizeCaps(t *testing.T) {
	themesDir := t.TempDir()
	outsideDir := t.TempDir()

	// Oversized custom theme file (> 1 MiB) is rejected with a warning.
	oversized := append([]byte(`{"name":"Huge","dark":true,"colors":{"bg":"#000000"}}`), bytes.Repeat([]byte(" "), maxCustomThemeBytes+16)...)
	require.NoError(t, os.WriteFile(filepath.Join(themesDir, "huge.json"), oversized, 0o600), "WriteFile(huge.json) failed")
	hugeCfg := DefaultConfig()
	hugeCfg.Theme = "huge"
	hugePal, hugeWarns := ResolvePalette(hugeCfg, themesDir)
	assert.Equal(t, "tokyo-night", hugePal.ID, "ResolvePalette(huge) ID = %q, want tokyo-night", hugePal.ID)
	assert.NotEmpty(t, hugeWarns, "ResolvePalette(huge) returned no warnings, want size cap warning")

	// Symlink escaping themesDir is rejected safely by both ListThemes and ResolvePalette.
	outsideTheme := filepath.Join(outsideDir, "secret.json")
	require.NoError(t, os.WriteFile(outsideTheme, []byte(`{"name":"Escaped","dark":true,"colors":{"bg":"#112233"}}`), 0o600), "WriteFile(outside secret.json) failed")
	escapeLink := filepath.Join(themesDir, "escape.json")
	require.NoError(t, os.Symlink(outsideTheme, escapeLink), "Symlink failed")

	escapeCfg := DefaultConfig()
	escapeCfg.Theme = "escape"
	escapePal, escapeWarns := ResolvePalette(escapeCfg, themesDir)
	assert.Equal(t, "tokyo-night", escapePal.ID, "ResolvePalette(escape symlink) ID = %q, want tokyo-night", escapePal.ID)
	assert.NotEmpty(t, escapeWarns, "ResolvePalette(escape symlink) returned no warnings, want symlink rejection warning")

	// Directory named subdir.json/ is ignored by ListThemes and rejected by ResolvePalette.
	require.NoError(t, os.Mkdir(filepath.Join(themesDir, "subdir.json"), 0o755), "Mkdir(subdir.json) failed")
	subdirCfg := DefaultConfig()
	subdirCfg.Theme = "subdir"
	subdirPal, subdirWarns := ResolvePalette(subdirCfg, themesDir)
	assert.Equal(t, "tokyo-night", subdirPal.ID, "ResolvePalette(subdir.json dir) ID = %q, want tokyo-night", subdirPal.ID)
	assert.NotEmpty(t, subdirWarns, "ResolvePalette(subdir.json dir) returned no warnings, want non-regular file warning")

	listed := ListThemes(themesDir)
	assert.NotContains(t, listed, "escape", "ListThemes(%q) included symlink", themesDir)
	assert.NotContains(t, listed, "subdir", "ListThemes(%q) included directory", themesDir)
}

func TestCustomThemeFallbacksHighContrastAndListThemes(t *testing.T) {
	// ListThemes on empty or nonexistent directory returns only the 6 built-ins.
	wantBuiltins := []string{
		"tokyo-night",
		"gruvbox-dark",
		"paper-light",
		"cvd-safe-dark",
		"high-contrast-dark",
		"high-contrast-light",
	}
	got := ListThemes("")
	assert.True(t, slices.Equal(got, wantBuiltins), "ListThemes(\"\") = %v, want %v", got, wantBuiltins)
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	got = ListThemes(missingDir)
	assert.True(t, slices.Equal(got, wantBuiltins), "ListThemes(nonexistent) = %v, want %v", got, wantBuiltins)

	themesDir := t.TempDir()

	// Unknown base + dark: false -> inherits paper-light, empty name defaults to ID,
	// invalid color in colors produces warning while valid color still applies.
	lightCustomJSON := `{"name":"","dark":false,"base":"no-such-base","colors":{"accent":"#114488","bg":"not-hex"}}`
	require.NoError(t, os.WriteFile(filepath.Join(themesDir, "light_fallback.json"), []byte(lightCustomJSON), 0o600), "WriteFile(light_fallback.json) failed")
	darkCustomJSON := `{"name":"Midnight","dark":true,"colors":{"accent":"#abcdef"}}`
	require.NoError(t, os.WriteFile(filepath.Join(themesDir, "midnight.json"), []byte(darkCustomJSON), 0o600), "WriteFile(midnight.json) failed")

	cfg := DefaultConfig()
	cfg.Theme = "light_fallback"
	pal, warns := ResolvePalette(cfg, themesDir)
	assert.Equal(t, "light_fallback", pal.ID)
	assert.Equal(t, "light_fallback", pal.Name, "empty name should default to ID: pal.Name")
	assert.False(t, pal.Dark, "pal.Dark = true, want false")
	paper, _ := BuiltinPalette("paper-light")
	assert.Equal(t, paper.Bg, pal.Bg, "light_fallback Bg = %+v, want inherited paper-light Bg %+v", pal.Bg, paper.Bg)
	if pal.TokenHex("accent") != "#114488" {
		t.Errorf("light_fallback accent = %q, want #114488", pal.TokenHex("accent"))
	}
	assert.Len(t, warns, 2, "light_fallback warnings count = %d (%v), want 2 (unknown base + invalid color)", len(warns), warns)

	// HighContrast: true on light custom theme switches to high-contrast-light.
	hcLightCfg := DefaultConfig()
	hcLightCfg.Theme = "light_fallback"
	hcLightCfg.Accessibility.HighContrast = true
	hcLightPal, _ := ResolvePalette(hcLightCfg, themesDir)
	assert.Equal(t, "high-contrast-light", hcLightPal.ID, "light custom + HC = {ID:%q Dark:%v}, want {high-contrast-light false}", hcLightPal.ID, hcLightPal.Dark)
	assert.False(t, hcLightPal.Dark, "light custom + HC = {ID:%q Dark:%v}, want {high-contrast-light false}", hcLightPal.ID, hcLightPal.Dark)

	// HighContrast: true on dark custom theme switches to high-contrast-dark.
	hcDarkCfg := DefaultConfig()
	hcDarkCfg.Theme = "midnight"
	hcDarkCfg.Accessibility.HighContrast = true
	hcDarkPal, hcDarkWarns := ResolvePalette(hcDarkCfg, themesDir)
	assert.Empty(t, hcDarkWarns, "midnight + HC warnings = %v, want none", hcDarkWarns)
	assert.Equal(t, "high-contrast-dark", hcDarkPal.ID, "dark custom + HC = {ID:%q Dark:%v}, want {high-contrast-dark true}", hcDarkPal.ID, hcDarkPal.Dark)
	assert.True(t, hcDarkPal.Dark, "dark custom + HC = {ID:%q Dark:%v}, want {high-contrast-dark true}", hcDarkPal.ID, hcDarkPal.Dark)
}

func TestListThemeInfoNamesAreUnique(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for id, body := range map[string]string{
		"broken":  `{`,
		"copy":    `{"name": "Tokyo Night", "dark": true}`,
		"nord":    `{"name": " Nord ASM ", "dark": true}`,
		"unnamed": `{"dark": false}`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, id+".json"), []byte(body), 0o600))
	}
	got := map[string]string{}
	for _, info := range ListThemeInfo(dir) {
		got[info.ID] = info.Name
	}
	for id, want := range map[string]string{
		"tokyo-night":  "Tokyo Night (tokyo-night)",
		"copy":         "Tokyo Night (copy)",
		"gruvbox-dark": "Gruvbox Dark",
		"nord":         "Nord ASM",
		"unnamed":      "unnamed",
		"broken":       "broken",
	} {
		assert.Equal(t, want, got[id], "name of %q", id)
	}
}

func TestEveryPaletteKeyHasItsOwnName(t *testing.T) {
	t.Parallel()
	seen := map[string]string{}
	for _, k := range PaletteKeys() {
		name := PaletteKeyName(k)
		assert.NotEqual(t, k, name, "token %q has no display name", k)
		other, dup := seen[name]
		assert.False(t, dup, "tokens %q and %q share the name %q", other, k, name)
		seen[name] = k
	}
}
