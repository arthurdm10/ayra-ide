package lang

import (
	"math/rand/v2"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestTokenCacheMatchesTokenize(t *testing.T) {
	t.Parallel()
	randomEdits(t, func() func(*testing.T, string, string) {
		var c TokenCache
		return func(t *testing.T, src, assembler string) {
			assertItems(t, TokenizeX86(src, assembler), c.Update(src, assembler), "tokens")
		}
	})
}

// What stands before a caret reads the same from StatementStart on as from the
// top of the source.
func TestStatementStart(t *testing.T) {
	t.Parallel()
	randomEdits(t, func() func(*testing.T, string, string) {
		var c TokenCache
		idx := map[string]*WorkspaceIndex{}
		rng := rand.New(rand.NewPCG(1, 2))
		return func(t *testing.T, src, assembler string) {
			c.Update(src, assembler)
			if idx[assembler] == nil {
				idx[assembler] = BuildWorkspaceIndex(map[string]string{"b": "helper: nop\n"}, []string{"b"}, assembler)
			}
			var at []int // where each rune starts
			for i := range src {
				at = append(at, i)
			}
			at = append(at, len(src))
			for i := range 4 {
				off := rng.IntN(len(at))
				start, runes := c.StatementStart(off)
				if !assert.LessOrEqual(t, runes, off) || !assert.Equal(t, at[runes], start) {
					return
				}
				all, before := src[:at[off]], src[start:at[off]]
				assert.Equal(t, InComment(all, assembler), InComment(before, assembler), "in a comment at %d", off)
				assert.Equal(t, HasUnclosedQuote(all, assembler), HasUnclosedQuote(before, assembler), "in a literal at %d", off)
				wantHelp, wantOK := SignatureHelp(src, off, SyntaxIntel, assembler)
				help, ok := SignatureHelp(before, utf8.RuneCountInString(before), SyntaxIntel, assembler)
				assert.Equal(t, wantOK, ok, "signature help at %d", off)
				assert.Equal(t, wantHelp, help, "signature help at %d", off)
				if i > 0 || rng.IntN(20) > 0 {
					continue // the list takes long to make
				}
				assert.Equal(t, idx[assembler].Complete("a", all, "", SyntaxIntel), idx[assembler].Complete("a", before, "", SyntaxIntel), "completion at %d", off)
			}
		}
	})
}

func TestStatementStartOutsideTheSource(t *testing.T) {
	t.Parallel()
	var c TokenCache
	start, runes := c.StatementStart(5)
	assert.Zero(t, start)
	assert.Zero(t, runes)
	c.Update("é\nab", "gas")
	start, runes = c.StatementStart(99)
	assert.Equal(t, []int{3, 2}, []int{start, runes})
	start, runes = c.StatementStart(-1)
	assert.Equal(t, []int{0, 0}, []int{start, runes})
}
