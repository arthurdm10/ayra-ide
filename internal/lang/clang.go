package lang

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const clangSymbol = `[A-Za-z_.$][\w.$@]*`

var (
	clangAssignRe = regexp.MustCompile(`^(` + clangSymbol + `)\s*==?\s*(.+)$`)
	clangEquRe    = regexp.MustCompile(`^(?i:\.(?:equ|equiv|set))\s+(` + clangSymbol + `)\s*,\s*(.+)$`)
	// clangTokenRe finds the numbers, symbols and operators of an expression.
	clangTokenRe = regexp.MustCompile(`\d\w*|` + clangSymbol + `|[][+*/%&|^<>()-]`)
	// clangLocalRefRe matches a reference to a numeric label, such as 1b.
	clangLocalRefRe = regexp.MustCompile(`^\d+[bf]$`)
	// clangExplicitRe matches operands both assemblers read the same way, or
	// that ask for memory outright.
	clangExplicitRe = regexp.MustCompile(`(?i):|\boffset\b|\bptr\b`)
	// clangAddendsRe matches the numbers added to a name.
	clangAddendsRe = regexp.MustCompile(`^(?:\s*[+-]\s*\d\w*)*$`)
)

// ClangMemoryConstants reports Intel-syntax operands in docID and the files it
// includes that Clang silently reads differently from GAS because they use a
// constant computed from positions, such as `len = . - msg`. Clang takes `len`
// alone for a memory address, and adds it to an address even where it is
// subtracted or scaled, as in `[rbp-len]`. The warning belongs to Clang builds
// only. A constant defined further down is not reported, because GAS reads
// memory there too.
func (idx *WorkspaceIndex) ClangMemoryConstants(docID string) []Mistake {
	if idx == nil {
		return nil
	}
	s := clangConstantScan{idx: idx, visited: make(map[string]bool), fromPositions: make(map[string]bool)}
	s.doc(docID)
	slices.SortFunc(s.found, func(a, b Mistake) int {
		return cmp.Or(cmp.Compare(a.DocID, b.DocID), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Col, b.Col))
	})
	return s.found
}

type clangConstantScan struct {
	idx     *WorkspaceIndex
	visited map[string]bool
	intel   bool
	// fromPositions holds the constants defined so far: true when computed from
	// positions, false when Clang knows the number at once.
	fromPositions map[string]bool
	found         []Mistake
}

func (s *clangConstantScan) doc(docID string) {
	if s.visited[docID] {
		return
	}
	s.visited[docID] = true

	includes := make(map[int]string)
	for _, inc := range s.idx.includes[docID] {
		includes[inc.Line] = inc.Target
	}
	var inComment bool
	line := 0
	for raw := range strings.SplitSeq(s.idx.files[docID], "\n") {
		line++
		var stmts []string
		stmts, inComment = SplitClangStatements(raw, inComment)
		for _, stmt := range stmts {
			stmt, _ = stripLeadingLabels(stmt)
			switch word := strings.ToLower(firstWord(stmt)); word {
			case ".intel_syntax":
				s.intel = true
				continue
			case ".att_syntax":
				s.intel = false
				continue
			case ".include":
				if resolved, ok := s.idx.resolveIncludePath(docID, includes[line]); ok {
					s.doc(resolved)
				}
				continue
			}
			def := clangAssignRe.FindStringSubmatch(stmt)
			if def == nil {
				def = clangEquRe.FindStringSubmatch(stmt)
			}
			if def != nil {
				s.define(def[1], def[2])
				continue
			}
			if !s.intel {
				continue
			}
			if name, message := s.misread(stmt); name != "" {
				s.found = append(s.found, Mistake{DocID: docID, Line: line, Col: symbolCol(raw, name), Message: message})
			}
		}
	}
}

// define records name = expr. An expression whose positions do not cancel out,
// such as `msg + 4`, is an address for both assemblers, so it is no constant.
func (s *clangConstantScan) define(name, expr string) {
	delete(s.fromPositions, name)
	if strings.ContainsAny(expr, `'"`) {
		return
	}
	var (
		signs      signTracker
		sum        int // positions added minus positions subtracted
		positional bool
	)
	for _, tok := range clangTokenRe.FindAllString(expr, -1) {
		if signs.operator(tok) {
			continue
		}
		fromPositions, isConstant := s.fromPositions[tok]
		switch {
		case isConstant:
			positional = positional || fromPositions
		case tok[0] < '0' || tok[0] > '9' || clangLocalRefRe.MatchString(tok):
			positional = true
			sum += signs.sign()
		}
		signs.operand()
	}
	if sum == 0 {
		s.fromPositions[name] = positional
	}
}

// misread returns the first constant in stmt's operands that Clang misreads
// and the warning about it, or "".
func (s *clangConstantScan) misread(stmt string) (name, message string) {
	word := firstWord(stmt)
	mnem := strings.ToLower(word)
	// These two macros of the bundled io64.s push their argument.
	macro := mnem == "print_dec" || mnem == "print_hex"
	if !macro && !isMnemonic(mnem) {
		return "", ""
	}
	// Both assemblers give these an address or refuse the constant.
	addressOnly := mnem == "lea" || mnem == "call" || isControlTransfer(mnem)

	for _, op := range splitOperands(stmt[len(word):]) {
		switch {
		case strings.ContainsAny(op, `'"`):
		case strings.Contains(op, "["):
			if name := s.signOrScaleLost(op); name != "" {
				return name, fmt.Sprintf("Clang ignores the minus sign or scale of `%s` in this address, but GAS does not;"+
					" give the whole value its own name first, such as `n = -%s`, and add that.", name, name)
			}
		case addressOnly || clangExplicitRe.MatchString(op):
		default:
			if name := s.firstPositional(op); name != "" {
				return name, fmt.Sprintf("Clang reads memory at address `%s` here, where GAS uses its value; %s.",
					name, valueAdvice(op, name, macro))
			}
		}
	}
	return "", ""
}

// valueAdvice says how to write op, which uses the constant name, so that both
// assemblers read it as a number. Clang accepts OFFSET only before a name with
// numbers added to it, and not in a macro argument.
func valueAdvice(op, name string, macro bool) string {
	rest, isFirst := strings.CutPrefix(op, name)
	switch {
	case macro:
		return fmt.Sprintf("load it into a register first, such as `mov rax, OFFSET %s`", name)
	case isFirst && clangAddendsRe.MatchString(rest):
		return fmt.Sprintf("write `OFFSET %s` for the value", op)
	default:
		return fmt.Sprintf("give the whole value its own name first, such as `n = %s`, and write `OFFSET n`", op)
	}
}

func (s *clangConstantScan) firstPositional(op string) string {
	for _, tok := range clangTokenRe.FindAllString(op, -1) {
		if s.fromPositions[tok] {
			return tok
		}
	}
	return ""
}

// signOrScaleLost returns the first constant that op, a memory operand,
// subtracts, multiplies or divides. Clang adds it as it is. A constant that is
// only added is read correctly.
func (s *clangConstantScan) signOrScaleLost(op string) string {
	toks := clangTokenRe.FindAllString(op, -1)
	var signs signTracker
	for i, tok := range toks {
		if signs.operator(tok) {
			continue
		}
		if s.fromPositions[tok] && (signs.sign() < 0 || scaled(toks, i)) {
			return tok
		}
		signs.operand()
	}
	return ""
}

// scaled reports whether an operator other than + and - applies to toks[i] or
// to parentheses around it.
func scaled(toks []string, i int) bool {
	isScale := func(i int) bool { return i >= 0 && i < len(toks) && strings.ContainsAny(toks[i], "*/%&|^<>") }
	if isScale(i-1) || isScale(i+1) {
		return true
	}
	depth := 0
	for j := i + 1; j < len(toks); j++ {
		switch toks[j] {
		case "(":
			depth++
		case ")":
			if depth > 0 {
				depth--
			} else if isScale(j + 1) {
				return true
			}
		}
	}
	return false
}

// signTracker follows the sign that applies to each operand of an expression.
// Its zero value is the start of one.
type signTracker struct {
	outer    []bool // whether each open parenthesis was in a negated group
	group    bool   // the current parentheses are negated
	negative bool   // a minus sign stands before the next operand
}

// operator consumes tok and reports whether it is an operator or bracket.
func (t *signTracker) operator(tok string) bool {
	switch tok {
	case "+":
		t.negative = false
	case "-":
		t.negative = true
	case "(":
		t.outer = append(t.outer, t.group)
		t.group = t.group != t.negative
		t.negative = false
	case ")":
		if n := len(t.outer); n > 0 {
			t.group, t.outer = t.outer[n-1], t.outer[:n-1]
		}
		t.negative = false
	case "[", "]":
		t.negative = false
	default:
		return strings.ContainsAny(tok, "*/%&|^<>")
	}
	return true
}

// sign returns 1 or -1 for the operand at the current place.
func (t *signTracker) sign() int {
	if t.group != t.negative {
		return -1
	}
	return 1
}

// operand moves past an operand.
func (t *signTracker) operand() { t.negative = false }

// symbolCol returns the 1-based column of the first whole-word use of name in
// line.
func symbolCol(line, name string) int {
	for _, m := range clangTokenRe.FindAllStringIndex(line, -1) {
		if line[m[0]:m[1]] == name {
			return utf8.RuneCountInString(line[:m[0]]) + 1
		}
	}
	return 1
}
