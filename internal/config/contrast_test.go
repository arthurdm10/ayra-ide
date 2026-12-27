package config

import (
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
