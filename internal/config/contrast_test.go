package config

import (
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuiltinThemesMeetContrast(t *testing.T) {
	t.Parallel()

	for _, id := range builtinThemeIDs {
		t.Run(id, func(t *testing.T) {
			t.Parallel()

			p, ok := BuiltinPalette(id)
			require.True(t, ok, "BuiltinPalette(%q) returned false", id)

			for _, r := range contrastRules {
				for _, layers := range r.backgrounds {
					want := r.min()
					if r.text && strings.HasPrefix(id, highContrastPrefix) && !slices.Contains(layers, tutorialLayer) {
						want = 7.0
					}
					t.Run(r.key+" on "+strings.Join(layers, "+"), func(t *testing.T) {
						fg, bg := *p.tokenPtr(r.key), flattenLayers(&p, layers)
						assert.GreaterOrEqual(t, contrastRatio(fg, bg), want, "fg=%s bg=%s", FormatHexColor(fg), FormatHexColor(bg))
					})
				}
			}
		})
	}
}

// light is a color in linear light, as the GPU mixes it.
type light [3]float64

func linear(c color.NRGBA) light {
	return light{linearChannel[c.R], linearChannel[c.G], linearChannel[c.B]}
}

func paint(under light, tints ...color.NRGBA) light {
	for _, tint := range tints {
		for i, c := range linear(tint) {
			under[i] += (c - under[i]) * float64(tint.A) / 255
		}
	}
	return under
}

func lightRatio(a, b light) float64 {
	l := func(c light) float64 { return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2] + 0.05 }
	return max(l(a), l(b)) / min(l(a), l(b))
}

// The editor paints the highlights of the caret's line and the paused line over
// the breakpoint markers there, and under the text. A tint made
// thinner must look as the contrast rules expect, and text and markers must stay readable on both at once.
func TestThinTintKeepsHighlightedLinesReadable(t *testing.T) {
	t.Parallel()

	for _, id := range builtinThemeIDs {
		p, ok := BuiltinPalette(id)
		require.True(t, ok, id)
		bg, text, marker := linear(p.EditorBg), linear(p.Text), linear(p.BreakpointDot)
		caret, paused := ThinTint(p.ActiveLineBg, p.EditorBg), ThinTint(p.ActiveRIPBg, p.EditorBg)
		for tint, thin := range map[color.NRGBA]color.NRGBA{p.ActiveLineBg: caret, p.ActiveRIPBg: paused} {
			if thin == tint {
				continue
			}
			want, got := linear(over(tint, p.EditorBg)), paint(bg, thin)
			assert.InDeltaSlice(t, want[:], got[:], 0.005, "%s: %s changed color", id, FormatHexColor(tint))
		}
		for _, tints := range [][]color.NRGBA{{caret}, {paused}, {caret, paused}, {paused, caret}} {
			line := paint(bg, tints...)
			assert.GreaterOrEqual(t, lightRatio(text, line), textContrast, "%s: text on %v", id, tints)
			want := markerContrast
			if id == themeHighContrastLight && slices.Contains(tints, paused) {
				want = 2.4 // short of the goal until gvcode paints highlights first: docs/tech-debt.md
			}
			assert.GreaterOrEqual(t, lightRatio(paint(marker, tints...), line), want, "%s: breakpoint marker under %v", id, tints)
		}
	}

	same := color.NRGBA{R: 9, G: 9, B: 9, A: 0xff}
	assert.Equal(t, uint8(1), ThinTint(same, same).A, "a highlight that cannot be seen covers nothing")
	black, white := color.NRGBA{A: 0xff}, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	assert.Equal(t, black, ThinTint(black, white), "only an opaque black turns white into black")
}

// Every stop selects the current instruction, so its row is the one people read.
func TestCurrentRowMarksAreReadable(t *testing.T) {
	t.Parallel()
	for _, id := range builtinThemeIDs {
		p, ok := BuiltinPalette(id)
		require.True(t, ok, id)
		row := paint(linear(p.PanelBg), ThinTint(p.ActiveRIPBg, p.PanelBg))
		assert.GreaterOrEqual(t, lightRatio(linear(p.BreakpointDot), row), markerContrast, "%s: breakpoint", id)
		assert.GreaterOrEqual(t, lightRatio(linear(p.Warning), row), markerContrast, "%s: arrow", id)
		assert.GreaterOrEqual(t, lightRatio(linear(p.Text), row), textContrast, "%s: text", id)
	}
}
