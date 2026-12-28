package ai

import (
	"regexp"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

const checkMaxWords = 8

var (
	// checkInsnShape matches code that reads as an instruction, after an
	// optional label, and captures the word in instruction position.
	checkInsnShape = regexp.MustCompile(`^\s*(?:[\w.$@]+:\s*)?([A-Za-z][A-Za-z0-9]*)(?:\s+[^\s=+\-*/<>!&|^].*)?$`)
	checkSpan      = regexp.MustCompile("`([^`]+)`")
	checkWord      = regexp.MustCompile(`\w+`)
	checkFlags     = strings.Fields("cf pf af zf sf tf if df of rflags eflags")
	checkPrefixes  = strings.Fields("lock rep repe repz repne repnz")
)

// UnverifiedMnemonics lists words the answer uses as instructions that the
// IDE's classifier does not know, lower-cased, in order of first use, at most 8.
// Words that occur in source are the user's own names and are not listed.
func UnverifiedMnemonics(answer, source, assembler string) []string {
	known := checkWord.FindAllString(strings.ToLower(source), -1)
	var unknown []string
	for _, code := range checkCode(answer) {
		for _, word := range checkInsnWords(code) {
			// One letter is a size suffix such as AT&T's q, never an instruction.
			if len(word) == 1 || len(lang.TokenizeX86(word, assembler)) > 0 || slices.Contains(checkFlags, word) ||
				slices.Contains(known, word) || slices.Contains(unknown, word) {
				continue
			}
			if unknown = append(unknown, word); len(unknown) == checkMaxWords {
				return unknown
			}
		}
	}
	return unknown
}

// checkInsnWords returns the words of code in instruction position, lower-cased:
// the first one and, after a prefix such as REP, the one it applies to.
func checkInsnWords(code string) []string {
	var words []string
	for {
		m := checkInsnShape.FindStringSubmatchIndex(code)
		if m == nil {
			return words
		}
		word := strings.ToLower(code[m[2]:m[3]])
		words = append(words, word)
		if !slices.Contains(checkPrefixes, word) {
			return words
		}
		code = code[m[3]:]
	}
}

// checkCode returns the answer's code in document order: each line of a fenced
// block, and each backtick span outside one. A block cut off before its closing
// fence still counts.
func checkCode(answer string) []string {
	var code []string
	fenced := false
	for line := range strings.SplitSeq(answer, "\n") {
		info, fence := strings.CutPrefix(strings.TrimSpace(line), "```")
		switch {
		// A backtick after the fence makes the line an inline span.
		case fence && !strings.Contains(info, "`"):
			fenced = !fenced
		case fenced:
			code = append(code, line)
		default:
			for _, m := range checkSpan.FindAllStringSubmatch(line, -1) {
				code = append(code, m[1])
			}
		}
	}
	return code
}
