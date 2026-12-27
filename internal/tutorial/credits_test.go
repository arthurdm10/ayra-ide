package tutorial

import (
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every source a lesson lists is credited in docs/credits.md too.
func TestCreditsListEverySource(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../docs/credits.md")
	require.NoError(t, err)
	doc := string(raw)
	_, lessons, err := LoadEmbedded()
	require.NoError(t, err)
	for _, l := range lessons {
		sources := l.Sources
		for _, v := range l.Variants {
			sources = slices.Concat(sources, v.Sources)
		}
		for _, s := range sources {
			assert.Contains(t, doc, "](<"+s.URL+">)", "docs/credits.md lacks %q of %s", s.Title, l.ID)
		}
	}
}
