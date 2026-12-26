package tutorial

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseInline(t *testing.T) {
	t.Parallel()
	plain := func(s string) InlineSpan { return InlineSpan{Text: s} }
	code := func(s string) InlineSpan { return InlineSpan{Text: s, Code: true} }
	bold := func(s string) InlineSpan { return InlineSpan{Text: s, Bold: true} }

	for in, want := range map[string][]InlineSpan{
		"no markup at all":        nil,
		"a lone ` backtick":       nil,
		"a lone ** pair":          nil,
		"empty `` and ****":       nil,
		"char **argv, char **e":   nil,
		"2 * 3 * 4":               nil,
		"use `rax`, then":         {plain("use "), code("rax"), plain(", then")},
		"**Run** it":              {bold("Run"), plain(" it")},
		"`a ** b` is **big one**": {code("a ** b"), plain(" is "), bold("big one")},
		"**no `nesting`**":        {plain("**no "), code("nesting"), plain("**")},
		"`x` and `y":              {code("x"), plain(" and `y")},
	} {
		assert.Equal(t, want, parseInline(in), "%q", in)
	}
}

func TestParseBodyBlocksInline(t *testing.T) {
	t.Parallel()
	bullet := InlineSpan{Text: "• ", Bullet: true}
	md := "Intro **now**:\n- first `rax`\n  goes on\n- second\n\n- {{gas:`%rax`}}{{nasm:**rax**}} and `{{gas:q}}{{nasm:}}w`\n- {{gas:only gas}}{{nasm:}}\nAfter\n- last"
	text, err := renderMarkers(md, "nasm")
	require.NoError(t, err)
	got, err := parseBodyBlocks(text, "nasm")
	require.NoError(t, err)
	assert.Equal(t, []Block{
		{Text: "Intro now:", Spans: []InlineSpan{{Text: "Intro "}, {Text: "now", Bold: true}, {Text: ":"}}},
		{Text: "• first rax goes on", Spans: []InlineSpan{bullet, {Text: "first "}, {Text: "rax", Code: true}, {Text: " goes on"}}},
		{Text: "• second", Spans: []InlineSpan{bullet, {Text: "second"}}},
		{Text: "• rax and w", Spans: []InlineSpan{bullet, {Text: "rax", Bold: true}, {Text: " and "}, {Text: "w", Code: true}}},
		{Text: "After"},
		{Text: "• last", Spans: []InlineSpan{bullet, {Text: "last"}}},
	}, got)
}

// The lessons written before inline markup existed must look as they did. A
// lesson that starts using it on purpose belongs in the exceptions here.
func TestEmbeddedLessonsHaveNoInlineMarkup(t *testing.T) {
	t.Parallel()
	_, lessons, err := LoadEmbedded()
	require.NoError(t, err)
	require.NotEmpty(t, lessons)
	for _, l := range lessons {
		for _, v := range l.Variants {
			for _, s := range v.Steps {
				for _, b := range s.Body {
					where := []any{"%s/%s step %s %s: %q", l.PackID, l.ID, s.ID, v.Syntax, b.Text}
					assert.Nil(t, b.Spans, where...)
					assert.NotEqual(t, "-", b.Text, where...)
				}
			}
		}
	}
}
