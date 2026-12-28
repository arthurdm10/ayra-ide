package config

import (
	"cmp"
	json "encoding/json/v2"
	"fmt"
	"image/color"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	themeTokyoNight        = "tokyo-night"
	themeGruvboxDark       = "gruvbox-dark"
	themePaperLight        = "paper-light"
	themeHighContrastDark  = "high-contrast-dark"
	themeHighContrastLight = "high-contrast-light"
	themeCVDSafeDark       = "cvd-safe-dark"
	highContrastPrefix     = "high-contrast-"

	maxCustomThemeBytes = 1 << 20 // 1 MiB cap for custom theme JSON files
)

var builtinThemeIDs = []string{
	themeTokyoNight,
	themeGruvboxDark,
	themePaperLight,
	themeCVDSafeDark,
	themeHighContrastDark,
	themeHighContrastLight,
}

var paletteKeys = []string{
	"bg",
	"panel_bg",
	"header_bg",
	"editor_bg",
	"selection_bg",
	"active_line_bg",
	"border",
	"text",
	"text_muted",
	"line_num",
	"accent",
	"success",
	"warning",
	"danger",
	"reg_changed",
	"flag_on_bg",
	"flag_on_fg",
	"flag_off_bg",
	"flag_off_fg",
	"active_rip_bg",
	"breakpoint_dot",
	"focus_ring",
	"mnemonic",
	"register",
	"directive",
	"label",
	"number",
	"string",
	"comment",
}

// paletteKeyNames holds the display name of every key in paletteKeys.
var paletteKeyNames = map[string]string{
	"bg":             "Background",
	"panel_bg":       "Panel Background",
	"header_bg":      "Header Background",
	"editor_bg":      "Editor Background",
	"selection_bg":   "Selection",
	"active_line_bg": "Active Line",
	"border":         "Border",
	"text":           "Text",
	"text_muted":     "Muted Text",
	"line_num":       "Line Numbers",
	"accent":         "Accent",
	"success":        "Success",
	"warning":        "Warning",
	"danger":         "Danger",
	"reg_changed":    "Changed Register",
	"flag_on_bg":     "Set Flag Background",
	"flag_on_fg":     "Set Flag Text",
	"flag_off_bg":    "Clear Flag Background",
	"flag_off_fg":    "Clear Flag Text",
	"active_rip_bg":  "Current Instruction",
	"breakpoint_dot": "Breakpoint Dot",
	"focus_ring":     "Focus Ring",
	"mnemonic":       "Mnemonic",
	"register":       "Register",
	"directive":      "Directive",
	"label":          "Label",
	"number":         "Number",
	"string":         "String",
	"comment":        "Comment",
}

// Palette holds all headless color tokens used across IDE chrome, accessibility
// indicators, debugger state, and x86-64 syntax highlighting.
type Palette struct {
	ID   string
	Name string
	Dark bool

	// Chrome & surfaces
	Bg           color.NRGBA
	PanelBg      color.NRGBA
	HeaderBg     color.NRGBA
	EditorBg     color.NRGBA
	SelectionBg  color.NRGBA
	ActiveLineBg color.NRGBA
	Border       color.NRGBA

	// Text
	Text      color.NRGBA
	TextMuted color.NRGBA
	LineNum   color.NRGBA

	// Semantic & accessibility
	Accent        color.NRGBA
	Success       color.NRGBA
	Warning       color.NRGBA
	Danger        color.NRGBA
	RegChanged    color.NRGBA
	FlagOnBg      color.NRGBA
	FlagOnFg      color.NRGBA
	FlagOffBg     color.NRGBA
	FlagOffFg     color.NRGBA
	ActiveRIPBg   color.NRGBA
	BreakpointDot color.NRGBA
	FocusRing     color.NRGBA

	// Syntax
	Mnemonic  color.NRGBA
	Register  color.NRGBA
	Directive color.NRGBA
	Label     color.NRGBA
	Number    color.NRGBA
	String    color.NRGBA
	Comment   color.NRGBA
}

// TutorialHighlight returns the translucent accent tint used behind lines
// highlighted by the active tutorial step.
func (p Palette) TutorialHighlight() color.NRGBA {
	return color.NRGBA{R: p.Accent.R, G: p.Accent.G, B: p.Accent.B, A: 40}
}

// CustomThemeFile defines the on-disk JSON schema for user themes stored under
// the configuration themes directory.
//
// Base optionally names a built-in preset (such as "tokyo-night" or
// "paper-light") from which unset color tokens inherit. When Base is omitted
// or unrecognized, inheritance defaults to "tokyo-night" if Dark is true or
// "paper-light" otherwise.
type CustomThemeFile struct {
	Name   string            `json:"name"`
	Dark   bool              `json:"dark"`
	Base   string            `json:"base,omitempty"`
	Colors map[string]string `json:"colors"`
}

// BuiltinPalette looks up one of the 6 built-in IDE theme presets by canonical ID.
// It returns false when id does not match a built-in preset.
func BuiltinPalette(id string) (Palette, bool) {
	switch id {
	case themeTokyoNight:
		return tokyoNightPalette(), true
	case themeGruvboxDark:
		return gruvboxDarkPalette(), true
	case themePaperLight:
		return paperLightPalette(), true
	case themeCVDSafeDark:
		return cvdSafeDarkPalette(), true
	case themeHighContrastDark:
		return highContrastDarkPalette(), true
	case themeHighContrastLight:
		return highContrastLightPalette(), true
	default:
		return Palette{}, false
	}
}

// ListThemes returns the 6 built-in theme IDs in canonical display order
// followed by sorted, deduplicated custom theme IDs discovered from *.json
// files in themesDir. Missing or unreadable directories are silently ignored.
func ListThemes(themesDir string) []string {
	out := slices.Clone(builtinThemeIDs)
	if strings.TrimSpace(themesDir) == "" {
		return out
	}

	entries, err := os.ReadDir(filepath.Clean(themesDir))
	if err != nil {
		return out
	}

	var custom []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		stem, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !isSafeThemeID(stem) || slices.Contains(builtinThemeIDs, stem) {
			continue
		}
		custom = append(custom, stem)
	}
	slices.Sort(custom)
	custom = slices.Compact(custom)
	return append(out, custom...)
}

// ThemeInfo identifies a selectable theme and how to show it to the user.
type ThemeInfo struct {
	ID   string
	Name string
}

// ListThemeInfo returns the themes of ListThemes, in the same order, with
// names that are unique, so a user can tell any two apart: a shared name gets
// the ID appended. A custom theme with no usable name is named by its ID.
//
// It reads every custom theme file, so do not call it on the UI goroutine;
// an empty themesDir gives the built-ins without touching the disk.
func ListThemeInfo(themesDir string) []ThemeInfo {
	ids := ListThemes(themesDir)
	out := make([]ThemeInfo, len(ids))
	uses := make(map[string]int, len(ids))
	for i, id := range ids {
		pal, ok := BuiltinPalette(id)
		if !ok {
			pal, _ = loadCustomPalette(id, themesDir)
		}
		name := id
		if pal.ID == id { // else the file is unusable and pal is the fallback
			name = pal.Name
		}
		out[i] = ThemeInfo{ID: id, Name: name}
		uses[name]++
	}
	for i, t := range out {
		if uses[t.Name] > 1 {
			out[i].Name = t.Name + " (" + t.ID + ")"
		}
	}
	return out
}

// PaletteKeyName returns the display name of a palette token, or key itself
// when it is not one of PaletteKeys.
func PaletteKeyName(key string) string {
	return cmp.Or(paletteKeyNames[key], key)
}

// PaletteKeys returns all 29 supported snake_case palette token names in
// canonical order. A fresh slice is returned so callers cannot mutate package state.
func PaletteKeys() []string {
	return slices.Clone(paletteKeys)
}

// ResolvePalette resolves the active Palette for cfg from built-in presets or
// custom JSON files in themesDir, applies high-contrast substitution when
// requested, and merges cfg.ThemeOverrides in deterministic key order.
//
// Invalid theme IDs, unreadable/malformed custom theme files, unknown token
// keys, and malformed hex strings never abort resolution; they append
// human-readable warnings and fall back cleanly.
//
// It may read a file; the UI goroutine uses ThemePalette.Resolve instead.
func ResolvePalette(cfg Config, themesDir string) (Palette, []string) {
	return LoadTheme(cfg.Theme, themesDir).Resolve(cfg)
}

// ThemePalette is a theme as its file or the built-in presets define it, before
// the settings that change colors. It is not modified once loaded.
type ThemePalette struct {
	Palette  Palette
	Warnings []string // what was wrong with the file
}

// IsBuiltinTheme reports whether LoadTheme needs no file for id.
func IsBuiltinTheme(id string) bool {
	_, ok := BuiltinPalette(cmp.Or(strings.TrimSpace(id), defaultThemeName))
	return ok
}

// LoadTheme returns the theme id, the default one for "". For a custom theme it
// reads a file in themesDir, so do not call it on the UI goroutine; one that
// cannot be used gives the default theme and a warning.
func LoadTheme(id, themesDir string) *ThemePalette {
	id = cmp.Or(strings.TrimSpace(id), defaultThemeName)
	if pal, ok := BuiltinPalette(id); ok {
		return &ThemePalette{Palette: pal}
	}
	pal, warnings := loadCustomPalette(id, themesDir)
	return &ThemePalette{Palette: pal, Warnings: warnings}
}

// Equal reports whether t and o give the same colors and warnings.
func (t *ThemePalette) Equal(o *ThemePalette) bool {
	return t.Palette == o.Palette && slices.Equal(t.Warnings, o.Warnings)
}

// Resolve applies the high-contrast setting and the theme overrides of cfg, as
// ResolvePalette does. It ignores cfg.Theme.
func (t *ThemePalette) Resolve(cfg Config) (Palette, []string) {
	pal, warnings := t.Palette, slices.Clone(t.Warnings)

	if cfg.Accessibility.HighContrast && !strings.HasPrefix(pal.ID, highContrastPrefix) {
		if pal.Dark {
			pal = highContrastDarkPalette()
		} else {
			pal = highContrastLightPalette()
		}
	}

	if len(cfg.ThemeOverrides) > 0 {
		warnings = append(warnings, applyTokenOverrides(&pal, cfg.ThemeOverrides, "theme_overrides")...)
	}

	return pal, warnings
}

// TokenHex returns the formatted hex string (#rrggbb or #rrggbbaa) for the
// named palette token, or an empty string if key is unrecognized.
func (p Palette) TokenHex(key string) string {
	ptr := p.tokenPtr(key)
	if ptr == nil {
		return ""
	}
	return FormatHexColor(*ptr)
}

// ParseHexColor parses a 6-digit (RRGGBB) or 8-digit (RRGGBBAA) hexadecimal
// color string with an optional leading '#'. Six-digit colors default to opaque
// alpha (0xff).
func ParseHexColor(s string) (color.NRGBA, error) {
	hex := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(hex) != 6 && len(hex) != 8 {
		return color.NRGBA{}, fmt.Errorf("invalid hex color %q: expected 6 or 8 hex digits", s)
	}

	r, ok := parseHexByte(hex[0], hex[1])
	if !ok {
		return color.NRGBA{}, fmt.Errorf("invalid hex color %q: bad red channel", s)
	}
	g, ok := parseHexByte(hex[2], hex[3])
	if !ok {
		return color.NRGBA{}, fmt.Errorf("invalid hex color %q: bad green channel", s)
	}
	b, ok := parseHexByte(hex[4], hex[5])
	if !ok {
		return color.NRGBA{}, fmt.Errorf("invalid hex color %q: bad blue channel", s)
	}

	a := uint8(0xff)
	if len(hex) == 8 {
		a, ok = parseHexByte(hex[6], hex[7])
		if !ok {
			return color.NRGBA{}, fmt.Errorf("invalid hex color %q: bad alpha channel", s)
		}
	}
	return color.NRGBA{R: r, G: g, B: b, A: a}, nil
}

// FormatHexColor encodes c as lowercase #rrggbb when fully opaque (A == 0xff),
// or #rrggbbaa when translucent.
func FormatHexColor(c color.NRGBA) string {
	if c.A == 0xff {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}

func loadCustomPalette(themeID, themesDir string) (Palette, []string) {
	if !isSafeThemeID(themeID) {
		return tokyoNightPalette(), []string{
			fmt.Sprintf("invalid theme id %q; falling back to %s", themeID, defaultThemeName),
		}
	}
	if strings.TrimSpace(themesDir) == "" {
		return tokyoNightPalette(), []string{
			fmt.Sprintf("custom theme %q unavailable (no themes directory); falling back to %s", themeID, defaultThemeName),
		}
	}

	data, readErr := readCustomThemeFile(themesDir, themeID)
	if readErr != nil {
		return tokyoNightPalette(), []string{
			fmt.Sprintf("failed to read theme %q (%v); falling back to %s", themeID, readErr, defaultThemeName),
		}
	}

	var file CustomThemeFile
	if err := json.Unmarshal(data, &file); err != nil {
		return tokyoNightPalette(), []string{
			fmt.Sprintf("failed to parse theme %q (%v); falling back to %s", themeID, err, defaultThemeName),
		}
	}

	var warnings []string
	var pal Palette
	if baseID := strings.TrimSpace(file.Base); baseID != "" {
		if basePal, ok := BuiltinPalette(baseID); ok {
			pal = basePal
		} else {
			warnings = append(warnings, fmt.Sprintf("unknown base theme %q in theme %q; using default polarity base", baseID, themeID))
			pal = defaultPolarityPalette(file.Dark)
		}
	} else {
		pal = defaultPolarityPalette(file.Dark)
	}

	pal.ID = themeID
	pal.Name = cmp.Or(strings.TrimSpace(file.Name), themeID)
	pal.Dark = file.Dark

	if len(file.Colors) > 0 {
		warnings = append(warnings, applyTokenOverrides(&pal, file.Colors, "theme "+themeID)...)
	}
	return pal, warnings
}

func readCustomThemeFile(themesDir, themeID string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Clean(themesDir))
	if err != nil {
		return nil, fmt.Errorf("open themes directory: %w", err)
	}
	defer func() { _ = root.Close() }()

	return readRootFile(root, themeID+".json")
}

func defaultPolarityPalette(dark bool) Palette {
	if dark {
		return tokyoNightPalette()
	}
	return paperLightPalette()
}

func applyTokenOverrides(pal *Palette, overrides map[string]string, source string) []string {
	var warnings []string
	for _, key := range slices.Sorted(maps.Keys(overrides)) {
		ptr := pal.tokenPtr(key)
		if ptr == nil {
			warnings = append(warnings, fmt.Sprintf("unknown color token %q in %s", key, source))
			continue
		}
		c, err := ParseHexColor(overrides[key])
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("invalid color for token %q in %s: %v", key, source, err))
			continue
		}
		*ptr = c
	}
	return warnings
}

func (p *Palette) tokenPtr(key string) *color.NRGBA {
	switch key {
	case "bg":
		return &p.Bg
	case "panel_bg":
		return &p.PanelBg
	case "header_bg":
		return &p.HeaderBg
	case "editor_bg":
		return &p.EditorBg
	case "selection_bg":
		return &p.SelectionBg
	case "active_line_bg":
		return &p.ActiveLineBg
	case "border":
		return &p.Border
	case "text":
		return &p.Text
	case "text_muted":
		return &p.TextMuted
	case "line_num":
		return &p.LineNum
	case "accent":
		return &p.Accent
	case "success":
		return &p.Success
	case "warning":
		return &p.Warning
	case "danger":
		return &p.Danger
	case "reg_changed":
		return &p.RegChanged
	case "flag_on_bg":
		return &p.FlagOnBg
	case "flag_on_fg":
		return &p.FlagOnFg
	case "flag_off_bg":
		return &p.FlagOffBg
	case "flag_off_fg":
		return &p.FlagOffFg
	case "active_rip_bg":
		return &p.ActiveRIPBg
	case "breakpoint_dot":
		return &p.BreakpointDot
	case "focus_ring":
		return &p.FocusRing
	case "mnemonic":
		return &p.Mnemonic
	case "register":
		return &p.Register
	case "directive":
		return &p.Directive
	case "label":
		return &p.Label
	case "number":
		return &p.Number
	case "string":
		return &p.String
	case "comment":
		return &p.Comment
	default:
		return nil
	}
}

func isSafeThemeID(id string) bool {
	if id == "" {
		return false
	}
	for i := range len(id) {
		c := id[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func parseHexByte(hi, lo byte) (uint8, bool) {
	h, ok1 := parseHexNibble(hi)
	l, ok2 := parseHexNibble(lo)
	if !ok1 || !ok2 {
		return 0, false
	}
	return (h << 4) | l, true
}

func parseHexNibble(b byte) (uint8, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func rgb(r, g, b uint8) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: 0xff}
}

func rgba(r, g, b, a uint8) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: a}
}

func tokyoNightPalette() Palette {
	return Palette{
		ID:            themeTokyoNight,
		Name:          "Tokyo Night",
		Dark:          true,
		Bg:            rgb(0x16, 0x16, 0x1e),
		PanelBg:       rgb(0x1a, 0x1b, 0x26),
		HeaderBg:      rgb(0x1f, 0x23, 0x35),
		EditorBg:      rgb(0x1a, 0x1b, 0x26),
		SelectionBg:   rgba(0x33, 0x46, 0x7c, 0xc0),
		ActiveLineBg:  rgba(0x29, 0x2e, 0x42, 0x90),
		Border:        rgb(0x29, 0x2e, 0x42),
		Text:          rgb(0xc0, 0xca, 0xf5),
		TextMuted:     rgb(0x82, 0x89, 0xa8),
		LineNum:       rgb(0x7e, 0x83, 0x98),
		Accent:        rgb(0x7a, 0xa2, 0xf7),
		Success:       rgb(0x9e, 0xce, 0x6a),
		Warning:       rgb(0xe0, 0xaf, 0x68),
		Danger:        rgb(0xf7, 0x76, 0x8e),
		RegChanged:    rgb(0xff, 0x9e, 0x64),
		FlagOnBg:      rgba(0x9e, 0xce, 0x6a, 0x35),
		FlagOnFg:      rgb(0x9e, 0xce, 0x6a),
		FlagOffBg:     rgb(0x24, 0x28, 0x3b),
		FlagOffFg:     rgb(0x89, 0x8f, 0xac),
		ActiveRIPBg:   rgba(0xe0, 0xaf, 0x68, 0x38),
		BreakpointDot: rgb(0xf7, 0x76, 0x8e),
		FocusRing:     rgb(0x7a, 0xa2, 0xf7),
		Mnemonic:      rgb(0x7a, 0xa2, 0xf7),
		Register:      rgb(0xf7, 0x76, 0x8e),
		Directive:     rgb(0xbb, 0x9a, 0xf7),
		Label:         rgb(0xe0, 0xaf, 0x68),
		Number:        rgb(0xff, 0x9e, 0x64),
		String:        rgb(0x9e, 0xce, 0x6a),
		Comment:       rgb(0x85, 0x8c, 0xaa),
	}
}

func gruvboxDarkPalette() Palette {
	return Palette{
		ID:            themeGruvboxDark,
		Name:          "Gruvbox Dark",
		Dark:          true,
		Bg:            rgb(0x1d, 0x20, 0x21),
		PanelBg:       rgb(0x28, 0x28, 0x28),
		HeaderBg:      rgb(0x32, 0x30, 0x2f),
		EditorBg:      rgb(0x28, 0x28, 0x28),
		SelectionBg:   rgba(0x50, 0x49, 0x45, 0xd0),
		ActiveLineBg:  rgba(0x3c, 0x38, 0x36, 0x90),
		Border:        rgb(0x3c, 0x38, 0x36),
		Text:          rgb(0xeb, 0xdb, 0xb2),
		TextMuted:     rgb(0xa2, 0x96, 0x89),
		LineNum:       rgb(0x94, 0x8d, 0x87),
		Accent:        rgb(0x83, 0xa5, 0x98),
		Success:       rgb(0xb8, 0xbb, 0x26),
		Warning:       rgb(0xfa, 0xbd, 0x2f),
		Danger:        rgb(0xfc, 0x7a, 0x6b),
		RegChanged:    rgb(0xfe, 0x80, 0x19),
		FlagOnBg:      rgba(0xb8, 0xbb, 0x26, 0x35),
		FlagOnFg:      rgb(0xb8, 0xbb, 0x26),
		FlagOffBg:     rgb(0x32, 0x30, 0x2f),
		FlagOffFg:     rgb(0x9f, 0x96, 0x8e),
		ActiveRIPBg:   rgba(0xfa, 0xbd, 0x2f, 0x38),
		BreakpointDot: rgb(0xfc, 0x7a, 0x6b),
		FocusRing:     rgb(0xfa, 0xbd, 0x2f),
		Mnemonic:      rgb(0x83, 0xa5, 0x98),
		Register:      rgb(0xfc, 0x6a, 0x59),
		Directive:     rgb(0xd3, 0x86, 0x9b),
		Label:         rgb(0xfa, 0xbd, 0x2f),
		Number:        rgb(0xfe, 0x80, 0x19),
		String:        rgb(0xb8, 0xbb, 0x26),
		Comment:       rgb(0xa3, 0x97, 0x8a),
	}
}

func paperLightPalette() Palette {
	return Palette{
		ID:            themePaperLight,
		Name:          "Paper Light",
		Dark:          false,
		Bg:            rgb(0xf3, 0xf4, 0xf6),
		PanelBg:       rgb(0xff, 0xff, 0xff),
		HeaderBg:      rgb(0xea, 0xec, 0xf0),
		EditorBg:      rgb(0xff, 0xff, 0xff),
		SelectionBg:   rgba(0x3b, 0x82, 0xf6, 0x35),
		ActiveLineBg:  rgba(0xe5, 0xe7, 0xeb, 0x90),
		Border:        rgb(0xd1, 0xd5, 0xdb),
		Text:          rgb(0x1f, 0x29, 0x37),
		TextMuted:     rgb(0x65, 0x6b, 0x78),
		LineNum:       rgb(0x72, 0x77, 0x80),
		Accent:        rgb(0x24, 0x61, 0xe6),
		Success:       rgb(0x11, 0x7a, 0x38),
		Warning:       rgb(0xa1, 0x58, 0x04),
		Danger:        rgb(0xcf, 0x24, 0x24),
		RegChanged:    rgb(0x9f, 0x56, 0x04),
		FlagOnBg:      rgba(0x16, 0xa3, 0x4a, 0x25),
		FlagOnFg:      rgb(0x14, 0x7c, 0x3b),
		FlagOffBg:     rgb(0xf3, 0xf4, 0xf6),
		FlagOffFg:     rgb(0x6c, 0x70, 0x79),
		ActiveRIPBg:   rgba(0xf5, 0x9e, 0x0b, 0x30),
		BreakpointDot: rgb(0xdc, 0x26, 0x26),
		FocusRing:     rgb(0x1d, 0x4e, 0xd8),
		Mnemonic:      rgb(0x21, 0x5b, 0xde),
		Register:      rgb(0xcb, 0x22, 0x22),
		Directive:     rgb(0x7c, 0x3a, 0xed),
		Label:         rgb(0xa8, 0x4c, 0x06),
		Number:        rgb(0xc2, 0x41, 0x0c),
		String:        rgb(0x15, 0x7d, 0x3c),
		Comment:       rgb(0x67, 0x6d, 0x7b),
	}
}

func highContrastDarkPalette() Palette {
	return Palette{
		ID:            themeHighContrastDark,
		Name:          "High Contrast Dark",
		Dark:          true,
		Bg:            rgb(0x00, 0x00, 0x00),
		PanelBg:       rgb(0x0a, 0x0a, 0x0a),
		HeaderBg:      rgb(0x14, 0x14, 0x14),
		EditorBg:      rgb(0x00, 0x00, 0x00),
		SelectionBg:   rgba(0x00, 0x78, 0xd4, 0xaa),
		ActiveLineBg:  rgba(0x26, 0x26, 0x26, 0xd0),
		Border:        rgb(0x8c, 0x8c, 0x8c),
		Text:          rgb(0xff, 0xff, 0xff),
		TextMuted:     rgb(0xd4, 0xd4, 0xd4),
		LineNum:       rgb(0xb8, 0xb8, 0xb8),
		Accent:        rgb(0x4f, 0xc3, 0xff),
		Success:       rgb(0x52, 0xff, 0x7a),
		Warning:       rgb(0xff, 0xd8, 0x4d),
		Danger:        rgb(0xff, 0x86, 0x94),
		RegChanged:    rgb(0xff, 0xb0, 0x3b),
		FlagOnBg:      rgb(0x0b, 0x4f, 0x22),
		FlagOnFg:      rgb(0x7d, 0xff, 0x9b),
		FlagOffBg:     rgb(0x1c, 0x1c, 0x1c),
		FlagOffFg:     rgb(0xd4, 0xd4, 0xd4),
		ActiveRIPBg:   rgba(0xff, 0xd8, 0x4d, 0x50),
		BreakpointDot: rgb(0xff, 0x86, 0x96),
		FocusRing:     rgb(0xff, 0xea, 0x00),
		Mnemonic:      rgb(0x5c, 0xc8, 0xff),
		Register:      rgb(0xff, 0x83, 0x98),
		Directive:     rgb(0xd8, 0x9c, 0xff),
		Label:         rgb(0xff, 0xe0, 0x66),
		Number:        rgb(0xff, 0xb8, 0x5c),
		String:        rgb(0x66, 0xff, 0x8c),
		Comment:       rgb(0xb3, 0xc7, 0xb3),
	}
}

func highContrastLightPalette() Palette {
	return Palette{
		ID:            themeHighContrastLight,
		Name:          "High Contrast Light",
		Dark:          false,
		Bg:            rgb(0xf5, 0xf5, 0xf5),
		PanelBg:       rgb(0xff, 0xff, 0xff),
		HeaderBg:      rgb(0xe8, 0xe8, 0xe8),
		EditorBg:      rgb(0xff, 0xff, 0xff),
		SelectionBg:   rgba(0x00, 0x5f, 0xcc, 0x40),
		ActiveLineBg:  rgba(0xd9, 0xe6, 0xf7, 0x90),
		Border:        rgb(0x33, 0x33, 0x33),
		Text:          rgb(0x00, 0x00, 0x00),
		TextMuted:     rgb(0x26, 0x26, 0x26),
		LineNum:       rgb(0x40, 0x40, 0x40),
		Accent:        rgb(0x00, 0x3d, 0xb3),
		Success:       rgb(0x00, 0x59, 0x1e),
		Warning:       rgb(0x77, 0x3c, 0x00),
		Danger:        rgb(0x9c, 0x00, 0x17),
		RegChanged:    rgb(0x7e, 0x31, 0x00),
		FlagOnBg:      rgb(0xc7, 0xf2, 0xd4),
		FlagOnFg:      rgb(0x00, 0x4d, 0x1a),
		FlagOffBg:     rgb(0xe8, 0xe8, 0xe8),
		FlagOffFg:     rgb(0x26, 0x26, 0x26),
		ActiveRIPBg:   rgba(0xff, 0xc4, 0x00, 0x55),
		BreakpointDot: rgb(0xb3, 0x00, 0x1b),
		FocusRing:     rgb(0x00, 0x33, 0xcc),
		Mnemonic:      rgb(0x00, 0x33, 0xaa),
		Register:      rgb(0x96, 0x00, 0x1a),
		Directive:     rgb(0x5a, 0x00, 0x9e),
		Label:         rgb(0x75, 0x37, 0x00),
		Number:        rgb(0x8c, 0x2d, 0x00),
		String:        rgb(0x00, 0x5e, 0x1f),
		Comment:       rgb(0x33, 0x4d, 0x33),
	}
}

// cvdSafeDarkPalette is a dark theme built from the Okabe-Ito hues. Success is
// blue and Warning/Danger sit on separate lightness steps, so the
// meaning-bearing pairs stay distinguishable under protanopia, deuteranopia
// and tritanopia (verified by TestCVDSafeThemeDistinguishable).
func cvdSafeDarkPalette() Palette {
	return Palette{
		ID:            themeCVDSafeDark,
		Name:          "CVD Safe Dark",
		Dark:          true,
		Bg:            rgb(0x0a, 0x0c, 0x10),
		PanelBg:       rgb(0x10, 0x13, 0x1a),
		HeaderBg:      rgb(0x18, 0x1c, 0x26),
		EditorBg:      rgb(0x0e, 0x11, 0x17),
		SelectionBg:   rgba(0x2b, 0x4a, 0x7a, 0xc0),
		ActiveLineBg:  rgba(0x1e, 0x24, 0x30, 0x90),
		Border:        rgb(0x2e, 0x35, 0x44),
		Text:          rgb(0xe8, 0xec, 0xf2),
		TextMuted:     rgb(0xa3, 0xac, 0xba),
		LineNum:       rgb(0x98, 0xa1, 0xb0),
		Accent:        rgb(0x8e, 0xc5, 0xff),
		Success:       rgb(0x56, 0xb4, 0xe9),
		Warning:       rgb(0xf0, 0xe4, 0x42),
		Danger:        rgb(0xff, 0x6f, 0x3c),
		RegChanged:    rgb(0xff, 0xb0, 0x00),
		FlagOnBg:      rgba(0x56, 0xb4, 0xe9, 0x60),
		FlagOnFg:      rgb(0xf0, 0xf6, 0xfb),
		FlagOffBg:     rgb(0x1a, 0x1e, 0x28),
		FlagOffFg:     rgb(0xa3, 0xac, 0xba),
		ActiveRIPBg:   rgba(0xf0, 0xe4, 0x42, 0x38),
		BreakpointDot: rgb(0xff, 0x6f, 0x3c),
		FocusRing:     rgb(0xf0, 0xe4, 0x42),
		Mnemonic:      rgb(0x56, 0xb4, 0xe9),
		Register:      rgb(0xff, 0x8a, 0x5c),
		Directive:     rgb(0xe3, 0x9a, 0xc4),
		Label:         rgb(0xf0, 0xe4, 0x42),
		Number:        rgb(0xff, 0xb0, 0x00),
		String:        rgb(0x7f, 0xd1, 0xb9),
		Comment:       rgb(0x8d, 0x97, 0xa8),
	}
}
