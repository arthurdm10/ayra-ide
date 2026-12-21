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

	if res == nil {
		t.Fatal("Resolve returned nil")
	}
	if res.Shaper == nil {
		t.Fatal("ResolvedTheme.Shaper is nil")
	}
	if res.Material == nil {
		t.Fatal("ResolvedTheme.Material is nil")
	}
	if res.UIScale != 1.5 {
		t.Fatalf("UIScale = %v, want 1.5", res.UIScale)
	}
	if res.FocusRingWidth != unit.Dp(2.0) {
		t.Fatalf("FocusRingWidth = %v, want 2dp", res.FocusRingWidth)
	}

	// Verify unscaled metrics on SectionRegisters: 12sp, line height = 12 * 1.4 (UIScale lives in the Gio metric).
	regStyle := res.Section(config.SectionRegisters)
	if regStyle.Font.Typeface != "Go Mono" {
		t.Errorf("SectionRegisters typeface = %q, want %q", regStyle.Font.Typeface, "Go Mono")
	}
	if regStyle.Size != unit.Sp(12) {
		t.Errorf("SectionRegisters size = %v, want %v", regStyle.Size, unit.Sp(12))
	}
	wantLH := unit.Sp(12 * 1.4)
	if math.Abs(float64(regStyle.LineHeight-wantLH)) > 1e-4 {
		t.Errorf("SectionRegisters line height = %v, want %v", regStyle.LineHeight, wantLH)
	}
	if regStyle.Scale != 1.4 {
		t.Errorf("SectionRegisters scale = %v, want 1.4", regStyle.Scale)
	}

	// Missing monospace section font falls back to "Go Mono" with warning.
	edStyle := res.Section(config.SectionEditor)
	if edStyle.Font.Typeface != "Go Mono" {
		t.Errorf("SectionEditor fallback typeface = %q, want %q", edStyle.Font.Typeface, "Go Mono")
	}

	// Missing proportional section font falls back to "Go" with warning.
	menuStyle := res.Section(config.SectionMenu)
	if menuStyle.Font.Typeface != "Go" {
		t.Errorf("SectionMenu fallback typeface = %q, want %q", menuStyle.Font.Typeface, "Go")
	}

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
	if cs.Name != "Tokyo Night" {
		t.Errorf("EditorColorScheme().Name = %q, want %q", cs.Name, "Tokyo Night")
	}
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
		if got == "" {
			t.Errorf("ScopeForToken(%d) returned empty scope", tc.kind)
		}
		if got != tc.scope {
			t.Errorf("ScopeForToken(%d) = %q, want %q", tc.kind, got, tc.scope)
		}
		style := cs.GetTokenStyle(got)
		if fg := cs.GetColor(style.Foreground()); !fg.IsSet() {
			t.Errorf("EditorColorScheme missing foreground color for scope %q", got)
		}
	}
	if got := ScopeForToken(0); got != "" {
		t.Errorf("ScopeForToken(0) = %q, want empty string", got)
	}
	if got := ScopeForToken(lang.TokenKind(255)); got != "" {
		t.Errorf("ScopeForToken(255) = %q, want empty string", got)
	}

	// Verify Label helper matches Section(SectionRegisters).
	lbl := res.Label(config.SectionRegisters, font.Bold, "RAX")
	if lbl.Text != "RAX" {
		t.Errorf("Label.Text = %q, want %q", lbl.Text, "RAX")
	}
	if lbl.Font.Typeface != regStyle.Font.Typeface {
		t.Errorf("Label.Font.Typeface = %q, want %q", lbl.Font.Typeface, regStyle.Font.Typeface)
	}
	if lbl.Font.Weight != font.Bold {
		t.Errorf("Label.Font.Weight = %v, want %v", lbl.Font.Weight, font.Bold)
	}
	if lbl.TextSize != regStyle.Size {
		t.Errorf("Label.TextSize = %v, want %v", lbl.TextSize, regStyle.Size)
	}
	if lbl.LineHeight != regStyle.LineHeight {
		t.Errorf("Label.LineHeight = %v, want %v", lbl.LineHeight, regStyle.LineHeight)
	}
	if lbl.Shaper != res.Shaper {
		t.Errorf("Label.Shaper does not match ResolvedTheme.Shaper")
	}
	if lbl.Color != res.Palette.Text {
		t.Errorf("Label.Color = %+v, want %+v", lbl.Color, res.Palette.Text)
	}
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
	if !slices.Equal(parsed["JetBrains Mono"], wantJB) {
		t.Errorf("JetBrains Mono paths = %v, want %v", parsed["JetBrains Mono"], wantJB)
	}
	if !slices.Equal(parsed["JetBrains Mono NL"], []string{"/usr/share/fonts/TTF/JetBrainsMono-Regular.ttf"}) {
		t.Errorf("JetBrains Mono NL paths = %v", parsed["JetBrains Mono NL"])
	}
	if !slices.Equal(parsed["Fira Code"], []string{"/usr/share/fonts/OTF/FiraCode-Regular.OTF"}) {
		t.Errorf("Fira Code paths = %v", parsed["Fira Code"])
	}
	if !slices.Equal(parsed["Noto Sans CJK"], []string{"/usr/share/fonts/noto/NotoSansCJK-Regular.ttc"}) {
		t.Errorf("Noto Sans CJK paths = %v", parsed["Noto Sans CJK"])
	}
	if !slices.Equal(parsed["Iosevka"], []string{"/usr/share/fonts/Iosevka.ttf"}) {
		t.Errorf("Iosevka paths = %v", parsed["Iosevka"])
	}

	for _, rejected := range []string{"BitmapFont", "WebFont", "RelativeFont", "NullByteFont", "EmptyPath", ""} {
		if paths, ok := parsed[rejected]; ok {
			t.Errorf("expected family %q to be skipped, got %v", rejected, paths)
		}
	}

	reg := NewFontRegistry()
	initial := reg.Families()
	if !slices.Equal(initial, []string{"Go", "Go Mono"}) {
		t.Fatalf("initial Families() = %v, want [Go, Go Mono]", initial)
	}

	// Verify defensive clone on initial Families().
	initial[0] = "Mutated"
	if got := reg.Families(); !slices.Equal(got, []string{"Go", "Go Mono"}) {
		t.Fatalf("Families() mutated through returned slice: %v", got)
	}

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
	if !slices.Equal(got, wantFamilies) {
		t.Fatalf("discovered Families() = %v, want %v", got, wantFamilies)
	}

	// Verify defensive clone after discovery.
	got[2] = "Mutated"
	if after := reg.Families(); !slices.Equal(after, wantFamilies) {
		t.Fatalf("Families() mutated after discovery: %v", after)
	}
}

func TestFontRegistryEnsureFamiliesCachingAndCorruptFiles(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	corruptPath := filepath.Join(tmpDir, "Corrupt.ttf")
	if err := os.WriteFile(corruptPath, []byte("not a valid opentype font"), 0o600); err != nil {
		t.Fatalf("write corrupt font: %v", err)
	}
	dirPath := filepath.Join(tmpDir, "DirAsFont.ttf")
	if err := os.Mkdir(dirPath, 0o700); err != nil {
		t.Fatalf("mkdir fake font dir: %v", err)
	}

	reg := NewFontRegistry()
	reg.applyDiscovered(map[string][]string{
		"CorruptFont": {corruptPath},
		"DirFont":     {dirPath},
	})

	shaper1, avail1, warns1 := reg.EnsureFamilies([]string{"Go", "Go Mono"})
	if shaper1 == nil {
		t.Fatal("EnsureFamilies returned nil shaper")
	}
	if !avail1["Go"] || !avail1["Go Mono"] {
		t.Fatalf("expected built-in fonts available, got %v", avail1)
	}
	if len(warns1) != 0 {
		t.Errorf("unexpected warnings for built-ins: %v", warns1)
	}

	shaper2, _, _ := reg.EnsureFamilies([]string{"Go Mono", "Go"})
	if shaper1 != shaper2 {
		t.Errorf("expected Shaper pointer to be reused when active external family set is unchanged")
	}

	_, availBad, warnsBad := reg.EnsureFamilies([]string{"CorruptFont", "DirFont"})
	if availBad["CorruptFont"] {
		t.Errorf("CorruptFont should not be marked available")
	}
	if availBad["DirFont"] {
		t.Errorf("DirFont should not be marked available")
	}
	if len(warnsBad) < 2 {
		t.Errorf("expected warnings for CorruptFont and DirFont, got %v", warnsBad)
	}
}

func TestResolveNilRegistryAndUnknownSection(t *testing.T) {
	t.Parallel()

	res := Resolve(config.DefaultConfig(), "", nil)
	if res == nil || res.Shaper == nil || res.Material == nil {
		t.Fatalf("Resolve with nil registry returned incomplete theme: %+v", res)
	}
	ed := res.Section(config.SectionEditor)
	unk := res.Section(config.FontSection("nonexistent"))
	if unk != ed {
		t.Errorf("unknown section style = %+v, want editor fallback %+v", unk, ed)
	}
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
	if len(fams) < 2 || fams[0] != "Go" || fams[1] != "Go Mono" {
		t.Fatalf("Families() after DiscoverAsync = %v, want prefix [Go, Go Mono]", fams)
	}
}

func TestScaleMetric(t *testing.T) {
	t.Parallel()

	base := unit.Metric{PxPerDp: 1.5, PxPerSp: 1.5}
	if got := ScaleMetric(base, 2); got != (unit.Metric{PxPerDp: 3, PxPerSp: 3}) {
		t.Errorf("ScaleMetric(base, 2) = %+v, want {3 3}", got)
	}
	for _, bad := range []float32{0, -1, float32(math.NaN()), float32(math.Inf(1))} {
		if got := ScaleMetric(base, bad); got != base {
			t.Errorf("ScaleMetric(base, %v) = %+v, want unchanged", bad, got)
		}
	}
}

func TestResolveCarriesReduceMotion(t *testing.T) {
	t.Parallel()

	cfg := config.DefaultConfig()
	if Resolve(cfg, "", nil).ReduceMotion {
		t.Error("ReduceMotion = true by default, want false")
	}
	cfg.Accessibility.ReduceMotion = true
	if !Resolve(cfg, "", nil).ReduceMotion {
		t.Error("ReduceMotion = false, want true after enabling it in the config")
	}
}
