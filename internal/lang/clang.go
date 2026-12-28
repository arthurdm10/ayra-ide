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
	clangAssignRe = regexp.MustCompile(`^"?(` + clangSymbol + `)"?\s*==?\s*(.+)$`)
	clangEquRe    = regexp.MustCompile(`^(?i:\.(?:equ|equiv|set))\s+"?(` + clangSymbol + `)"?\s*,\s*(.+)$`)
	clangQuotedRe = regexp.MustCompile(`"(` + clangSymbol + `)"`)
	// clangTokenRe finds the numbers, symbols and operators of an expression.
	clangTokenRe = regexp.MustCompile(`\d\w*|` + clangSymbol + `|[][+*/%&|^<>~()-]`)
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
// memory there too. A macro is read where it is used: a constant written in its
// body is reported there, one passed to it at the call.
func (idx *WorkspaceIndex) ClangMemoryConstants(docID string) []Mistake {
	if idx == nil {
		return nil
	}
	s := clangConstantScan{
		idx:           idx,
		visited:       make(map[string]bool),
		macros:        make(map[string]*clangMacro),
		fromPositions: make(map[string]bool),
	}
	s.doc(docID)
	slices.SortFunc(s.found, compareMistakes)
	// A macro used twice reports its body twice.
	return slices.CompactFunc(s.found, func(a, b Mistake) bool { return compareMistakes(a, b) == 0 })
}

func compareMistakes(a, b Mistake) int {
	return cmp.Or(cmp.Compare(a.DocID, b.DocID), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Col, b.Col),
		cmp.Compare(a.Message, b.Message))
}

type clangConstantScan struct {
	idx     *WorkspaceIndex
	visited map[string]bool
	intel   bool
	macros  map[string]*clangMacro
	// open is the macro whose body is being read, nil outside one, and depth
	// the number of macros defined inside it that are still open.
	open  *clangMacro
	depth int
	// inMacros counts the statements read from macros, up to maxMacroStatements.
	inMacros int
	// argBytes counts the argument text filled in, up to maxMacroArgBytes.
	argBytes int
	// fromPositions holds the constants defined so far: true when computed from
	// positions, false when Clang knows the number at once.
	fromPositions map[string]bool
	found         []Mistake
}

// clangStmt is a statement as written, before macro arguments are filled in.
type clangStmt struct {
	docID string
	ln    codeLine // without its stmts, which are gone when a macro is read
	statement
	// caller is the statement that used the macro this one belongs to, or nil,
	// and args the values it gave the macro's parameters.
	caller *clangStmt
	args   map[string]clangArg
}

func (s *clangConstantScan) doc(docID string) {
	if s.visited[docID] {
		return
	}
	s.visited[docID] = true

	for ln, st := range statements(dialectGAS, s.idx.files[docID]) {
		if text := strings.TrimSpace(st.text); text != "" {
			s.read(text, &clangStmt{docID: docID, ln: ln, statement: st})
		}
	}
}

// read reads stmt, the text of at with macro arguments filled in.
func (s *clangConstantScan) read(stmt string, at *clangStmt) {
	stmt, _ = stripLeadingLabels(stmt)
	word := firstWord(stmt)
	directive := strings.ToLower(word)
	if s.open != nil {
		s.macroBody(directive, stmt, at)
		return
	}
	switch directive {
	case ".intel_syntax":
		s.intel = true
		return
	case ".att_syntax":
		s.intel = false
		return
	case ".include":
		// Only its own: a line can hold several, with a syntax switch between.
		first, end := at.col, at.col+utf8.RuneCountInString(at.code)
		for _, inc := range s.idx.includes[at.docID] {
			if start := inc.Start - at.ln.start; start < first || start >= end {
				continue
			}
			if resolved, ok := s.idx.resolveIncludePath(at.docID, inc.Target); ok {
				s.doc(resolved)
			}
		}
		return
	case ".macro":
		s.open = newClangMacro(stmt[len(word):])
		return
	case ".purgem":
		delete(s.macros, strings.TrimSpace(stmt[len(word):]))
		return
	}
	def := clangAssignRe.FindStringSubmatch(stmt)
	if def == nil {
		def = clangEquRe.FindStringSubmatch(stmt)
	}
	if def != nil {
		s.define(def[1], def[2])
		return
	}
	if macro := s.macros[word]; macro != nil {
		s.call(macro, stmt[len(word):], at)
		return
	}
	if s.intel {
		s.misread(stmt, at)
	}
}

// define records name = expr. An expression whose positions do not cancel out,
// such as `msg + 4`, is an address for both assemblers, so it is no constant.
func (s *clangConstantScan) define(name, expr string) {
	if name == "." { // moves the position; it defines nothing
		return
	}
	expr = plainExpr(expr)
	if strings.Contains(expr, `"`) {
		delete(s.fromPositions, name)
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
	// Only now may the old value go: `len = len + 1` reads it.
	if sum == 0 {
		s.fromPositions[name] = positional
	} else {
		delete(s.fromPositions, name)
	}
}

// plainExpr returns expr with numbers for its character literals and without
// the quotes around names: "len" is the symbol len. A " that is left belongs to
// a name that needs its quotes.
func plainExpr(expr string) string {
	return clangQuotedRe.ReplaceAllString(maskLiterals(expr, `'`), "$1")
}

// misread reports the first constant in stmt's operands that Clang misreads.
func (s *clangConstantScan) misread(stmt string, at *clangStmt) {
	word := firstWord(stmt)
	mnem := strings.ToLower(word)
	if mnem == "lock" {
		stmt = strings.TrimSpace(stmt[len(word):])
		word = firstWord(stmt)
		mnem = strings.ToLower(word)
	}
	// These two macros of the bundled io64.s push their argument.
	bundled := mnem == "print_dec" || mnem == "print_hex"
	if !bundled && !isMnemonic(mnem) {
		return
	}
	// Both assemblers give these an address or refuse the constant.
	addressOnly := mnem == "lea" || mnem == "call" || isControlTransfer(mnem)

	for _, written := range splitOperands(stmt[len(word):], dialectGAS) {
		op := plainExpr(written)
		switch {
		case strings.Contains(op, `"`): // not a constant this scan knows
		case strings.Contains(op, "["):
			if name := s.signOrScaleLost(op); name != "" {
				from, col := at.origin(name)
				where, fix, value := "this address", "give", name
				if from != at {
					where, fix, value = "an address inside this macro", "in the macro, give", "\\x` for a parameter `x"
				}
				s.report(from, col, fmt.Sprintf("Clang ignores the minus sign or scale of `%s` in %s, but GAS does not;"+
					" %s the whole value its own name first, such as `n = -%s`, and add that.", name, where, fix, value))
				return
			}
		case addressOnly || clangExplicitRe.MatchString(op):
		default:
			if name := s.firstPositional(op); name != "" {
				from, col := at.origin(name)
				s.report(from, col, fmt.Sprintf("Clang reads memory at address `%s` here, where GAS uses its value; %s.",
					name, valueAdvice(written, name, bundled || from != at)))
				return
			}
		}
	}
}

func (s *clangConstantScan) report(at *clangStmt, col int, message string) {
	line, col, _ := at.ln.at(at.col + max(1, col) - 1)
	s.found = append(s.found, Mistake{DocID: at.docID, Line: line, Col: col, Message: message})
}

// origin returns the statement that wrote name, which is at itself or the macro
// call that passed it in, and the column of name there, or 0.
func (at *clangStmt) origin(name string) (from *clangStmt, col int) {
	part, before := at.code, 0
	for {
		if col := symbolCol(part, name); col > 0 {
			return at, before + col
		}
		if at.caller == nil {
			return at, 0
		}
		part, before = at.passed(part, name)
		at = at.caller
	}
}

// valueAdvice says how to write op, which uses the constant name, so that both
// assemblers read it as a number. Clang accepts OFFSET only before a name with
// numbers added to it. In a macro argument the space after OFFSET would start
// another argument.
func valueAdvice(op, name string, macroArg bool) string {
	rest, isFirst := strings.CutPrefix(plainExpr(op), name)
	switch {
	case macroArg:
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
	isScale := func(i int) bool { return i >= 0 && i < len(toks) && strings.ContainsAny(toks[i], "*/%&|^<>~") }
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
	depth = 0
	for j := i - 1; j >= 0; j-- {
		switch toks[j] {
		case ")":
			depth++
		case "(":
			if depth > 0 {
				depth--
			} else if isScale(j - 1) {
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
	case "+": // unary or binary, it keeps the sign: operand has reset it
	case "-":
		t.negative = !t.negative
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
		return strings.ContainsAny(tok, "*/%&|^<>~")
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
// line, or 0. A macro parameter, written \name, is not a use. A name inside
// "..." is one: symbols and macro arguments can be quoted.
func symbolCol(line, name string) int {
	code := maskLiterals(line, `'`)
	for _, m := range clangTokenRe.FindAllStringIndex(code, -1) {
		if code[m[0]:m[1]] == name && !strings.HasSuffix(code[:m[0]], `\`) {
			return utf8.RuneCountInString(code[:m[0]]) + 1
		}
	}
	return 0
}
