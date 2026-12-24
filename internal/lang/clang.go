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
	clangTokenRe = regexp.MustCompile(`\d\w*|` + clangSymbol + `|[-+()]`)
	// clangLocalRefRe matches a reference to a numeric label, such as 1b.
	clangLocalRefRe = regexp.MustCompile(`^\d+[bf]$`)
	// clangExplicitRe matches operands both assemblers read the same way, or
	// that ask for memory outright.
	clangExplicitRe = regexp.MustCompile(`(?i)[\[:'"]|\boffset\b|\bptr\b`)
)

// ClangMemoryConstants reports Intel-syntax operands in docID and the files it
// includes that GAS reads as a number but Clang as a memory address: constants
// computed from positions, such as `len = . - msg`. Clang assembles them
// without a message and the program usually crashes, so the warning belongs to
// Clang builds only. A constant defined further down is not reported, because
// GAS reads memory there too.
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
			if name := s.misread(stmt); s.intel && name != "" {
				s.found = append(s.found, Mistake{
					DocID: docID,
					Line:  line,
					Col:   symbolCol(raw, name),
					Message: fmt.Sprintf("Clang reads memory at address `%s` here, where GAS uses its value;"+
						" write `OFFSET %s` for the value.", name, name),
				})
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
		outer      []int // signs outside the open parentheses
		group      = 1   // sign of the current parentheses
		sign       = 1   // sign of the next operand within them
		sum        int   // positions added minus positions subtracted
		positional bool
	)
	for _, tok := range clangTokenRe.FindAllString(expr, -1) {
		switch tok {
		case "+":
			sign = 1
			continue
		case "-":
			sign = -1
			continue
		case "(":
			outer = append(outer, group)
			group *= sign
			sign = 1
			continue
		case ")":
			if n := len(outer); n > 0 {
				group, outer = outer[n-1], outer[:n-1]
			}
			sign = 1
			continue
		}
		fromPositions, isConstant := s.fromPositions[tok]
		switch {
		case isConstant:
			positional = positional || fromPositions
		case tok[0] < '0' || tok[0] > '9' || clangLocalRefRe.MatchString(tok):
			positional = true
			sum += group * sign
		}
		sign = 1
	}
	if sum == 0 {
		s.fromPositions[name] = positional
	}
}

// misread returns the first constant in stmt's operands that Clang takes for
// an address, or "".
func (s *clangConstantScan) misread(stmt string) string {
	mnem := strings.ToLower(firstWord(stmt))
	if !isMnemonic(mnem) || mnem == "lea" || mnem == "call" || isControlTransfer(mnem) {
		return ""
	}
	for _, op := range splitOperands(stmt[len(mnem):]) {
		if clangExplicitRe.MatchString(op) {
			continue
		}
		for _, tok := range clangTokenRe.FindAllString(op, -1) {
			if s.fromPositions[tok] {
				return tok
			}
		}
	}
	return ""
}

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
