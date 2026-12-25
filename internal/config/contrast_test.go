package config

import (
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func relativeLuminance(c color.NRGBA) float64 {
	channel := func(b uint8) float64 {
		v := float64(b) / 255.0
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(c.R) + 0.7152*channel(c.G) + 0.0722*channel(c.B)
}

func contrastRatio(a, b color.NRGBA) float64 {
	l1 := relativeLuminance(a)
	l2 := relativeLuminance(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func over(fg, bg color.NRGBA) color.NRGBA {
	a := float64(fg.A) / 255.0
	blend := func(f, b uint8) uint8 {
		return uint8(math.Round(float64(f)*a + float64(b)*(1.0-a)))
	}
	return color.NRGBA{
		R: blend(fg.R, bg.R),
		G: blend(fg.G, bg.G),
		B: blend(fg.B, bg.B),
		A: 0xff,
	}
}

func TestBuiltinThemesMeetContrast(t *testing.T) {
	t.Parallel()

	type pair struct {
		name   string
		fg, bg color.NRGBA
		min    float64
	}

	for _, id := range builtinThemeIDs {
		t.Run(id, func(t *testing.T) {
			t.Parallel()

			p, ok := BuiltinPalette(id)
			require.True(t, ok, "BuiltinPalette(%q) returned false", id)

			textMin := 4.5
			if strings.HasPrefix(id, "high-contrast-") {
				textMin = 7.0
			}
			const uiMin = 3.0

			ed := p.EditorBg
			al := over(p.ActiveLineBg, ed)
			ripOnEd := over(p.ActiveRIPBg, ed)
			ripOnAl := over(p.ActiveRIPBg, al)
			selOnEd := over(p.SelectionBg, ed)

			pairs := []pair{
				// Text pairs
				{"Text on Bg", p.Text, p.Bg, textMin},
				{"Text on PanelBg", p.Text, p.PanelBg, textMin},
				{"Text on HeaderBg", p.Text, p.HeaderBg, textMin},
				{"Text on EditorBg", p.Text, ed, textMin},
				{"Text on SelectionBg", p.Text, selOnEd, textMin},
				{"Text on SelectionBg (PanelBg)", p.Text, over(p.SelectionBg, p.PanelBg), textMin},
				{"Text on ActiveLineBg", p.Text, al, textMin},
				{"Text on ActiveRIPBg", p.Text, ripOnEd, textMin},
				{"Text on TutorialHighlight", p.Text, over(p.TutorialHighlight(), ed), 4.5},
				{"TextMuted on Bg", p.TextMuted, p.Bg, textMin},
				{"TextMuted on PanelBg", p.TextMuted, p.PanelBg, textMin},
				{"TextMuted on HeaderBg", p.TextMuted, p.HeaderBg, textMin},
				{"LineNum on EditorBg", p.LineNum, ed, textMin},

				{"Accent on PanelBg", p.Accent, p.PanelBg, textMin},
				{"Accent on HeaderBg", p.Accent, p.HeaderBg, textMin},
				{"Success on PanelBg", p.Success, p.PanelBg, textMin},
				{"Success on HeaderBg", p.Success, p.HeaderBg, textMin},
				{"Warning on PanelBg", p.Warning, p.PanelBg, textMin},
				{"Warning on HeaderBg", p.Warning, p.HeaderBg, textMin},
				{"Danger on PanelBg", p.Danger, p.PanelBg, textMin},
				{"Danger on HeaderBg", p.Danger, p.HeaderBg, textMin},

				{"Bg on Accent", p.Bg, p.Accent, textMin},
				{"Bg on Success", p.Bg, p.Success, textMin},
				{"Bg on Warning", p.Bg, p.Warning, textMin},
				{"Bg on Danger", p.Bg, p.Danger, textMin},

				{"RegChanged on PanelBg", p.RegChanged, p.PanelBg, textMin},
				{"RegChanged on HeaderBg", p.RegChanged, p.HeaderBg, textMin},
				{"Register on PanelBg", p.Register, p.PanelBg, textMin},
				{"Register on HeaderBg", p.Register, p.HeaderBg, textMin},
				{"Mnemonic on PanelBg", p.Mnemonic, p.PanelBg, textMin},
				{"Mnemonic on HeaderBg", p.Mnemonic, p.HeaderBg, textMin},
				{"Label on PanelBg", p.Label, p.PanelBg, textMin},
				{"Label on HeaderBg", p.Label, p.HeaderBg, textMin},
				{"FlagOnFg on FlagOnBg", p.FlagOnFg, over(p.FlagOnBg, p.PanelBg), textMin},
				{"FlagOffFg on FlagOffBg", p.FlagOffFg, over(p.FlagOffBg, p.PanelBg), textMin},

				// Outline of the occurrences of a word
				{"TextMuted on EditorBg", p.TextMuted, ed, uiMin},
				{"TextMuted on ActiveLineBg", p.TextMuted, al, uiMin},

				{"Mnemonic on EditorBg", p.Mnemonic, ed, textMin},
				{"Mnemonic on ActiveLineBg", p.Mnemonic, al, textMin},
				{"Register on EditorBg", p.Register, ed, textMin},
				{"Register on ActiveLineBg", p.Register, al, textMin},
				{"Directive on EditorBg", p.Directive, ed, textMin},
				{"Directive on ActiveLineBg", p.Directive, al, textMin},
				{"Label on EditorBg", p.Label, ed, textMin},
				{"Label on ActiveLineBg", p.Label, al, textMin},
				{"Number on EditorBg", p.Number, ed, textMin},
				{"Number on ActiveLineBg", p.Number, al, textMin},
				{"String on EditorBg", p.String, ed, textMin},
				{"String on ActiveLineBg", p.String, al, textMin},
				{"Comment on EditorBg", p.Comment, ed, textMin},
				{"Comment on ActiveLineBg", p.Comment, al, textMin},

				// dim_unfocused recedes headers into Bg, so every header text
				// color must stay readable there.
				{"Text on Bg (dimmed header)", p.Text, p.Bg, textMin},
				{"TextMuted on Bg (dimmed header)", p.TextMuted, p.Bg, textMin},
				{"Accent on Bg (dimmed header)", p.Accent, p.Bg, textMin},
				{"Success on Bg (dimmed header)", p.Success, p.Bg, textMin},
				{"Warning on Bg (dimmed header)", p.Warning, p.Bg, textMin},
				{"Danger on Bg (dimmed header)", p.Danger, p.Bg, textMin},
				{"RegChanged on Bg (dimmed header)", p.RegChanged, p.Bg, textMin},
				{"Register on Bg (dimmed header)", p.Register, p.Bg, textMin},
				{"Mnemonic on Bg (dimmed header)", p.Mnemonic, p.Bg, textMin},
				{"Label on Bg (dimmed header)", p.Label, p.Bg, textMin},

				// UI pairs (focus rings, gutter markers, squiggles)
				{"FocusRing on Bg", p.FocusRing, p.Bg, uiMin},
				{"FocusRing on PanelBg", p.FocusRing, p.PanelBg, uiMin},
				{"FocusRing on HeaderBg", p.FocusRing, p.HeaderBg, uiMin},
				{"FocusRing on EditorBg", p.FocusRing, ed, uiMin},

				{"BreakpointDot on EditorBg", p.BreakpointDot, ed, uiMin},
				{"BreakpointDot on ActiveLineBg", p.BreakpointDot, al, uiMin},
				{"BreakpointDot on ActiveRIPBg", p.BreakpointDot, ripOnEd, uiMin},
				{"BreakpointDot on ActiveRIPBg+ActiveLineBg", p.BreakpointDot, ripOnAl, uiMin},

				{"Warning on EditorBg", p.Warning, ed, textMin},
				{"Warning on ActiveLineBg", p.Warning, al, textMin},
				{"Warning on ActiveRIPBg", p.Warning, ripOnEd, uiMin},
				{"Warning on ActiveRIPBg+ActiveLineBg", p.Warning, ripOnAl, uiMin},

				{"Danger on EditorBg", p.Danger, ed, uiMin},
				{"Danger on ActiveLineBg", p.Danger, al, uiMin},
				{"Danger on ActiveRIPBg", p.Danger, ripOnEd, uiMin},
				{"Danger on ActiveRIPBg+ActiveLineBg", p.Danger, ripOnAl, uiMin},
			}

			for _, tc := range pairs {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					ratio := contrastRatio(tc.fg, tc.bg)
					assert.GreaterOrEqual(t, ratio, tc.min, "%s/%s (fg=%s bg=%s)", id, tc.name, FormatHexColor(tc.fg), FormatHexColor(tc.bg))
				})
			}
		})
	}
}
