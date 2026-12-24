package lang

import (
	"cmp"
	"slices"
	"strings"
)

const (
	pastEndMistakeMsg = "Execution continues past the last instruction; is an exit syscall or `ret` missing?"
	clobberMistakeMsg = "`syscall` overwrites rcx and r11; this reads the overwritten value."
)

// Mistake is one straight-line beginner-mistake warning found in source code.
type Mistake struct {
	DocID   string // where it is; "" for the document that was asked about
	Line    int    // 1-based
	Col     int    // 1-based
	Message string
}

// BeginnerMistakes reports straight-line beginner mistakes in docID in line
// order: falling past the last instruction of the text section without an exit
// or unconditional transfer, and reading rcx or r11 (any width) after syscall
// before overwriting it.
func (idx *WorkspaceIndex) BeginnerMistakes(docID string) []Mistake {
	if idx == nil {
		return nil
	}
	src, ok := idx.files[docID]
	if !ok || src == "" {
		return nil
	}
	nasm := IsNASMSource(docID)
	assembler := "gas"
	if nasm {
		assembler = "nasm"
	}
	rules := quoteRulesOf(docID)
	att := DetectSyntaxFlavor(src, assembler) == SyntaxATT

	var (
		out                []Mistake
		inMacro            bool
		activeSection      = ".text"
		sawTextInsn        bool
		lastTextLine       int
		lastTextCol        int
		lastTextMnem       string
		lastTextWasNonInsn bool
		clobbered          = make(map[string]bool)
		lineNum            int
	)

	for rawLine := range strings.SplitSeq(src, "\n") {
		lineNum++
		code, _ := splitCodeAndComment(rawLine, rules)
		codeTrim := strings.TrimSpace(code)
		if codeTrim == "" {
			continue
		}
		lowerTrim := strings.ToLower(codeTrim)
		firstField := firstWord(lowerTrim)

		// Skip macro definitions entirely.
		if firstField == ".macro" || firstField == "%macro" {
			inMacro = true
			clear(clobbered)
			continue
		}
		if firstField == ".endm" || firstField == "%endmacro" {
			inMacro = false
			clear(clobbered)
			continue
		}
		if inMacro {
			continue
		}

		// Section changes break straight-line tracking.
		if secName, _, ok := parseSectionDirective(rawLine, code); ok {
			activeSection = strings.ToLower(secName)
			clear(clobbered)
			continue
		}

		inText := isTextSection(activeSection)

		// Strip leading label definition(s); labels break straight-line tracking.
		rest := codeTrim
		if after, hadLabel := stripLeadingLabels(rest); hadLabel {
			clear(clobbered)
			rest = strings.TrimSpace(after)
			if rest == "" {
				continue
			}
		}

		restLower := strings.ToLower(rest)
		word := firstWord(restLower)

		// Include directives may supply an exit stub or clobber/restore regs.
		if word == ".include" || word == "%include" {
			if inText {
				lastTextWasNonInsn = true
			}
			clear(clobbered)
			continue
		}

		// Other directives (.global, .intel_syntax, .align, data pseudo-ops).
		if strings.HasPrefix(word, ".") || strings.HasPrefix(word, "%") {
			continue
		}

		// Tokenize the instruction portion (with leading whitespace preserved only for col offset).
		tokens := TokenizeX86(rest)
		if len(tokens) == 0 || tokens[0].Start != 0 || (tokens[0].Kind != TokenMnemonic && tokens[0].Kind != TokenUnusualMnemonic) {
			// Unknown leading word (e.g. a macro invocation): treat conservatively.
			if inText && word != "" {
				lastTextWasNonInsn = true
			}
			clear(clobbered)
			continue
		}

		runes := []rune(rest)
		mnem := strings.ToLower(string(runes[tokens[0].Start:tokens[0].End]))
		col := len(rawLine) - len(strings.TrimLeft(rawLine, " \t")) + 1
		if idx := strings.Index(rawLine, rest); idx >= 0 {
			col = len([]rune(rawLine[:idx])) + 1
		}

		// Handle repeat prefixes (implicitly read rcx).
		insnRest := strings.TrimSpace(rest[len(mnem):])
		if isRepPrefix(mnem) {
			if clobbered["rcx"] {
				out = append(out, Mistake{Line: lineNum, Col: col, Message: clobberMistakeMsg})
				delete(clobbered, "rcx")
			}
			subToks := TokenizeX86(insnRest)
			if len(subToks) > 0 && subToks[0].Start == 0 && (subToks[0].Kind == TokenMnemonic || subToks[0].Kind == TokenUnusualMnemonic) {
				subRunes := []rune(insnRest)
				mnem = strings.ToLower(string(subRunes[subToks[0].Start:subToks[0].End]))
				insnRest = strings.TrimSpace(insnRest[len(mnem):])
			} else {
				continue
			}
		}

		if inText {
			sawTextInsn = true
			lastTextLine = lineNum
			lastTextCol = col
			lastTextMnem = mnem
			lastTextWasNonInsn = false
		}

		if len(clobbered) > 0 {
			if reg := checkClobberRead(mnem, insnRest, att, rules, clobbered); reg != "" {
				out = append(out, Mistake{Line: lineNum, Col: col, Message: clobberMistakeMsg})
				delete(clobbered, reg)
			} else {
				applyClobberWrites(mnem, insnRest, att, rules, clobbered)
			}
		}

		if mnem == "syscall" {
			clobbered["rcx"] = true
			clobbered["r11"] = true
		} else if isControlTransfer(mnem) {
			clear(clobbered)
		}
	}

	if sawTextInsn && !lastTextWasNonInsn && !isUnconditionalTerminator(lastTextMnem) {
		out = append(out, Mistake{Line: lastTextLine, Col: lastTextCol, Message: pastEndMistakeMsg})
	}

	slices.SortFunc(out, func(a, b Mistake) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Col, b.Col))
	})
	return slices.Clip(out)
}

func isTextSection(sec string) bool {
	return sec == "" || sec == ".text" || strings.HasPrefix(sec, ".text.")
}

func firstWord(s string) string {
	i := strings.IndexAny(s, " \t,")
	if i < 0 {
		return s
	}
	return s[:i]
}

func stripLeadingLabels(s string) (string, bool) {
	had := false
	for {
		s = strings.TrimLeft(s, " \t")
		if s == "" {
			return "", had
		}
		// Stop before quotes so a ':' inside a string is never treated as a label.
		colon := -1
		for i, r := range s {
			if r == '"' || r == '\'' || r == '`' || r == ' ' || r == '\t' {
				break
			}
			if r == ':' {
				colon = i
				break
			}
		}
		if colon <= 0 {
			return s, had
		}
		had = true
		s = s[colon+1:]
	}
}

func isRepPrefix(mnem string) bool {
	switch mnem {
	case "rep", "repe", "repz", "repne", "repnz":
		return true
	}
	return false
}

func isUnconditionalTerminator(mnem string) bool {
	switch mnem {
	case "jmp", "jmpq", "ret", "retq", "syscall", "sysenter", "call", "callq", "hlt", "ud2", "int":
		return true
	}
	return false
}

func isControlTransfer(mnem string) bool {
	if isUnconditionalTerminator(mnem) {
		return true
	}
	return strings.HasPrefix(mnem, "j") || strings.HasPrefix(mnem, "loop")
}

func isImplicitRCXRead(mnem string) bool {
	switch mnem {
	case "loop", "loope", "loopne", "jrcxz", "jecxz":
		return true
	}
	return false
}

func isPureWriteMnemonic(mnem string, att bool) bool {
	base := mnem
	if att && len(base) > 1 {
		if base == "mov" || base == "lea" || base == "pop" {
			return true
		}
		last := base[len(base)-1]
		if last == 'b' || last == 'w' || last == 'l' || last == 'q' {
			base = base[:len(base)-1]
		}
	}
	if strings.HasPrefix(base, "mov") && !isStringMov(base) {
		return true
	}
	if base == "lea" || base == "pop" || strings.HasPrefix(base, "set") {
		return true
	}
	return false
}

func isZeroingIdiomatic(mnem, op1, op2 string, att bool) bool {
	base := mnem
	if att && len(base) > 1 {
		last := base[len(base)-1]
		if last == 'b' || last == 'w' || last == 'l' || last == 'q' {
			base = base[:len(base)-1]
		}
	}
	if base != "xor" && base != "sub" {
		return false
	}
	r1, ok1 := exactRegOperand(op1)
	r2, ok2 := exactRegOperand(op2)
	return ok1 && ok2 && r1 == r2
}

func isStringMov(mnem string) bool {
	switch mnem {
	case "movsb", "movsw", "movsl", "movsq":
		return true
	}
	return false
}

// splitOperands splits s at the commas outside brackets and literals.
func splitOperands(s string, rules quoteRules) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	q := quoteScanner{rules: rules}
	depth := 0
	start := 0
	for i, r := range s {
		if q.quoted(r) {
			continue
		}
		switch r {
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

func exactRegOperand(op string) (string, bool) {
	trimmed := strings.TrimSpace(op)
	if trimmed == "" || strings.ContainsAny(trimmed, "[]()+*- \t") {
		return "", false
	}
	info, ok := LookupRegister(trimmed)
	if !ok {
		return "", false
	}
	return info.Name, true
}

func clobberedRegInOperand(op string, clobbered map[string]bool) string {
	tokens := TokenizeX86(op)
	runes := []rune(op)
	for _, t := range tokens {
		if t.Kind != TokenRegister {
			continue
		}
		name := string(runes[t.Start:t.End])
		if info, ok := LookupRegister(name); ok && clobbered[info.Parent] {
			return info.Parent
		}
	}
	return ""
}

func checkClobberRead(mnem, insnRest string, att bool, rules quoteRules, clobbered map[string]bool) string {
	if isImplicitRCXRead(mnem) && clobbered["rcx"] {
		return "rcx"
	}
	ops := splitOperands(insnRest, rules)
	if len(ops) == 0 {
		return ""
	}
	if len(ops) == 2 && isZeroingIdiomatic(mnem, ops[0], ops[1], att) {
		return ""
	}
	dstIdx := 0
	if att {
		dstIdx = len(ops) - 1
	}
	_, dstIsPureReg := exactRegOperand(ops[dstIdx])
	pureWrite := dstIsPureReg && isPureWriteMnemonic(mnem, att)
	for i, op := range ops {
		if pureWrite && i == dstIdx {
			continue
		}
		if reg := clobberedRegInOperand(op, clobbered); reg != "" {
			return reg
		}
	}
	return ""
}

func applyClobberWrites(mnem, insnRest string, att bool, rules quoteRules, clobbered map[string]bool) {
	ops := splitOperands(insnRest, rules)
	if len(ops) == 0 {
		return
	}
	dstIdx := 0
	if att {
		dstIdx = len(ops) - 1
	}
	regName, ok := exactRegOperand(ops[dstIdx])
	if !ok {
		return
	}
	isWrite := isPureWriteMnemonic(mnem, att) || (len(ops) == 2 && isZeroingIdiomatic(mnem, ops[0], ops[1], att))
	if !isWrite {
		return
	}
	if info, ok := LookupRegister(regName); ok && info.Bits >= 32 {
		delete(clobbered, info.Parent)
	}
}
