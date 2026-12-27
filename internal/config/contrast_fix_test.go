package config

import (
	"image/color"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustColor(t *testing.T, hex string) color.NRGBA {
	t.Helper()
	c, err := ParseHexColor(hex)
	require.NoError(t, err)
	return c
}

func TestImproveContrastLeavesReadableThemesAlone(t *testing.T) {
	t.Parallel()
	for _, id := range builtinThemeIDs {
		p, _ := BuiltinPalette(id)
		assert.Empty(t, ContrastIssues(p), id)
		got, unfixed := ImproveContrast(p)
		assert.Equal(t, p, got, id)
		assert.Empty(t, unfixed, id)
	}
}

func TestImproveContrastFixesFaintComment(t *testing.T) {
	t.Parallel()
	p := tokyoNightPalette()
	p.Comment = mustColor(t, "#2a2e45")
	require.Equal(t, []string{"comment"}, ContrastIssues(p))

	got, unfixed := ImproveContrast(p)
	assert.Empty(t, unfixed)
	assert.Empty(t, ContrastIssues(got))
	assert.Greater(t, got.Comment.B, got.Comment.R, "the hue stays blue")
	got.Comment = p.Comment
	assert.Equal(t, p, got, "only the comment may change")
}

func TestImproveContrastFadesTintBeforeText(t *testing.T) {
	t.Parallel()
	p := tokyoNightPalette()
	p.SelectionBg = mustColor(t, "#c0caf5ff")
	require.Contains(t, ContrastIssues(p), "selection_bg")

	got, unfixed := ImproveContrast(p)
	assert.Empty(t, unfixed)
	assert.Less(t, got.SelectionBg.A, uint8(0xff))
	assert.Equal(t, p.Text, got.Text)
}

func TestImproveContrastDarkensOnLightTheme(t *testing.T) {
	t.Parallel()
	p := paperLightPalette()
	p.Number = mustColor(t, "#ffe08a")

	got, unfixed := ImproveContrast(p)
	assert.Empty(t, unfixed)
	assert.Less(t, relativeLuminance(got.Number), relativeLuminance(p.Number))
}

func TestImproveContrastReportsImpossible(t *testing.T) {
	t.Parallel()
	p := tokyoNightPalette()
	p.EditorBg = mustColor(t, "#ffffff")
	p.PanelBg = mustColor(t, "#000000")
	p.HeaderBg = mustColor(t, "#777777")

	_, unfixed := ImproveContrast(p)
	assert.Contains(t, unfixed, "text")
}

func TestImproveContrastKeepsFaintTint(t *testing.T) {
	t.Parallel()
	p := tokyoNightPalette()
	p.ActiveLineBg = mustColor(t, "#ffffff10")
	p.Comment = p.EditorBg
	for contrastRatio(p.Comment, p.EditorBg) < textContrast {
		p.Comment = mix(p.Comment, color.NRGBA{R: 0xff, G: 0xff, B: 0xff}, .02)
	}
	require.Equal(t, []string{"comment"}, ContrastIssues(p), "the tint is too faint to blame")
	got, _ := ImproveContrast(p)
	assert.Equal(t, p.ActiveLineBg, got.ActiveLineBg)
}

func TestCheckContrastListsWhatChanges(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	for range 500 {
		p := tokyoNightPalette()
		for _, key := range paletteKeys {
			v := rng.Uint32()
			*p.tokenPtr(key) = color.NRGBA{R: uint8(v), G: uint8(v >> 8), B: uint8(v >> 16), A: 0xff}
		}
		for _, key := range []string{"selection_bg", "active_line_bg", "active_rip_bg", "flag_on_bg", "flag_off_bg"} {
			p.tokenPtr(key).A = uint8(rng.Uint32())
		}
		th := VSCodeTheme{Original: p}
		th.checkContrast()
		for _, key := range paletteKeys {
			changed := th.Original.TokenHex(key) != th.Improved.TokenHex(key)
			listed := slices.Contains(th.Issues, key)
			require.Equal(t, changed || slices.Contains(th.Unfixed, key), listed, key)
		}
	}
}
