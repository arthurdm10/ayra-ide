package lang

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	pastEndMistakeMsg = "Execution continues past the last instruction; is an exit syscall or `ret` missing?"
	clobberMistakeMsg = "`syscall` overwrites rcx and r11; this reads the overwritten value."
)

// Mistake is one beginner-mistake warning found in source code.
type Mistake struct {
	DocID   string // where it is; "" for the document that was asked about
	Line    int    // 1-based
	Col     int    // 1-based
	Message string
}

// BeginnerMistakes reports beginner mistakes in docID in line order: falling past
// the last instruction of the text section without an exit or unconditional
// transfer, and reading rcx or r11 (any width) after syscall before overwriting
// it. The second is reported at the read, and follows jumps to labels of docID,
// both ways of a conditional one, and the code past labels, for as long as the
// path is certain to exist: past a label or a jump target only if the system
// call is known to return, and past a place where paths join only up to the next
// conditional jump. Nothing is followed through calls, macros, includes,
// conditional assembly or indirect jumps.
func (idx *WorkspaceIndex) BeginnerMistakes(docID string) []Mistake {
	if idx == nil {
		return nil
	}
	src, ok := idx.files[docID]
	if !ok || src == "" {
		return nil
	}
	rules := idx.rulesOf(docID)
	// A file that is included may have Intel syntax without saying so. AT&T syntax
	// shows in its registers.
	assembler, flavor := "gas", detectFlavor(rules, src, "")
	if rules == dialectNASM {
		assembler, flavor = "nasm", SyntaxIntel
	}
	att := flavor == SyntaxATT

	var (
		out                []Mistake
		macroDepth         int
		unsureDepth        int // blocks that are assembled no or several times
		activeSection      = ".text"
		sawTextInsn        bool
		lastTextLine       int
		lastTextCol        int
		lastTextMnem       string
		lastTextWasNonInsn bool
		unclearLine        int // the last line that may do what is not written there
		macros             = map[string]bool{}
		syscallLine        int // of the last syscall, and its node
		syscallNode        int
		flow               = newFlowGraph(rules, att, strings.Count(src, "\n")+1)
	)
	hints := make(map[int]SyscallHint)
	for _, h := range AnalyzeSyscalls(src, flavor, assembler) {
		hints[h.SyscallLine] = h
	}

	for ln, st := range statements(rules, src) {
		codeTrim := strings.TrimSpace(st.code)
		if codeTrim == "" {
			continue
		}
		lowerTrim := strings.ToLower(codeTrim)
		firstField := firstWord(lowerTrim)

		// Skip macro definitions entirely.
		if kind, begins := foldBlock(firstField); kind == FoldMacro {
			if begins {
				macroDepth++
				_, operands := splitFirstWord(lowerTrim)
				name, _ := splitFirstWord(operands)
				macros[strings.TrimSuffix(name, ",")] = true
			} else {
				macroDepth = max(macroDepth-1, 0)
			}
			flow.opaque()
			continue
		}
		if macroDepth > 0 {
			continue
		}

		// Nothing is followed from one section to another.
		if secName, _, ok := parseSectionDirective(st.code); ok {
			activeSection = strings.ToLower(secName)
			flow.opaque()
			continue
		}

		inText := isTextSection(activeSection)

		rest := codeTrim
		if after, hadLabel := stripLeadingLabels(rest); hadLabel {
			flow.label(rest[:len(rest)-len(after)], inText && unsureDepth == 0)
			rest = strings.TrimSpace(after)
			if rest == "" {
				continue
			}
		}

		restLower := strings.ToLower(rest)
		word := firstWord(restLower)

		// Include directives may supply an exit stub or clobber/restore regs.
		if word == ".include" || word == "%include" || word == ".incbin" {
			if inText {
				lastTextWasNonInsn = true
			}
			flow.opaque()
			unclearLine = ln.num
			continue
		}

		switch word {
		case ".globl", ".global", "global":
			for name := range strings.SplitSeq(rest[len(word):], ",") {
				name, _, _ = strings.Cut(strings.TrimSpace(name), ":")
				flow.entered[name] = true
			}
		}

		// Other directives (.global, .intel_syntax, .align, data pseudo-ops).
		if strings.HasPrefix(word, ".") || strings.HasPrefix(word, "%") {
			switch name := word[1:]; {
			case strings.HasPrefix(name, "if"), name == "rept", name == "rep", name == "irp", name == "irpc":
				unsureDepth++
			case name == "endif", name == "endr", name == "endrep":
				unsureDepth = max(unsureDepth-1, 0)
			case !isConditionalDirective(name):
				continue
			}
			flow.opaque()
			unclearLine = ln.num
			continue
		}

		// Tokenize the instruction portion (with leading whitespace preserved only for col offset).
		tokens := tokenize(rules, rest)
		if len(tokens) == 0 || tokens[0].Start != 0 || (tokens[0].Kind != TokenMnemonic && tokens[0].Kind != TokenUnusualMnemonic) {
			// Unknown leading word (e.g. a macro invocation): treat conservatively.
			if inText && word != "" {
				lastTextWasNonInsn = true
			}
			flow.opaque()
			unclearLine = ln.num
			continue
		}

		runes := []rune(rest)
		mnem := strings.ToLower(string(runes[tokens[0].Start:tokens[0].End]))
		// rest is the end of the statement, spaces aside.
		lineNum, col, _ := ln.at(st.col + utf8.RuneCountInString(st.code[:strings.LastIndex(st.code, rest)]))

		if macros[mnem] {
			if inText {
				lastTextWasNonInsn = true
			}
			flow.opaque()
			unclearLine = ln.num
			continue
		}

		node := flowNode{line: int32(lineNum), col: int32(col)}
		// Handle repeat prefixes (implicitly read rcx).
		insnRest := strings.TrimSpace(rest[len(mnem):])
		if isRepPrefix(mnem) {
			node.rep, node.falls = true, true
			subToks := tokenize(rules, insnRest)
			if len(subToks) > 0 && subToks[0].Start == 0 && (subToks[0].Kind == TokenMnemonic || subToks[0].Kind == TokenUnusualMnemonic) {
				subRunes := []rune(insnRest)
				mnem = strings.ToLower(string(subRunes[subToks[0].Start:subToks[0].End]))
				insnRest = strings.TrimSpace(insnRest[len(mnem):])
			} else {
				flow.add(node)
				continue
			}
		}

		if inText {
			sawTextInsn = true
			lastTextLine = lineNum
			lastTextCol = col
			lastTextMnem = mnem
			// "int 3" is the breakpoint INT3, not a way out like "int 0x80".
			switch strings.TrimPrefix(insnRest, "$") {
			case "3", "0x3", "3h", "03h":
				if mnem == "int" {
					lastTextMnem = "int3"
				}
			}
			lastTextWasNonInsn = false
		}

		node.mnem, node.operands, node.falls = mnem, insnRest, fallsThrough(mnem)
		if mnem == "syscall" {
			hint, known := hints[lineNum]
			// A hint is for a line, so it does not say which of two calls it means.
			if lineNum == syscallLine {
				known = false
				flow.nodes[syscallNode].gen = localClobber.of(rcxBit | r11Bit)
			}
			syscallLine, syscallNode = lineNum, len(flow.nodes)
			switch {
			case known && neverReturns(hint.Spec.Number):
			case known && !replacesProgram(hint.Spec.Number) && cmp.Or(hint.LoadLine, lineNum) > unclearLine:
				node.gen = firmClobber.of(rcxBit | r11Bit)
			default:
				node.gen = localClobber.of(rcxBit | r11Bit)
			}
		}
		at := flow.add(node)
		switch {
		case mnem == "call" || mnem == "callq":
			flow.entered[flow.key(insnRest)] = true
		case unsureDepth == 0 && (strings.HasPrefix(mnem, "jmp") || isConditionalJump(mnem)):
			flow.jump(at, insnRest)
		}
	}

	for _, n := range flow.clobberedReads() {
		out = append(out, Mistake{Line: int(n.line), Col: int(n.col), Message: clobberMistakeMsg})
	}

	if sawTextInsn && !lastTextWasNonInsn && !isUnconditionalTerminator(lastTextMnem) {
		out = append(out, Mistake{Line: lastTextLine, Col: lastTextCol, Message: pastEndMistakeMsg})
	}

	slices.SortFunc(out, func(a, b Mistake) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Col, b.Col))
	})
	return slices.Clip(out)
}

// isConditionalDirective reports whether the directive name, without its '.' or
// '%', begins, divides or ends code that may not be assembled.
func isConditionalDirective(name string) bool {
	return strings.HasPrefix(name, "if") || strings.HasPrefix(name, "el") || name == "endif"
}

// neverReturns reports whether nothing runs after system call number:
// rt_sigreturn, exit and exit_group.
func neverReturns(number int) bool { return number == 15 || number == 60 || number == 231 }

// replacesProgram reports whether system call number is execve or execveat,
// after which the program goes on only if they failed. Few sources expect that.
func replacesProgram(number int) bool { return number == 59 || number == 322 }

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
	return isUnconditionalTerminator(mnem) || strings.HasPrefix(mnem, "j") || strings.HasPrefix(mnem, "loop")
}

func isImplicitRCXRead(mnem string) bool {
	switch mnem {
	case "loop", "loope", "loopne", "jrcxz", "jecxz":
		return true
	}
	return false
}

// isPureWriteMnemonic reports whether mnem does not read its destination
// register.
func isPureWriteMnemonic(mnem string, att bool) bool {
	if isPureWrite(mnem) {
		return true
	}
	// AT&T syntax may add the operand size, but pmovmskb and pextrq end in a
	// letter of their own.
	n := len(mnem) - 1
	return att && n > 0 && strings.IndexByte("bwlq", mnem[n]) >= 0 && isPureWrite(mnem[:n])
}

func isPureWrite(mnem string) bool {
	if strings.HasPrefix(mnem, "mov") && !isStringMov(mnem) {
		return true
	}
	switch mnem {
	case "lea", "pop", "popcnt", "lzcnt", "tzcnt", "bsf", "bsr", "rorx", "shlx", "shrx", "sarx",
		"andn", "bextr", "pext", "pdep", "blsi", "blsr", "blsmsk", "cvtsd2si", "cvttsd2si", "cvtss2si", "cvttss2si",
		"vcvtsd2si", "vcvttsd2si", "vcvtss2si", "vcvttss2si", "vmovd", "vmovq", "vmovmskps", "vmovmskpd",
		"pmovmskb", "vpmovmskb", "pextrb", "pextrw", "pextrd", "pextrq", "vpextrb", "vpextrw", "vpextrd", "vpextrq",
		"extractps", "vextractps", "rdrand", "rdseed":
		return true
	}
	return strings.HasPrefix(mnem, "set")
}

// onlyWrites reports whether an instruction with operands ops does not read its
// destination, if that is a register.
func onlyWrites(mnem string, ops []string, att bool) bool {
	return isPureWriteMnemonic(mnem, att) ||
		len(ops) == 3 && strings.HasPrefix(mnem, "imul") ||
		len(ops) == 2 && isZeroingIdiomatic(mnem, ops[0], ops[1], att)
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
func splitOperands(s string, rules dialect) []string {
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
