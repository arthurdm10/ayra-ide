package theme

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/font"
	"gioui.org/unit"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"asm-ide/internal/config"
	"asm-ide/internal/lang"
)

func TestResolveThemePerSectionFontsAndScale(t *testing.T) {
	t.Parallel()

	cfg := config.DefaultConfig()
	cfg.Accessibility.UIScale = 1.5
	cfg.Fonts.Registers = config.FontConfig{
		Family:     "Go Mono",
		Size:       12,
		LineHeight: 1.4,
	}
	cfg.Fonts.Editor = config.FontConfig{
		Family:     "NonExistentFontXYZ",
		Size:       14,
		LineHeight: 1.45,
	}
	cfg.Fonts.Menu = config.FontConfig{
		Family:     "NonExistentFontXYZ",
		Size:       12,
		LineHeight: 1.3,
	}

	reg := NewFontRegistry()
	res := Resolve(cfg, "", reg)

	require.NotNil(t, res, "Resolve returned nil")
	require.NotNil(t, res.Shaper, "ResolvedTheme.Shaper is nil")
	require.NotNil(t, res.Material, "ResolvedTheme.Material is nil")
	require.Equal(t, float32(1.5), res.UIScale)
	require.Equal(t, unit.Dp(2.0), res.FocusRingWidth, "FocusRingWidth = %v, want 2dp", res.FocusRingWidth)

	// Verify unscaled metrics on SectionRegisters: 12sp, line height = 12 * 1.4 (UIScale lives in the Gio metric).
	regStyle := res.Section(config.SectionRegisters)
	assert.Equal(t, font.Typeface("Go Mono"), regStyle.Font.Typeface, "SectionRegisters typeface")
	assert.Equal(t, unit.Sp(12), regStyle.Size, "SectionRegisters size")
	wantLH := unit.Sp(12 * 1.4)
	assert.LessOrEqual(t, math.Abs(float64(regStyle.LineHeight-wantLH)), 1e-4, "SectionRegisters line height = %v, want %v", regStyle.LineHeight, wantLH)
	assert.Equal(t, float32(1.4), regStyle.Scale, "SectionRegisters scale")

	// Missing monospace section font falls back to "Go Mono" with warning.
	edStyle := res.Section(config.SectionEditor)
	assert.Equal(t, font.Typeface("Go Mono"), edStyle.Font.Typeface, "SectionEditor fallback typeface")

	// Missing proportional section font falls back to "Go" with warning.
	menuStyle := res.Section(config.SectionMenu)
	assert.Equal(t, font.Typeface("Go"), menuStyle.Font.Typeface, "SectionMenu fallback typeface")

	var hasEditorWarn, hasMenuWarn bool
	for _, w := range res.Warnings {
		if strings.Contains(w, "NonExistentFontXYZ") && strings.Contains(w, string(config.SectionEditor)) && strings.Contains(w, "Go Mono") {
			hasEditorWarn = true
		}
		if strings.Contains(w, "NonExistentFontXYZ") && strings.Contains(w, string(config.SectionMenu)) && strings.Contains(w, `"Go"`) {
			hasMenuWarn = true
		}
	}
	if !hasEditorWarn {
		t.Errorf("expected warning for missing SectionEditor font fallback to Go Mono, got warnings: %v", res.Warnings)
	}
	if !hasMenuWarn {
		t.Errorf("expected warning for missing SectionMenu font fallback to Go, got warnings: %v", res.Warnings)
	}

	// Verify EditorColorScheme uses Tokyo Night palette and non-zero colors.
	cs := res.EditorColorScheme()
	assert.Equal(t, "Tokyo Night", cs.Name, "EditorColorScheme().Name")
	if !cs.Foreground.IsSet() || cs.Foreground.NRGBA() != res.Palette.Text {
		t.Errorf("EditorColorScheme Foreground = %+v (set=%v), want %+v", cs.Foreground.NRGBA(), cs.Foreground.IsSet(), res.Palette.Text)
	}
	if !cs.Background.IsSet() || cs.Background.NRGBA() != res.Palette.EditorBg {
		t.Errorf("EditorColorScheme Background = %+v (set=%v), want %+v", cs.Background.NRGBA(), cs.Background.IsSet(), res.Palette.EditorBg)
	}
	if !cs.SelectColor.IsSet() || cs.SelectColor.NRGBA() != res.Palette.SelectionBg {
		t.Errorf("EditorColorScheme SelectColor = %+v (set=%v), want %+v", cs.SelectColor.NRGBA(), cs.SelectColor.IsSet(), res.Palette.SelectionBg)
	}
	if !cs.LineColor.IsSet() || cs.LineColor.NRGBA() != res.Palette.ActiveLineBg {
		t.Errorf("EditorColorScheme LineColor = %+v (set=%v), want %+v", cs.LineColor.NRGBA(), cs.LineColor.IsSet(), res.Palette.ActiveLineBg)
	}
	if !cs.LineNumberColor.IsSet() || cs.LineNumberColor.NRGBA() != res.Palette.LineNum {
		t.Errorf("EditorColorScheme LineNumberColor = %+v (set=%v), want %+v", cs.LineNumberColor.NRGBA(), cs.LineNumberColor.IsSet(), res.Palette.LineNum)
	}

	// Verify ScopeForToken maps all 7 lang.TokenKind constants and returns "" for 0.
	tokenKinds := []struct {
		kind  lang.TokenKind
		scope gvsyntax.StyleScope
	}{
		{lang.TokenMnemonic, ScopeMnemonic},
		{lang.TokenUnusualMnemonic, ScopeUnusualMnemonic},
		{lang.TokenRegister, ScopeRegister},
		{lang.TokenDirective, ScopeDirective},
		{lang.TokenLabel, ScopeLabel},
		{lang.TokenNumber, ScopeNumber},
		{lang.TokenString, ScopeString},
		{lang.TokenComment, ScopeComment},
	}
	for _, tc := range tokenKinds {
		got := ScopeForToken(tc.kind)
		assert.NotEmpty(t, got, "ScopeForToken(%d) returned empty scope", tc.kind)
		assert.Equal(t, tc.scope, got, "ScopeForToken(%d)", tc.kind)
		style := cs.GetTokenStyle(got)
		assert.True(t, cs.GetColor(style.Foreground()).IsSet(), "EditorColorScheme missing foreground color for scope %q", got)
	}
	got := ScopeForToken(0)
	assert.Empty(t, got, "ScopeForToken(0) = %q, want empty string", got)
	got = ScopeForToken(lang.TokenKind(255))
	assert.Empty(t, got, "ScopeForToken(255) = %q, want empty string", got)

	// Verify Label helper matches Section(SectionRegisters).
	lbl := res.Label(config.SectionRegisters, font.Bold, "RAX")
	assert.Equal(t, "RAX", lbl.Text, "Label.Text")
	assert.Equal(t, regStyle.Font.Typeface, lbl.Font.Typeface, "Label.Font.Typeface")
	assert.Equal(t, font.Bold, lbl.Font.Weight, "Label.Font.Weight")
	assert.Equal(t, regStyle.Size, lbl.TextSize, "Label.TextSize")
	assert.Equal(t, regStyle.LineHeight, lbl.LineHeight, "Label.LineHeight")
	assert.Same(t, res.Shaper, lbl.Shaper, "Label.Shaper does not match ResolvedTheme.Shaper")
	assert.Equal(t, res.Palette.Text, lbl.Color, "Label.Color")
}

func TestFontRegistryParseFontconfig(t *testing.T) {
	t.Parallel()

	sample := strings.Join([]string{
		"JetBrains Mono,JetBrains Mono NL\t/usr/share/fonts/TTF/JetBrainsMono-Regular.ttf",
		"JetBrains Mono\t/usr/share/fonts/TTF/JetBrainsMono-Bold.ttf",
		"JetBrains Mono\t/usr/share/fonts/TTF/JetBrainsMono-Regular.ttf", // duplicate path
		"Fira Code\t/usr/share/fonts/OTF/FiraCode-Regular.OTF",
		"Noto Sans CJK\t/usr/share/fonts/noto/NotoSansCJK-Regular.ttc",
		"BitmapFont\t/usr/share/fonts/misc/fixed.pcf.gz",  // unsupported extension
		"WebFont\t/usr/share/fonts/web/font.woff2",        // unsupported extension
		"RelativeFont\trelative/path/font.ttf",            // relative path rejected
		"NullByteFont\t/usr/share/fonts/bad\x00font.ttf",  // invalid path rejected
		"MalformedLineWithoutTab",                         // missing tab
		"\t/usr/share/fonts/NoFamily.ttf",                 // empty family
		"EmptyPath\t   ",                                  // empty path
		"Go, Go Mono\t/usr/share/fonts/go/Go-Regular.ttf", // built-in names
		"  , Iosevka ,  \t/usr/share/fonts/Iosevka.ttf",   // whitespace + empty comma segments
	}, "\n")

	parsed := parseFontconfigOutput(sample)

	wantJB := []string{
		"/usr/share/fonts/TTF/JetBrainsMono-Bold.ttf",
		"/usr/share/fonts/TTF/JetBrainsMono-Regular.ttf",
	}
	assert.True(t, slices.Equal(parsed["JetBrains Mono"], wantJB), "JetBrains Mono paths = %v, want %v", parsed["JetBrains Mono"], wantJB)
	assert.Equal(t, []string{"/usr/share/fonts/TTF/JetBrainsMono-Regular.ttf"}, parsed["JetBrains Mono NL"], "JetBrains Mono NL paths")
	assert.Equal(t, []string{"/usr/share/fonts/OTF/FiraCode-Regular.OTF"}, parsed["Fira Code"], "Fira Code paths")
	assert.Equal(t, []string{"/usr/share/fonts/noto/NotoSansCJK-Regular.ttc"}, parsed["Noto Sans CJK"], "Noto Sans CJK paths")
	assert.Equal(t, []string{"/usr/share/fonts/Iosevka.ttf"}, parsed["Iosevka"], "Iosevka paths")

	for _, rejected := range []string{"BitmapFont", "WebFont", "RelativeFont", "NullByteFont", "EmptyPath", ""} {
		paths, ok := parsed[rejected]
		assert.False(t, ok, "expected family %q to be skipped, got %v", rejected, paths)
	}

	reg := NewFontRegistry()
	initial := reg.Families()
	require.Equal(t, []string{"Go", "Go Mono"}, initial, "initial Families() = %v, want [Go, Go Mono]", initial)

	// Verify defensive clone on initial Families().
	initial[0] = "Mutated"
	require.Equal(t, []string{"Go", "Go Mono"}, reg.Families(), "Families() mutated through returned slice")

	reg.applyDiscovered(parsed)
	got := reg.Families()
	wantFamilies := []string{
		"Go",
		"Go Mono",
		"Fira Code",
		"Iosevka",
		"JetBrains Mono",
		"JetBrains Mono NL",
		"Noto Sans CJK",
	}
	require.True(t, slices.Equal(got, wantFamilies), "discovered Families() = %v, want %v", got, wantFamilies)

	// Verify defensive clone after discovery.
	got[2] = "Mutated"
	after := reg.Families()
	require.True(t, slices.Equal(after, wantFamilies), "Families() mutated after discovery: %v", after)
}

func TestFontRegistryEnsureFamiliesCachingAndCorruptFiles(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	corruptPath := filepath.Join(tmpDir, "Corrupt.ttf")
	require.NoError(t, os.WriteFile(corruptPath, []byte("not a valid opentype font"), 0o600), "write corrupt font")
	dirPath := filepath.Join(tmpDir, "DirAsFont.ttf")
	require.NoError(t, os.Mkdir(dirPath, 0o700), "mkdir fake font dir")

	reg := NewFontRegistry()
	reg.applyDiscovered(map[string][]string{
		"CorruptFont": {corruptPath},
		"DirFont":     {dirPath},
	})

	shaper1, avail1, warns1 := reg.EnsureFamilies([]string{"Go", "Go Mono"})
	require.NotNil(t, shaper1, "EnsureFamilies returned nil shaper")
	require.True(t, avail1["Go"], "expected built-in fonts available, got %v", avail1)
	require.True(t, avail1["Go Mono"], "expected built-in fonts available, got %v", avail1)
	assert.Empty(t, warns1, "unexpected warnings for built-ins")

	shaper2, _, _ := reg.EnsureFamilies([]string{"Go Mono", "Go"})
	assert.Same(t, shaper2, shaper1, "expected Shaper pointer to be reused when active external family set is unchanged")

	_, availBad, warnsBad := reg.EnsureFamilies([]string{"CorruptFont", "DirFont"})
	assert.False(t, availBad["CorruptFont"], "CorruptFont should not be marked available")
	assert.False(t, availBad["DirFont"], "DirFont should not be marked available")
	assert.GreaterOrEqual(t, len(warnsBad), 2, "expected warnings for CorruptFont and DirFont, got %v", warnsBad)
}

func TestResolveNilRegistryAndUnknownSection(t *testing.T) {
	t.Parallel()

	res := Resolve(config.DefaultConfig(), "", nil)
	require.NotNil(t, res, "Resolve with nil registry returned incomplete theme")
	require.NotNil(t, res.Shaper, "Resolve with nil registry returned incomplete theme")
	require.NotNil(t, res.Material, "Resolve with nil registry returned incomplete theme")
	ed := res.Section(config.SectionEditor)
	unk := res.Section(config.FontSection("nonexistent"))
	assert.Equal(t, ed, unk, "unknown section style = %+v, want editor fallback %+v", unk, ed)
}

func TestFontRegistryDiscoverAsync(t *testing.T) {
	t.Parallel()

	reg := NewFontRegistry()
	done := make(chan struct{})
	reg.DiscoverAsync(func() {
		// Calling Families inside onDone verifies the callback runs outside r.mu.
		_ = reg.Families()
		close(done)
	})

	// Exercise concurrent access while discovery is in flight.
	_ = reg.Families()
	_, _, _ = reg.EnsureFamilies([]string{"Go", "Go Mono"})

	<-done

	fams := reg.Families()
	require.GreaterOrEqual(t, len(fams), 2, "Families() after DiscoverAsync = %v, want prefix [Go, Go Mono]", fams)
	require.Equal(t, "Go", fams[0], "Families() after DiscoverAsync = %v, want prefix [Go, Go Mono]", fams)
	require.Equal(t, "Go Mono", fams[1], "Families() after DiscoverAsync = %v, want prefix [Go, Go Mono]", fams)
}

func TestScaleMetric(t *testing.T) {
	t.Parallel()

	base := unit.Metric{PxPerDp: 1.5, PxPerSp: 1.5}
	got := ScaleMetric(base, 2)
	assert.Equal(t, unit.Metric{PxPerDp: 3, PxPerSp: 3}, got, "ScaleMetric(base, 2) = %+v, want {3 3}", got)
	for _, bad := range []float32{0, -1, float32(math.NaN()), float32(math.Inf(1))} {
		got := ScaleMetric(base, bad)
		assert.Equal(t, base, got, "ScaleMetric(base, %v) = %+v, want unchanged", bad, got)
	}
}

func TestResolveCarriesReduceMotion(t *testing.T) {
	t.Parallel()

	cfg := config.DefaultConfig()
	assert.False(t, Resolve(cfg, "", nil).ReduceMotion, "ReduceMotion = true by default, want false")
	cfg.Accessibility.ReduceMotion = true
	assert.True(t, Resolve(cfg, "", nil).ReduceMotion, "ReduceMotion = false, want true after enabling it in the config")
}
