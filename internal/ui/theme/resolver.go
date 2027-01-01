package theme

import (
	"fmt"
	"image/color"
	"math"

	"gioui.org/font"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
	gvcolor "github.com/oligo/gvcode/color"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// Token scope names shared between the x86-64 syntax mapper and gvcode color schemes.
const (
	ScopeMnemonic        gvsyntax.StyleScope = "asm.mnemonic"
	ScopeUnusualMnemonic gvsyntax.StyleScope = "asm.unusual"
	ScopeRegister        gvsyntax.StyleScope = "asm.register"
	ScopeDirective       gvsyntax.StyleScope = "asm.directive"
	ScopeLabel           gvsyntax.StyleScope = "asm.label"
	ScopeNumber          gvsyntax.StyleScope = "asm.number"
	ScopeString          gvsyntax.StyleScope = "asm.string"
	ScopeComment         gvsyntax.StyleScope = "asm.comment"
	ScopeHiddenAnchor    gvsyntax.StyleScope = "asm.tutorial.anchor"
)

// SectionTextStyle holds UI-scaled Gio font metrics resolved for a single IDE section.
type SectionTextStyle struct {
	Font       font.Font
	Size       unit.Sp
	LineHeight unit.Sp
	Scale      float32
}

// ResolvedTheme is an immutable Gio visual snapshot built from config.Config,
// combining the resolved color palette, text shaper, Material helper,
// accessibility settings, and per-section typography styles.
type ResolvedTheme struct {
	Palette        config.Palette
	Shaper         *text.Shaper
	Material       *material.Theme
	UIScale        float32
	FocusRingWidth unit.Dp
	// ReduceMotion mirrors accessibility.reduce_motion: carets are painted
	// steady instead of blinking.
	ReduceMotion bool
	// DimUnfocused mirrors accessibility.dim_unfocused.
	DimUnfocused bool
	sections     map[config.FontSection]SectionTextStyle
	Warnings     []string
}

// Resolve translates cfg into a Gio-ready ResolvedTheme using custom themes
// from themesDir and system fonts from reg. When reg is nil, a default
// FontRegistry backed by bundled Go fonts is created automatically.
//
// Missing or invalid themes, color overrides, or fonts never fail resolution;
// fallbacks are applied and descriptive messages are recorded in Warnings.
//
// It may read a theme file; the frame loop uses ResolveTheme.
func Resolve(cfg config.Config, themesDir string, reg *FontRegistry) *ResolvedTheme {
	return ResolveTheme(cfg, config.LoadTheme(cfg.Theme, themesDir), reg)
}

// ResolveTheme is Resolve with the colors of theme, whatever cfg.Theme is.
func ResolveTheme(cfg config.Config, theme *config.ThemePalette, reg *FontRegistry) *ResolvedTheme {
	cfg = config.Normalize(cfg)
	if reg == nil {
		reg = NewFontRegistry()
	}

	palette, palWarnings := theme.Resolve(cfg)

	allSections := config.AllFontSections()
	requested := make([]string, 0, len(allSections))
	for _, sec := range allSections {
		requested = append(requested, cfg.FontFor(sec).Family)
	}

	shaper, available, fontWarnings := reg.EnsureFamilies(requested)

	warnings := make([]string, 0, len(palWarnings)+len(fontWarnings))
	warnings = append(warnings, palWarnings...)
	warnings = append(warnings, fontWarnings...)

	sections := make(map[config.FontSection]SectionTextStyle, len(allSections))
	for _, sec := range allSections {
		fc := cfg.FontFor(sec)
		family := fc.Family
		if !available[family] {
			fallback := builtinSansFamily
			if sec.IsMonospaceDefault() {
				fallback = builtinMonoFamily
			}
			warnings = append(warnings, fmt.Sprintf("font %q for section %q unavailable; falling back to %q", family, sec, fallback))
			family = fallback
		}

		effectiveSize := cfg.EffectiveFontSize(sec)
		sections[sec] = SectionTextStyle{
			Font:       font.Font{Typeface: font.Typeface(family)},
			Size:       unit.Sp(effectiveSize),
			LineHeight: unit.Sp(effectiveSize * fc.LineHeight),
			Scale:      fc.LineHeight,
		}
	}

	mat := material.NewTheme()
	mat.Shaper = shaper
	mat.Palette = material.Palette{
		Bg:         palette.PanelBg,
		Fg:         palette.Text,
		ContrastBg: palette.Accent,
		ContrastFg: palette.Bg,
	}
	if menuStyle, ok := sections[config.SectionMenu]; ok {
		mat.Face = menuStyle.Font.Typeface
		mat.TextSize = menuStyle.Size
	}

	return &ResolvedTheme{
		Palette:        palette,
		Shaper:         shaper,
		Material:       mat,
		UIScale:        cfg.Accessibility.UIScale,
		FocusRingWidth: unit.Dp(cfg.Accessibility.FocusRingWidthDp),
		ReduceMotion:   cfg.Accessibility.ReduceMotion,
		DimUnfocused:   cfg.Accessibility.DimUnfocused,
		sections:       sections,
		Warnings:       warnings,
	}
}

// Section returns the resolved typography metrics for sec, falling back to
// SectionEditor when sec is unrecognized.
func (r *ResolvedTheme) Section(sec config.FontSection) SectionTextStyle {
	if st, ok := r.sections[sec]; ok {
		return st
	}
	if st, ok := r.sections[config.SectionEditor]; ok {
		return st
	}
	return SectionTextStyle{
		Font:       font.Font{Typeface: font.Typeface(builtinMonoFamily)},
		Size:       unit.Sp(14),
		LineHeight: unit.Sp(14 * 1.45),
		Scale:      1.45,
	}
}

// Label constructs a material.LabelStyle configured with the typeface, scaled
// text size, line height, and default text color of sec at the requested weight.
func (r *ResolvedTheme) Label(sec config.FontSection, weight font.Weight, txt string) material.LabelStyle {
	st := r.Section(sec)
	lbl := material.Label(r.Material, st.Size, txt)
	lbl.Font = st.Font
	lbl.Font.Weight = weight
	lbl.TextSize = st.Size
	lbl.LineHeight = st.LineHeight
	lbl.Color = r.Palette.Text
	lbl.Shaper = r.Shaper
	return lbl
}

// EditorColorScheme builds a gvcode syntax.ColorScheme from the active palette,
// registering styles for all 7 x86-64 syntax scopes.
func (r *ResolvedTheme) EditorColorScheme() gvsyntax.ColorScheme {
	p := r.Palette
	cs := gvsyntax.ColorScheme{
		Name:            p.Name,
		Foreground:      gvcolor.MakeColor(p.Text),
		Background:      gvcolor.MakeColor(p.EditorBg),
		SelectColor:     gvcolor.MakeColor(p.SelectionBg),
		LineColor:       gvcolor.MakeColor(config.ThinTint(p.ActiveLineBg, p.EditorBg)), // gvcode paints it over the gutter markers
		LineNumberColor: gvcolor.MakeColor(p.LineNum),
	}

	transparent := gvcolor.Color{}
	cs.AddStyle(ScopeMnemonic, gvsyntax.Bold, gvcolor.MakeColor(p.Mnemonic), transparent)
	cs.AddStyle(ScopeUnusualMnemonic, gvsyntax.Bold|gvsyntax.Underline, gvcolor.MakeColor(p.Warning), transparent)
	cs.AddStyle(ScopeRegister, 0, gvcolor.MakeColor(p.Register), transparent)
	cs.AddStyle(ScopeDirective, 0, gvcolor.MakeColor(p.Directive), transparent)
	cs.AddStyle(ScopeLabel, gvsyntax.Bold, gvcolor.MakeColor(p.Label), transparent)
	cs.AddStyle(ScopeNumber, 0, gvcolor.MakeColor(p.Number), transparent)
	cs.AddStyle(ScopeString, 0, gvcolor.MakeColor(p.String), transparent)
	cs.AddStyle(ScopeComment, gvsyntax.Italic, gvcolor.MakeColor(p.Comment), transparent)
	cs.AddStyle(ScopeHiddenAnchor, 0, gvcolor.MakeColor(color.NRGBA{R: 1, A: 0}), transparent)
	return cs
}

// ScopeForToken maps a headless x86-64 lang.TokenKind to its corresponding
// gvcode syntax.StyleScope, returning an empty scope for unrecognized kinds.
func ScopeForToken(k lang.TokenKind) gvsyntax.StyleScope {
	switch k {
	case lang.TokenMnemonic:
		return ScopeMnemonic
	case lang.TokenUnusualMnemonic:
		return ScopeUnusualMnemonic
	case lang.TokenRegister:
		return ScopeRegister
	case lang.TokenDirective:
		return ScopeDirective
	case lang.TokenLabel:
		return ScopeLabel
	case lang.TokenNumber:
		return ScopeNumber
	case lang.TokenString:
		return ScopeString
	case lang.TokenComment:
		return ScopeComment
	default:
		return ""
	}
}

// ScaleMetric returns m with both pixel densities multiplied by scale, so every
// unit.Dp and unit.Sp laid out under it grows together. UI scaling happens only
// here; callers must not scale sizes by hand as well. A non-finite or
// non-positive scale returns m unchanged.
func ScaleMetric(m unit.Metric, scale float32) unit.Metric {
	if scale <= 0 || math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) {
		return m
	}
	m.PxPerDp *= scale
	m.PxPerSp *= scale
	return m
}
