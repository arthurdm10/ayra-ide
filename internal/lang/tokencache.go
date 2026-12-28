package lang

import (
	"cmp"
	"slices"
)

// TokenCache gives TokenizeX86's tokens of a source that is edited, reading only
// the lines that changed. The zero value is ready to use. It is not safe for
// concurrent use.
type TokenCache struct {
	blocks blockCache[struct{}]
	tokens []Token
}

// Update returns the tokens of src. They belong to the cache, and the next call
// may change them.
func (c *TokenCache) Update(src, assembler string) []Token {
	rules := dialectOf(assembler, "")
	change := c.blocks.update(rules, src, false, func(string) struct{} { return struct{}{} })
	switch change.new {
	case 0:
		return c.tokens
	case len(c.blocks.sizes):
		c.tokens = tokenize(rules, src)
		return c.tokens
	}
	start := change.before
	mid := tokenize(rules, src[start.bytes:start.bytes+change.newMid.bytes])
	for i := range mid {
		mid[i].Start += start.runes
		mid[i].End += start.runes
	}
	first, _ := slices.BinarySearchFunc(c.tokens, start.runes, tokenStart)
	end, _ := slices.BinarySearchFunc(c.tokens, start.runes+change.oldMid.runes, tokenStart)
	c.tokens = slices.Replace(c.tokens, first, end, mid...)
	if moved := change.newMid.runes - change.oldMid.runes; moved != 0 {
		below := c.tokens[first+len(mid):]
		for i := range below {
			below[i].Start += moved
			below[i].End += moved
		}
	}
	return c.tokens
}

func tokenStart(t Token, off int) int { return cmp.Compare(t.Start, off) }

// StatementStart returns a place at or before rune offset runeOff of the last
// source from which it can be read on its own, in bytes and in runes. It is the
// start of a line that nothing goes on into. An offset past the end counts as
// the end.
func (c *TokenCache) StatementStart(runeOff int) (byteOff, runes int) {
	var at blockSize
	for i, size := range c.blocks.sizes {
		if runeOff < at.runes+size.runes || i == len(c.blocks.sizes)-1 {
			break
		}
		at.add(size)
	}
	return at.bytes, at.runes
}
