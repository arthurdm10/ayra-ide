package lang_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

func TestFindMatchesBasicAndCase(t *testing.T) {
	t.Parallel()

	matches, err := lang.FindMatches("aaaa", "aa", lang.SearchOptions{})
	require.NoError(t, err)
	require.Len(t, matches, 2, "non-overlapping matches")
	require.Equal(t, 0, matches[0].Start, "non-overlapping matches")
	require.Equal(t, 2, matches[0].End, "non-overlapping matches")
	require.Equal(t, 2, matches[1].Start, "non-overlapping matches")
	require.Equal(t, 4, matches[1].End, "non-overlapping matches")

	mInsens, err := lang.FindMatches("MOV mov Mov", "mov", lang.SearchOptions{CaseSensitive: false})
	require.NoError(t, err)
	require.Len(t, mInsens, 3)
	mSens, err := lang.FindMatches("MOV mov Mov", "mov", lang.SearchOptions{CaseSensitive: true})
	require.NoError(t, err)
	require.Len(t, mSens, 1)
	require.Equal(t, 4, mSens[0].Start)

	empty, err := lang.FindMatches("hello", "", lang.SearchOptions{})
	require.NoError(t, err, "empty query")
	require.Empty(t, empty, "empty query")
}

func TestFindMatchesWholeWord(t *testing.T) {
	t.Parallel()

	src := "mov rax, 1\nmov %rax, %rbx\nmy_rax:\nrax2:\n"
	matches, err := lang.FindMatches(src, "rax", lang.SearchOptions{WholeWord: true})
	require.NoError(t, err)
	require.Len(t, matches, 2, "whole-word matches")
	if assert.Equal(t, 1, matches[0].Line, "match lines") {
		assert.Equal(t, 2, matches[1].Line, "match lines")
	}
}

func TestFindMatchesRegexAndInvalid(t *testing.T) {
	t.Parallel()

	matches, err := lang.FindMatches("mov rax, rbx", `r(ax|bx)`, lang.SearchOptions{Regex: true})
	require.NoError(t, err, "regex matches")
	require.Len(t, matches, 2, "regex matches")

	_, err = lang.FindMatches("abc", "[unclosed", lang.SearchOptions{Regex: true})
	require.Error(t, err, "expected error for invalid regex")

	zw, err := lang.FindMatches("a\nb\n", "^", lang.SearchOptions{Regex: true})
	require.NoError(t, err, "zero-width regex err")
	require.LessOrEqual(t, len(zw), 4, "zero-width regex returned too many matches")
}

func TestFindMatchesUTF8RuneOffsets(t *testing.T) {
	t.Parallel()

	src := "# héllo 世界\nmov rax, 1\n"
	runes := []rune(src)
	matches, err := lang.FindMatches(src, "rax", lang.SearchOptions{})
	require.NoError(t, err)
	require.Len(t, matches, 1, "got %d matches, want 1", len(matches))
	m := matches[0]
	got := string(runes[m.Start:m.End])
	assert.Equal(t, "rax", got, "rune slice = %q, want rax (offsets %d..%d)", got, m.Start, m.End)
	assert.Equal(t, 2, m.Line)
	assert.Equal(t, 5, m.Col)
}
