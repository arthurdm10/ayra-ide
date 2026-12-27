package config

import (
	"image/color"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func rule(foreground string, scopes ...string) vscodeTokenRule {
	return vscodeTokenRule{scopes: scopes, foreground: foreground}
}

func TestParseVSCodeColor(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"#abc": "#aabbcc", "#abcd": "#aabbccdd", "#A1b2C3": "#a1b2c3", "#11223344": "#11223344"} {
		c, ok := parseVSCodeColor(in)
		assert.True(t, ok, in)
		assert.Equal(t, want, FormatHexColor(c), in)
	}
	for _, in := range []string{"", "red", "#12345", "#00000000", "#ffffff0f", "abc", "#ggg", "#é1"} {
		_, ok := parseVSCodeColor(in)
		assert.False(t, ok, in)
	}
}

func TestConvertVSCodeThemeMapsColors(t *testing.T) {
	t.Parallel()
	p := convertVSCodeTheme(vscodeThemeFile{
		colors: map[string]string{
			"editor.background":                    "#101010",
			"editor.foreground":                    "#f0f0f0",
			"foreground":                           "#ff00ff",
			"activityBar.background":               "#111111",
			"sideBar.background":                   "#121212",
			"panel.background":                     "#ff00ff",
			"editorGroupHeader.tabsBackground":     "#131313",
			"titleBar.activeBackground":            "#ff00ff",
			"panel.border":                         "#141414",
			"descriptionForeground":                "#a1a1a1",
			"editorLineNumber.foreground":          "#a2a2a2",
			"editor.selectionBackground":           "#11223344",
			"editor.lineHighlightBackground":       "#22334455",
			"textLink.foreground":                  "#a30000",
			"focusBorder":                          "#a40000",
			"testing.iconPassed":                   "#a50000",
			"editorWarning.foreground":             "#a60000",
			"editorError.foreground":               "#a70000",
			"editor.stackFrameHighlightBackground": "#33445566",
			"debugIcon.breakpointForeground":       "#a80000",
		},
		rules: []vscodeTokenRule{
			rule("#b10000", "keyword"),
			rule("#b20000", "variable.language"),
			rule("#b30000", "storage"),
			rule("#b40000", "entity.name.function"),
			rule("#b50000", "constant.numeric"),
			rule("#b60000", "string"),
			rule("#b70000", "comment"),
		},
	}, "vs-dark")

	want := map[string]string{
		"editor_bg": "#101010", "text": "#f0f0f0", "bg": "#111111", "panel_bg": "#121212", "header_bg": "#131313",
		"border": "#141414", "text_muted": "#a1a1a1", "line_num": "#a2a2a2", "selection_bg": "#11223344",
		"active_line_bg": "#22334455", "accent": "#a30000", "focus_ring": "#a40000", "success": "#a50000",
		"warning": "#a60000", "danger": "#a70000", "active_rip_bg": "#33445566", "breakpoint_dot": "#a80000",
		"reg_changed": "#a60000", "flag_on_bg": "#a5000033", "flag_on_fg": "#a50000", "flag_off_bg": "#a1a1a11f",
		"flag_off_fg": "#a1a1a1", "mnemonic": "#b10000", "register": "#b20000", "directive": "#b30000",
		"label": "#b40000", "number": "#b50000", "string": "#b60000", "comment": "#b70000",
	}
	require.Len(t, want, len(paletteKeys))
	for _, key := range paletteKeys {
		assert.Equal(t, want[key], p.TokenHex(key), key)
	}
	assert.True(t, p.Dark)
	assert.Empty(t, p.ID)
	assert.Empty(t, p.Name)
}

func TestConvertVSCodeThemeFallbacks(t *testing.T) {
	t.Parallel()
	p := convertVSCodeTheme(vscodeThemeFile{colors: map[string]string{"editor.background": "#101010", "foreground": "#f0f0f0"}}, "vs-dark")
	e, fg, base := mustColor(t, "#101010"), mustColor(t, "#f0f0f0"), tokyoNightPalette()
	alpha := func(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

	want := base
	want.ID, want.Name = "", ""
	want.EditorBg, want.Text = e, fg
	want.Bg, want.PanelBg, want.HeaderBg = mix(e, fg, .06), mix(e, fg, .03), mix(e, fg, .08)
	want.Border, want.TextMuted = mix(e, fg, .2), mix(fg, e, .35)
	want.LineNum = want.TextMuted
	want.SelectionBg, want.ActiveLineBg = alpha(base.Accent, 0x40), alpha(fg, 0x10)
	want.FocusRing, want.RegChanged = base.Accent, base.Warning
	want.ActiveRIPBg, want.BreakpointDot = alpha(base.Warning, 0x40), base.Danger
	want.FlagOnBg, want.FlagOnFg = alpha(base.Success, 0x33), base.Success
	want.FlagOffBg, want.FlagOffFg = alpha(want.TextMuted, 0x1f), want.TextMuted
	for _, key := range paletteKeys {
		assert.Equal(t, want.TokenHex(key), p.TokenHex(key), key)
	}
}

func TestConvertVSCodeThemeDefaults(t *testing.T) {
	t.Parallel()
	tests := []struct{ uiTheme, kind, bg, text string }{
		{"vs-dark", "", "#1e1e1e", "#d4d4d4"},
		{"vs", "", "#ffffff", "#000000"},
		{"vs", "dark", "#ffffff", "#000000"},
		{"hc-black", "", "#000000", "#ffffff"},
		{"hc-light", "", "#ffffff", "#000000"},
		{"", "light", "#ffffff", "#000000"},
		{"", "hcLight", "#ffffff", "#000000"},
		{"", "hc-dark", "#000000", "#ffffff"},
		{"", "", "#1e1e1e", "#d4d4d4"},
	}
	for _, tt := range tests {
		p := convertVSCodeTheme(vscodeThemeFile{kind: tt.kind}, tt.uiTheme)
		assert.Equal(t, []string{tt.bg, tt.text}, []string{p.TokenHex("editor_bg"), p.TokenHex("text")}, "%+v", tt)
		assert.Equal(t, tt.bg != "#ffffff", p.Dark, "%+v", tt)
	}
}

func TestConvertVSCodeThemeIgnoresWrongType(t *testing.T) {
	t.Parallel()
	p := convertVSCodeTheme(vscodeThemeFile{kind: "dark", colors: map[string]string{"editor.background": "#e6e7ed", "editor.foreground": "#343b59"}}, "vs")
	assert.False(t, p.Dark)
	assert.Equal(t, paperLightPalette().Accent, p.Accent, "unset colors come from the light base")
}

func TestConvertVSCodeThemeReplacesDarkSidebar(t *testing.T) {
	t.Parallel()
	p := convertVSCodeTheme(vscodeThemeFile{colors: map[string]string{
		"editor.background": "#ffffff", "editor.foreground": "#000000", "sideBar.background": "#1f1f1f",
	}}, "vs")
	assert.Equal(t, mix(p.EditorBg, p.Text, .03), p.PanelBg)
	assert.Equal(t, mix(p.EditorBg, p.Text, .06), p.Bg)
}

func TestConvertVSCodeThemeTransparentFocusBorder(t *testing.T) {
	t.Parallel()
	p := convertVSCodeTheme(vscodeThemeFile{colors: map[string]string{"focusBorder": "#00000000", "textLink.foreground": "#4080ff"}}, "vs-dark")
	assert.Equal(t, "#4080ff", p.TokenHex("focus_ring"))
}

func TestConvertVSCodeThemeFlattens(t *testing.T) {
	t.Parallel()
	p := convertVSCodeTheme(vscodeThemeFile{
		colors: map[string]string{"editor.background": "#000000", "editor.foreground": "#ffffff"},
		rules:  []vscodeTokenRule{rule("#ffffff80", "comment")},
	}, "vs-dark")
	assert.Equal(t, "#808080", p.TokenHex("comment"))
}

func TestConvertVSCodeThemeOpaqueTints(t *testing.T) {
	t.Parallel()
	for _, hex := range []string{"#264f78", "#ffffff", "#000000", "#1f1e1e"} {
		p := convertVSCodeTheme(vscodeThemeFile{colors: map[string]string{
			"editor.background": "#1e1e1e", "editor.foreground": "#d4d4d4", "editor.selectionBackground": hex,
		}}, "vs-dark")
		want, got := mustColor(t, hex), over(p.SelectionBg, p.EditorBg)
		assert.InDelta(t, want.R, got.R, 1, hex)
		assert.InDelta(t, want.G, got.G, 1, hex)
		assert.InDelta(t, want.B, got.B, 1, hex)
		assert.GreaterOrEqual(t, p.SelectionBg.A, uint8(0x80), hex)
		if hex == "#264f78" {
			assert.Equal(t, uint8(0x80), p.SelectionBg.A)
		}
	}
}

func TestConvertVSCodeThemeScopePrecedence(t *testing.T) {
	t.Parallel()
	convert := func(rules ...vscodeTokenRule) Palette {
		return convertVSCodeTheme(vscodeThemeFile{rules: rules}, "vs-dark")
	}
	p := convert(rule("#010101", "keyword.mnemonic"), rule("#020202", "keyword"))
	assert.Equal(t, "#010101", p.TokenHex("mnemonic"), "the longest selector wins")
	p = convert(rule("#010101", "keyword"), rule("#020202", "x", "keyword"))
	assert.Equal(t, "#020202", p.TokenHex("mnemonic"), "the later rule wins a tie")
	p = convert(rule("#010101", "keyword"), rule("#020202", "source.js keyword", "keywords", "keyword.operator"))
	assert.Equal(t, "#010101", p.TokenHex("mnemonic"), "unrelated selectors")
	p = convert(rule("#010101", "keyword"), rule("#020202", "storage"))
	assert.Equal(t, "#020202", p.TokenHex("directive"), "storage before keyword")
	p = convert(rule("#010101", "keyword"))
	assert.Equal(t, "#010101", p.TokenHex("directive"), "keyword when nothing better is set")
	assert.Equal(t, "#d4d4d4", p.TokenHex("string"), "text color for a scope without a rule")
	p = convert(rule("#010101", "keyword"), rule("#030303"))
	assert.Equal(t, "#030303", p.TokenHex("string"), "the default rule")
	p = convert(rule("nonsense", "keyword"), rule("#010101", "comment"))
	assert.Equal(t, "#d4d4d4", p.TokenHex("mnemonic"), "a rule with a bad color is ignored")
}
