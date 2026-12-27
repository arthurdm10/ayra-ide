package config

import (
	"image/color"
	"math"
	"strings"
)

const (
	// darkLuminance separates dark backgrounds, on which white is more readable
	// than black, from light ones.
	darkLuminance = 0.18

	// minVSCodeAlpha is the least alpha that counts as a color: themes switch
	// an element off by making it transparent.
	minVSCodeAlpha = 0x10

	// minOpaqueTintAlpha is how translucent an opaque highlight becomes, so that
	// overlapping highlights all stay visible.
	minOpaqueTintAlpha = 0x80
)

// parseVSCodeColor parses #RGB, #RGBA, #RRGGBB and #RRGGBBAA. It reports false
// for anything else and for colors too transparent to be seen.
func parseVSCodeColor(s string) (color.NRGBA, bool) {
	hex, ok := strings.CutPrefix(strings.TrimSpace(s), "#")
	if !ok {
		return color.NRGBA{}, false
	}
	if len(hex) == 3 || len(hex) == 4 {
		var long strings.Builder
		for i := range len(hex) {
			long.WriteByte(hex[i])
			long.WriteByte(hex[i])
		}
		hex = long.String()
	}
	c, err := ParseHexColor(hex)
	return c, err == nil && c.A >= minVSCodeAlpha
}

// scopeTarget is a TextMate scope to look up. A theme's selector matches when it
// is the scope or a dotted prefix of it, but not one shorter than min.
type scopeTarget struct {
	scope, min string
}

// syntaxScopes lists, for each syntax key, the scopes that VS Code grammars use
// for something alike, the best first. Few themes know assembly scopes, so
// most lookups end in the general ones.
var syntaxScopes = map[string][]scopeTarget{
	"mnemonic": {{"keyword.mnemonic", "keyword"}, {"keyword.control", "keyword.control"}},
	"register": {
		{"variable.language.register", "variable.language"},
		{"constant.language.register", "constant.language"},
		{"variable.other", "variable"},
	},
	"directive": {
		{"keyword.control.directive", "keyword.control.directive"},
		{"meta.preprocessor", "meta.preprocessor"},
		{"storage.type", "storage"}, // before keyword, which mnemonics use
		{"keyword.control", "keyword"},
	},
	"label":   {{"entity.name.function", "entity.name.function"}, {"entity.name.type", "entity.name"}},
	"number":  {{"constant.numeric", "constant"}},
	"string":  {{"string.quoted", "string"}},
	"comment": {{"comment.line", "comment"}},
}

func (t scopeTarget) matches(selector string) bool {
	return len(selector) >= len(t.min) && (selector == t.scope || strings.HasPrefix(t.scope, selector+"."))
}

// convertVSCodeTheme maps a VS Code theme to the palette of Ayra, leaving ID and
// Name empty. uiTheme is the base that the extension's manifest declares, or "".
//
// Side bars and title bars of the opposite brightness to the editor are not
// taken over, because Ayra draws the same text color on all of them.
func convertVSCodeTheme(f vscodeThemeFile, uiTheme string) Palette {
	editorBg, text := vscodeDefaults(uiTheme, f.kind)
	if c, ok := parseVSCodeColor(f.colors["editor.background"]); ok {
		editorBg = over(c, editorBg)
	}
	isDark := func(c color.NRGBA) bool { return relativeLuminance(c) < darkLuminance }

	// raw returns the first of keys that the theme sets.
	raw := func(keys ...string) (color.NRGBA, bool) {
		for _, key := range keys {
			if c, ok := parseVSCodeColor(f.colors[key]); ok {
				return c, true
			}
		}
		return color.NRGBA{}, false
	}
	pick := func(fallback color.NRGBA, keys ...string) color.NRGBA {
		if c, ok := raw(keys...); ok {
			return over(c, editorBg)
		}
		return fallback
	}
	surface := func(shade float64, keys ...string) color.NRGBA {
		derived := mix(editorBg, text, shade)
		if c := pick(derived, keys...); isDark(c) == isDark(editorBg) {
			return c
		}
		return derived
	}
	tint := func(fallback color.NRGBA, alpha uint8, key string) color.NRGBA {
		if c, ok := raw(key); ok {
			return translucent(c, editorBg)
		}
		return withAlpha(fallback, alpha)
	}

	text = pick(text, "editor.foreground", "foreground")
	p := defaultPolarityPalette(isDark(editorBg))
	p.ID, p.Name, p.Dark = "", "", isDark(editorBg)
	p.EditorBg, p.Text = editorBg, text

	p.Bg = surface(.06, "activityBar.background", "sideBar.background")
	p.PanelBg = surface(.03, "sideBar.background", "panel.background")
	p.HeaderBg = surface(.08, "editorGroupHeader.tabsBackground", "titleBar.activeBackground")
	p.Border = pick(mix(editorBg, text, .2), "panel.border", "sideBar.border", "editorGroup.border", "widget.border")
	p.TextMuted = pick(mix(text, editorBg, .35), "descriptionForeground", "tab.inactiveForeground")
	p.LineNum = pick(p.TextMuted, "editorLineNumber.foreground")

	// The link color comes first: accents are drawn as text, for which button
	// backgrounds are often too dark.
	p.Accent = pick(p.Accent, "textLink.foreground", "button.background", "focusBorder")
	p.FocusRing = pick(p.Accent, "focusBorder")
	p.Success = pick(p.Success, "testing.iconPassed", "gitDecoration.untrackedResourceForeground", "terminal.ansiGreen")
	p.Warning = pick(p.Warning, "editorWarning.foreground", "list.warningForeground", "terminal.ansiYellow")
	p.Danger = pick(p.Danger, "editorError.foreground", "errorForeground", "terminal.ansiRed")

	p.SelectionBg = tint(p.Accent, 0x40, "editor.selectionBackground")
	p.ActiveLineBg = tint(text, 0x10, "editor.lineHighlightBackground")
	p.ActiveRIPBg = tint(p.Warning, 0x40, "editor.stackFrameHighlightBackground")
	p.BreakpointDot = pick(p.Danger, "debugIcon.breakpointForeground")
	p.RegChanged = p.Warning
	p.FlagOnBg, p.FlagOnFg = withAlpha(p.Success, 0x33), p.Success
	p.FlagOffBg, p.FlagOffFg = withAlpha(p.TextMuted, 0x1f), p.TextMuted

	rules := usableRules(f.rules)
	if len(rules) == 0 {
		return p
	}
	unscoped := text
	for _, r := range rules {
		if len(r.scopes) == 0 {
			unscoped = over(r.color, editorBg)
		}
	}
	for key, targets := range syntaxScopes {
		c := unscoped
		if found, ok := scopeColor(rules, targets); ok {
			c = over(found, editorBg)
		}
		*p.tokenPtr(key) = c
	}
	return p
}

// vscodeDefaults returns the editor colors VS Code uses when a theme sets none.
func vscodeDefaults(uiTheme, kind string) (background, text color.NRGBA) {
	white, black := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, color.NRGBA{A: 0xff}
	base := uiTheme
	if base == "" {
		base = kind
	}
	switch base {
	case "vs", "light", "hc-light", "hcLight":
		return white, black
	case "hc-black", "hc-dark", "hc", "hcDark":
		return black, white
	default:
		return color.NRGBA{R: 0x1e, G: 0x1e, B: 0x1e, A: 0xff}, color.NRGBA{R: 0xd4, G: 0xd4, B: 0xd4, A: 0xff}
	}
}

func withAlpha(c color.NRGBA, alpha uint8) color.NRGBA {
	c.A = alpha
	return c
}

// translucent returns a color that looks like c on bg. An opaque c gets the
// lowest alpha, from minOpaqueTintAlpha up, for which there is such a color.
func translucent(c, bg color.NRGBA) color.NRGBA {
	if c.A != 0xff {
		return c
	}
	for alpha := minOpaqueTintAlpha; alpha < 0xff; alpha++ {
		a := float64(alpha) / 0xff
		fits := true
		solve := func(want, under uint8) uint8 {
			v := math.Round((float64(want) - float64(under)*(1-a)) / a)
			fits = fits && v >= 0 && v <= 0xff
			return uint8(min(max(v, 0), 0xff))
		}
		out := color.NRGBA{R: solve(c.R, bg.R), G: solve(c.G, bg.G), B: solve(c.B, bg.B), A: uint8(alpha)}
		if fits {
			return out
		}
	}
	return c
}

type colorRule struct {
	scopes []string
	color  color.NRGBA
}

func usableRules(rules []vscodeTokenRule) []colorRule {
	var out []colorRule
	for _, r := range rules {
		if c, ok := parseVSCodeColor(r.foreground); ok {
			out = append(out, colorRule{r.scopes, c})
		}
	}
	return out
}

// scopeColor returns the color of the first target that a rule matches. The
// longest selector wins, then the later rule, as in VS Code.
func scopeColor(rules []colorRule, targets []scopeTarget) (color.NRGBA, bool) {
	for _, target := range targets {
		var found color.NRGBA
		longest := 0
		for _, r := range rules {
			for _, selector := range r.scopes {
				if len(selector) >= longest && target.matches(selector) {
					found, longest = r.color, len(selector)
				}
			}
		}
		if longest > 0 {
			return found, true
		}
	}
	return color.NRGBA{}, false
}
