package config

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseAndFormatHexColor(t *testing.T) {
	c6, err := ParseHexColor("#7aa2f7")
	if err != nil {
		t.Fatalf("ParseHexColor(#7aa2f7) failed: %v", err)
	}
	want6 := color.NRGBA{R: 0x7a, G: 0xa2, B: 0xf7, A: 0xff}
	if c6 != want6 {
		t.Fatalf("ParseHexColor(#7aa2f7) = %+v, want %+v", c6, want6)
	}
	if got := FormatHexColor(c6); got != "#7aa2f7" {
		t.Errorf("FormatHexColor(%+v) = %q, want %q", c6, got, "#7aa2f7")
	}

	// Verify optional leading '#' and uppercase hex digits are accepted.
	cNoHash, err := ParseHexColor("7AA2F7")
	if err != nil {
		t.Fatalf("ParseHexColor(7AA2F7) failed: %v", err)
	}
	if cNoHash != want6 {
		t.Errorf("ParseHexColor(7AA2F7) = %+v, want %+v", cNoHash, want6)
	}

	c8, err := ParseHexColor("#33467cc0")
	if err != nil {
		t.Fatalf("ParseHexColor(#33467cc0) failed: %v", err)
	}
	want8 := color.NRGBA{R: 0x33, G: 0x46, B: 0x7c, A: 0xc0}
	if c8 != want8 {
		t.Fatalf("ParseHexColor(#33467cc0) = %+v, want %+v", c8, want8)
	}
	if c8.A != 0xc0 {
		t.Errorf("ParseHexColor(#33467cc0).A = 0x%02x, want 0xc0", c8.A)
	}
	if got := FormatHexColor(c8); got != "#33467cc0" {
		t.Errorf("FormatHexColor(%+v) = %q, want %q", c8, got, "#33467cc0")
	}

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
		if _, err := ParseHexColor(s); err == nil {
			t.Errorf("ParseHexColor(%q) succeeded, want error", s)
		}
	}
}

func TestResolvePaletteHighContrastAndOverrides(t *testing.T) {
	// paper-light + HighContrast -> high-contrast-light (Dark: false).
	lightCfg := DefaultConfig()
	lightCfg.Theme = "paper-light"
	lightCfg.Accessibility.HighContrast = true
	lightPal, lightWarn := ResolvePalette(lightCfg, "")
	if len(lightWarn) != 0 {
		t.Fatalf("ResolvePalette(paper-light + HC) warnings = %v, want none", lightWarn)
	}
	if lightPal.ID != "high-contrast-light" {
		t.Errorf("paper-light + HC ID = %q, want %q", lightPal.ID, "high-contrast-light")
	}
	if lightPal.Dark {
		t.Errorf("high-contrast-light Dark = true, want false")
	}

	// tokyo-night + HighContrast -> high-contrast-dark (Dark: true).
	darkCfg := DefaultConfig()
	darkCfg.Theme = "tokyo-night"
	darkCfg.Accessibility.HighContrast = true
	darkCfg.ThemeOverrides = map[string]string{
		"accent": "#ff00aa",
	}
	darkPal, darkWarn := ResolvePalette(darkCfg, "")
	if len(darkWarn) != 0 {
		t.Fatalf("ResolvePalette(tokyo-night + HC + accent) warnings = %v, want none", darkWarn)
	}
	if darkPal.ID != "high-contrast-dark" {
		t.Errorf("tokyo-night + HC ID = %q, want %q", darkPal.ID, "high-contrast-dark")
	}
	if !darkPal.Dark {
		t.Errorf("high-contrast-dark Dark = false, want true")
	}
	wantAccent := color.NRGBA{R: 0xff, G: 0x00, B: 0xaa, A: 0xff}
	if darkPal.Accent != wantAccent {
		t.Errorf("Accent after override = %+v, want %+v", darkPal.Accent, wantAccent)
	}
	if got := darkPal.TokenHex("accent"); got != "#ff00aa" {
		t.Errorf("TokenHex(accent) = %q, want %q", got, "#ff00aa")
	}
	if got := darkPal.TokenHex("unknown"); got != "" {
		t.Errorf("TokenHex(unknown) = %q, want empty string", got)
	}

	// Invalid override key or hex string appends warnings without failing.
	badOverridesCfg := DefaultConfig()
	badOverridesCfg.Theme = "gruvbox-dark"
	badOverridesCfg.ThemeOverrides = map[string]string{
		"not_a_token": "#112233",
		"accent":      "#gggggg",
		"success":     "#00ff00",
	}
	badPal, badWarn := ResolvePalette(badOverridesCfg, "")
	if badPal.ID != "gruvbox-dark" {
		t.Errorf("badOverrides ID = %q, want %q", badPal.ID, "gruvbox-dark")
	}
	if len(badWarn) != 2 {
		t.Errorf("badOverrides warnings count = %d (%v), want 2", len(badWarn), badWarn)
	}
	if got := badPal.TokenHex("success"); got != "#00ff00" {
		t.Errorf("valid override alongside invalid ones failed: TokenHex(success) = %q, want #00ff00", got)
	}
}

func TestCustomThemeFileAndPathTraversalGuard(t *testing.T) {
	themesDir := t.TempDir()

	solarJSON := `{"name":"Solar","dark":true,"colors":{"bg":"#002b36","accent":"#268bd2"}}`
	if err := os.WriteFile(filepath.Join(themesDir, "solar.json"), []byte(solarJSON), 0o600); err != nil {
		t.Fatalf("WriteFile(solar.json) failed: %v", err)
	}
	// Also place a second theme to check sorting, a built-in name collision to check dedup,
	// and non-json / unsafe filenames to verify filtering.
	if err := os.WriteFile(filepath.Join(themesDir, "amber.json"), []byte(`{"name":"Amber","dark":false,"colors":{}}`), 0o600); err != nil {
		t.Fatalf("WriteFile(amber.json) failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(themesDir, "tokyo-night.json"), []byte(`{"name":"Dup","dark":true}`), 0o600); err != nil {
		t.Fatalf("WriteFile(tokyo-night.json) failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(themesDir, "bad name.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatalf("WriteFile(bad name.json) failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(themesDir, "notes.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatalf("WriteFile(notes.txt) failed: %v", err)
	}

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
	if !slices.Equal(gotThemes, wantThemes) {
		t.Fatalf("ListThemes(%q) = %v, want %v", themesDir, gotThemes, wantThemes)
	}

	// Custom theme solar resolves cleanly with zero warnings.
	solarCfg := DefaultConfig()
	solarCfg.Theme = "solar"
	solarPal, solarWarn := ResolvePalette(solarCfg, themesDir)
	if len(solarWarn) != 0 {
		t.Fatalf("ResolvePalette(solar) warnings = %v, want none", solarWarn)
	}
	if solarPal.ID != "solar" || solarPal.Name != "Solar" || !solarPal.Dark {
		t.Errorf("ResolvePalette(solar) metadata = {ID:%q Name:%q Dark:%v}, want {solar Solar true}", solarPal.ID, solarPal.Name, solarPal.Dark)
	}
	if got := solarPal.TokenHex("bg"); got != "#002b36" {
		t.Errorf("solar TokenHex(bg) = %q, want #002b36", got)
	}
	if got := solarPal.TokenHex("accent"); got != "#268bd2" {
		t.Errorf("solar TokenHex(accent) = %q, want #268bd2", got)
	}

	// Path traversal theme IDs produce a warning and safely fall back to tokyo-night.
	traversalIDs := []string{"../etc/passwd", "foo/bar", `a\b`, ".."}
	for _, id := range traversalIDs {
		cfg := DefaultConfig()
		cfg.Theme = id
		pal, warns := ResolvePalette(cfg, themesDir)
		if pal.ID != "tokyo-night" {
			t.Errorf("ResolvePalette(%q) ID = %q, want tokyo-night", id, pal.ID)
		}
		if len(warns) == 0 {
			t.Errorf("ResolvePalette(%q) returned no warnings, want at least one", id)
		}
	}

	// All 29 keys returned by PaletteKeys() are round-trippable via ThemeOverrides and TokenHex.
	keys := PaletteKeys()
	if len(keys) != 29 {
		t.Fatalf("len(PaletteKeys()) = %d, want 29", len(keys))
	}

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
	if len(rtWarn) != 0 {
		t.Fatalf("round-trip overrides warnings = %v, want none", rtWarn)
	}
	for _, k := range keys {
		wantHex := overrides[k]
		if gotHex := rtPal.TokenHex(k); gotHex != wantHex {
			t.Errorf("round-trip key %q: TokenHex = %q, want %q", k, gotHex, wantHex)
		}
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
		if !ok {
			t.Fatalf("BuiltinPalette(%q) ok = false, want true", id)
		}
		if pal.ID != id {
			t.Errorf("BuiltinPalette(%q).ID = %q, want %q", id, pal.ID, id)
		}
		if pal.Name == "" {
			t.Errorf("BuiltinPalette(%q).Name is empty", id)
		}
		for _, k := range PaletteKeys() {
			if pal.TokenHex(k) == "" {
				t.Errorf("BuiltinPalette(%q).TokenHex(%q) is empty", id, k)
			}
		}
	}
	if _, ok := BuiltinPalette("does-not-exist"); ok {
		t.Errorf("BuiltinPalette(does-not-exist) ok = true, want false")
	}

	// Custom theme with base inheritance and malformed JSON recovery.
	themesDir := t.TempDir()
	baseTheme := `{"name":"Paper Custom","dark":false,"base":"paper-light","colors":{"accent":"#123456"}}`
	if err := os.WriteFile(filepath.Join(themesDir, "paper_custom.json"), []byte(baseTheme), 0o600); err != nil {
		t.Fatalf("WriteFile(paper_custom.json) failed: %v", err)
	}
	brokenTheme := `{not valid json`
	if err := os.WriteFile(filepath.Join(themesDir, "broken.json"), []byte(brokenTheme), 0o600); err != nil {
		t.Fatalf("WriteFile(broken.json) failed: %v", err)
	}

	cfg := DefaultConfig()
	cfg.Theme = "paper_custom"
	pal, warns := ResolvePalette(cfg, themesDir)
	if len(warns) != 0 {
		t.Fatalf("ResolvePalette(paper_custom) warnings = %v, want none", warns)
	}
	paper, _ := BuiltinPalette("paper-light")
	if pal.Bg != paper.Bg {
		t.Errorf("paper_custom Bg = %+v, want inherited paper-light Bg %+v", pal.Bg, paper.Bg)
	}
	if pal.TokenHex("accent") != "#123456" {
		t.Errorf("paper_custom accent = %q, want #123456", pal.TokenHex("accent"))
	}

	brokenCfg := DefaultConfig()
	brokenCfg.Theme = "broken"
	brokenPal, brokenWarns := ResolvePalette(brokenCfg, themesDir)
	if brokenPal.ID != "tokyo-night" {
		t.Errorf("ResolvePalette(broken) ID = %q, want tokyo-night", brokenPal.ID)
	}
	if len(brokenWarns) == 0 {
		t.Errorf("ResolvePalette(broken) returned no warnings, want at least one")
	}
}

func TestCustomThemeSecurityAndSizeCaps(t *testing.T) {
	themesDir := t.TempDir()
	outsideDir := t.TempDir()

	// Oversized custom theme file (> 1 MiB) is rejected with a warning.
	oversized := append([]byte(`{"name":"Huge","dark":true,"colors":{"bg":"#000000"}}`), bytes.Repeat([]byte(" "), maxCustomThemeBytes+16)...)
	if err := os.WriteFile(filepath.Join(themesDir, "huge.json"), oversized, 0o600); err != nil {
		t.Fatalf("WriteFile(huge.json) failed: %v", err)
	}
	hugeCfg := DefaultConfig()
	hugeCfg.Theme = "huge"
	hugePal, hugeWarns := ResolvePalette(hugeCfg, themesDir)
	if hugePal.ID != "tokyo-night" {
		t.Errorf("ResolvePalette(huge) ID = %q, want tokyo-night", hugePal.ID)
	}
	if len(hugeWarns) == 0 {
		t.Errorf("ResolvePalette(huge) returned no warnings, want size cap warning")
	}

	// Symlink escaping themesDir is rejected safely by both ListThemes and ResolvePalette.
	outsideTheme := filepath.Join(outsideDir, "secret.json")
	if err := os.WriteFile(outsideTheme, []byte(`{"name":"Escaped","dark":true,"colors":{"bg":"#112233"}}`), 0o600); err != nil {
		t.Fatalf("WriteFile(outside secret.json) failed: %v", err)
	}
	escapeLink := filepath.Join(themesDir, "escape.json")
	if err := os.Symlink(outsideTheme, escapeLink); err != nil {
		t.Fatalf("Symlink failed: %v", err)
	}

	escapeCfg := DefaultConfig()
	escapeCfg.Theme = "escape"
	escapePal, escapeWarns := ResolvePalette(escapeCfg, themesDir)
	if escapePal.ID != "tokyo-night" {
		t.Errorf("ResolvePalette(escape symlink) ID = %q, want tokyo-night", escapePal.ID)
	}
	if len(escapeWarns) == 0 {
		t.Errorf("ResolvePalette(escape symlink) returned no warnings, want symlink rejection warning")
	}

	// Directory named subdir.json/ is ignored by ListThemes and rejected by ResolvePalette.
	if err := os.Mkdir(filepath.Join(themesDir, "subdir.json"), 0o755); err != nil {
		t.Fatalf("Mkdir(subdir.json) failed: %v", err)
	}
	subdirCfg := DefaultConfig()
	subdirCfg.Theme = "subdir"
	subdirPal, subdirWarns := ResolvePalette(subdirCfg, themesDir)
	if subdirPal.ID != "tokyo-night" {
		t.Errorf("ResolvePalette(subdir.json dir) ID = %q, want tokyo-night", subdirPal.ID)
	}
	if len(subdirWarns) == 0 {
		t.Errorf("ResolvePalette(subdir.json dir) returned no warnings, want non-regular file warning")
	}

	listed := ListThemes(themesDir)
	if slices.Contains(listed, "escape") {
		t.Errorf("ListThemes(%q) included symlink %q: %v", themesDir, "escape", listed)
	}
	if slices.Contains(listed, "subdir") {
		t.Errorf("ListThemes(%q) included directory %q: %v", themesDir, "subdir", listed)
	}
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
	if got := ListThemes(""); !slices.Equal(got, wantBuiltins) {
		t.Errorf("ListThemes(\"\") = %v, want %v", got, wantBuiltins)
	}
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	if got := ListThemes(missingDir); !slices.Equal(got, wantBuiltins) {
		t.Errorf("ListThemes(nonexistent) = %v, want %v", got, wantBuiltins)
	}

	themesDir := t.TempDir()

	// Unknown base + dark: false -> inherits paper-light, empty name defaults to ID,
	// invalid color in colors produces warning while valid color still applies.
	lightCustomJSON := `{"name":"","dark":false,"base":"no-such-base","colors":{"accent":"#114488","bg":"not-hex"}}`
	if err := os.WriteFile(filepath.Join(themesDir, "light_fallback.json"), []byte(lightCustomJSON), 0o600); err != nil {
		t.Fatalf("WriteFile(light_fallback.json) failed: %v", err)
	}
	darkCustomJSON := `{"name":"Midnight","dark":true,"colors":{"accent":"#abcdef"}}`
	if err := os.WriteFile(filepath.Join(themesDir, "midnight.json"), []byte(darkCustomJSON), 0o600); err != nil {
		t.Fatalf("WriteFile(midnight.json) failed: %v", err)
	}

	cfg := DefaultConfig()
	cfg.Theme = "light_fallback"
	pal, warns := ResolvePalette(cfg, themesDir)
	if pal.ID != "light_fallback" {
		t.Errorf("pal.ID = %q, want %q", pal.ID, "light_fallback")
	}
	if pal.Name != "light_fallback" {
		t.Errorf("empty name should default to ID: pal.Name = %q, want %q", pal.Name, "light_fallback")
	}
	if pal.Dark {
		t.Errorf("pal.Dark = true, want false")
	}
	paper, _ := BuiltinPalette("paper-light")
	if pal.Bg != paper.Bg {
		t.Errorf("light_fallback Bg = %+v, want inherited paper-light Bg %+v", pal.Bg, paper.Bg)
	}
	if pal.TokenHex("accent") != "#114488" {
		t.Errorf("light_fallback accent = %q, want #114488", pal.TokenHex("accent"))
	}
	if len(warns) != 2 {
		t.Errorf("light_fallback warnings count = %d (%v), want 2 (unknown base + invalid color)", len(warns), warns)
	}

	// HighContrast: true on light custom theme switches to high-contrast-light.
	hcLightCfg := DefaultConfig()
	hcLightCfg.Theme = "light_fallback"
	hcLightCfg.Accessibility.HighContrast = true
	hcLightPal, _ := ResolvePalette(hcLightCfg, themesDir)
	if hcLightPal.ID != "high-contrast-light" || hcLightPal.Dark {
		t.Errorf("light custom + HC = {ID:%q Dark:%v}, want {high-contrast-light false}", hcLightPal.ID, hcLightPal.Dark)
	}

	// HighContrast: true on dark custom theme switches to high-contrast-dark.
	hcDarkCfg := DefaultConfig()
	hcDarkCfg.Theme = "midnight"
	hcDarkCfg.Accessibility.HighContrast = true
	hcDarkPal, hcDarkWarns := ResolvePalette(hcDarkCfg, themesDir)
	if len(hcDarkWarns) != 0 {
		t.Errorf("midnight + HC warnings = %v, want none", hcDarkWarns)
	}
	if hcDarkPal.ID != "high-contrast-dark" || !hcDarkPal.Dark {
		t.Errorf("dark custom + HC = {ID:%q Dark:%v}, want {high-contrast-dark true}", hcDarkPal.ID, hcDarkPal.Dark)
	}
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
		if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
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
		if got[id] != want {
			t.Errorf("name of %q = %q, want %q", id, got[id], want)
		}
	}
}

func TestEveryPaletteKeyHasItsOwnName(t *testing.T) {
	t.Parallel()
	seen := map[string]string{}
	for _, k := range PaletteKeys() {
		name := PaletteKeyName(k)
		if name == k {
			t.Errorf("token %q has no display name", k)
		}
		if other, dup := seen[name]; dup {
			t.Errorf("tokens %q and %q share the name %q", other, k, name)
		}
		seen[name] = k
	}
}
