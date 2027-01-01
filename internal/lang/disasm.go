package lang

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// TokenizeDisasm returns the tokens of one instruction as objdump or GDB prints
// it, in either flavor, as TokenizeX86 does for source. It differs where their
// output is not source: a "<symbol>" is one label whatever it holds, and a
// branch target has no 0x.
func TokenizeDisasm(text string) []Token {
	head, symbol, named := strings.Cut(text, " <")
	tokens := tokenize(dialectGAS, head)
	for i := range tokens {
		if tokens[i].Kind == TokenLabel { // "fs:" of "fs:0x28"
			tokens[i].Kind = TokenRegister
			tokens[i].End--
		}
	}
	tokens = markMnemonic(tokens, head)
	// A target such as "a3f0" reads as a name.
	if before, target, ok := strings.CutLast(head, " "); ok && target != "" && isHex(target) {
		start := utf8.RuneCountInString(before) + 1
		if n := len(tokens); n > 0 && tokens[n-1].End <= start {
			tokens = append(tokens, Token{Start: start, End: start + len(target), Kind: TokenNumber})
		}
	}
	if named {
		start := utf8.RuneCountInString(head) + 1
		tokens = append(tokens, Token{Start: start, End: start + 1 + utf8.RuneCountInString(symbol), Kind: TokenLabel})
	}
	return tokens
}

// markMnemonic gives the prefixes and the instruction that head starts with a
// kind where the tokenizer knows none: by its place, the word can be nothing else.
func markMnemonic(tokens []Token, head string) []Token {
	for at := 0; at < len(head); {
		word, _, _ := strings.Cut(head[at:], " ")
		if word != "" {
			if word[0] == '(' || word[0] == '.' { // "(bad)", ".byte", "..."
				break
			}
			if i, found := slices.BinarySearchFunc(tokens, at, tokenStart); !found {
				tokens = slices.Insert(tokens, i, Token{Start: at, End: at + len(word), Kind: TokenMnemonic})
			}
			if !isInstructionPrefix(word) {
				break
			}
		}
		at += len(word) + 1
	}
	return tokens
}

func isHex(s string) bool { return strings.Trim(s, "0123456789abcdef") == "" }
