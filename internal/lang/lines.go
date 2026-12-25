package lang

// NextInstructionLine returns the first 1-based line at or after line that
// contains an x86-64 instruction mnemonic (TokenMnemonic or
// TokenUnusualMnemonic). Values of line below 1 are treated as 1. assembler
// decides what is a comment, as in TokenizeX86.
func NextInstructionLine(src string, line int, assembler string) (int, bool) {
	if line < 1 {
		line = 1
	}
	tokens := TokenizeX86(src, assembler)
	if len(tokens) == 0 {
		return 0, false
	}

	curLine := 1
	runeIdx := 0
	tokIdx := 0
	for _, r := range src {
		for tokIdx < len(tokens) && tokens[tokIdx].Start == runeIdx {
			t := tokens[tokIdx]
			if curLine >= line && (t.Kind == TokenMnemonic || t.Kind == TokenUnusualMnemonic) {
				return curLine, true
			}
			tokIdx++
		}
		if tokIdx >= len(tokens) {
			break
		}
		if r == '\n' {
			curLine++
		}
		runeIdx++
	}
	return 0, false
}
