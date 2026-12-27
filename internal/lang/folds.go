package lang

import (
	"cmp"
	"slices"
	"strings"
)

// FoldKind says what a FoldRegion covers.
type FoldKind uint8

const (
	// FoldFunction is a function: from its label to just before the next one.
	FoldFunction FoldKind = iota + 1
	// FoldLabel is a label inside a function, up to the next label.
	FoldLabel
	// FoldMacro is a multi-line macro definition.
	FoldMacro
	// FoldSection is a section, up to the next section directive.
	FoldSection
	// FoldComment is a run of at least minFoldComment comment lines.
	FoldComment
	// FoldConditional is a conditional assembly block.
	FoldConditional
)

// minFoldComment is the fewest comment lines worth folding.
const minFoldComment = 3

// FoldRegion is a part of a source that an editor can fold. Line stays visible
// and the lines after it up to End are hidden. Both are 1-based and End is
// always greater than Line.
type FoldRegion struct {
	Kind      FoldKind
	Line, End int
}

// Contains reports whether the 1-based line is in the region, its first line
// included.
func (r FoldRegion) Contains(line int) bool { return r.Line <= line && line <= r.End }

// isBlock reports whether a directive ends the region.
func (r FoldRegion) isBlock() bool { return r.Kind == FoldMacro || r.Kind == FoldConditional }

// foldLabel is a label in a code section, as the first pass finds it.
type foldLabel struct {
	name string
	line int
	// afterStop says that the code above cannot run into the label.
	afterStop bool
}

// foldScan is what FoldRegions gathers from a source before it knows which
// labels are functions.
type foldScan struct {
	regions  []FoldRegion // macros, conditionals and comments
	sections []int
	labels   []foldLabel
	entries  map[string]bool // names that are exported, typed as functions or called
	jumped   map[string]bool // names that a jump goes to
	attached []bool          // by 1-based line: belongs to what comes below it
}

// FoldRegions returns the parts of src that can be folded, in order of their
// first line, with an enclosing region before those inside it. Regions nest and
// never cross, and no two start on the same line.
//
// Assembly does not mark where a function ends, so a function goes on until the
// next one. A label starts a function if it is _start or main, is exported, is
// called, or if the code above it cannot fall through and nothing jumps to it.
// A function that is reached only through a pointer and that the code above
// falls into is therefore taken for a part of the one above.
//
// assembler decides how literals and comments are read, as in ExtractOutline.
func FoldRegions(docID, src, assembler string) []FoldRegion {
	if src == "" {
		return nil
	}
	scan := scanFolds(dialectOf(assembler, docID), src)
	last := len(scan.attached) - 1

	// end returns the last line of a region that stops before the line next.
	end := func(next int) int {
		next--
		for next > 0 && scan.attached[next] {
			next--
		}
		return next
	}
	regions := scan.regions
	for i, line := range scan.sections {
		next := last + 1
		if i+1 < len(scan.sections) {
			next = scan.sections[i+1]
		}
		regions = append(regions, FoldRegion{FoldSection, line, end(next)})
	}

	// From the bottom up, so that the next label and function are known.
	nextLabel, nextFunc := last+1, last+1
	section := len(scan.sections) - 1
	for _, l := range slices.Backward(scan.labels) {
		for section >= 0 && scan.sections[section] > l.line {
			nextLabel, nextFunc = scan.sections[section], scan.sections[section]
			section--
		}
		if scan.isFunction(l) {
			regions = append(regions, FoldRegion{FoldFunction, l.line, end(nextFunc)})
			nextFunc = l.line
		} else {
			regions = append(regions, FoldRegion{FoldLabel, l.line, end(nextLabel)})
		}
		nextLabel = l.line
	}
	return nestFolds(regions)
}

// isFunction reports whether l starts a function; see FoldRegions.
func (s *foldScan) isFunction(l foldLabel) bool {
	switch {
	case isLocalName(l.name) || l.name[0] >= '0' && l.name[0] <= '9':
		return false
	case l.name == "_start" || l.name == "main" || s.entries[l.name]:
		return true
	}
	return l.afterStop && !s.jumped[l.name]
}

func scanFolds(rules dialect, src string) *foldScan {
	s := &foldScan{
		entries:  map[string]bool{},
		jumped:   map[string]bool{},
		attached: make([]bool, 1, strings.Count(src, "\n")+2),
	}
	var (
		open      []FoldRegion // macros and conditionals without their end yet
		macros    int          // how many of them are macros
		comment   int          // first line of the current run of comment lines, or 0
		inText    = true
		afterStop = true
	)
	closeComment := func(next int) {
		if comment > 0 && next-comment >= minFoldComment {
			s.regions = append(s.regions, FoldRegion{FoldComment, comment, next - 1})
		}
		comment = 0
	}
	for ln := range codeLines(rules, src) {
		blank := ln.isBlank()
		s.attached = append(s.attached, blank)
		// An empty line inside a block comment has no comment text of its own.
		if blank && (ln.comment != "" || ln.fixed) {
			if comment == 0 {
				comment = ln.num
			}
			continue
		}
		closeComment(ln.num)
		if blank {
			continue
		}
		for _, st := range ln.stmts {
			code := strings.Trim(st.code, " \t\r")
			op, rest := splitFirstWord(code)
			op = strings.ToLower(op)
			if kind, begins := foldBlock(op); kind != 0 {
				if begins {
					open = append(open, FoldRegion{Kind: kind, Line: ln.num})
					if kind == FoldMacro {
						macros++
					}
					continue
				}
				// An end closes the nearest block of its kind, and any left open in it.
				for i, r := range slices.Backward(open) {
					if r.Kind != kind {
						continue
					}
					for _, dropped := range open[i:] {
						if dropped.Kind == FoldMacro {
							macros--
						}
					}
					open = open[:i]
					r.End = ln.num
					s.regions = append(s.regions, r)
					break
				}
				continue
			}
			if macros > 0 {
				continue // the body is not code of this place
			}
			if name, _, ok := parseSectionDirective(code); ok {
				name, _, _ = strings.Cut(name, ",")
				inText, afterStop = isTextSection(strings.ToLower(name)), true
				s.sections = append(s.sections, ln.num)
				continue
			}
			for {
				name, _, ok := parseLabelDef(code)
				if !ok {
					break
				}
				if inText {
					s.labels = append(s.labels, foldLabel{name, ln.num, afterStop})
				}
				_, code, _ = strings.Cut(code, ":")
				code = strings.TrimLeft(code, " \t")
				op, rest = splitFirstWord(code)
				op = strings.ToLower(op)
			}
			if op == "" {
				continue
			}
			if s.directive(strings.TrimPrefix(op, "["), rest) {
				s.attached[ln.num] = true
				continue
			}
			if strings.HasPrefix(op, ".") || strings.HasPrefix(op, "%") {
				continue
			}
			afterStop = s.instruction(op, rest)
		}
	}
	closeComment(len(s.attached))
	return s
}

// foldBlock returns the kind of block that the directive op begins or ends, or 0.
func foldBlock(op string) (kind FoldKind, begins bool) {
	switch op {
	case ".macro", "%macro", "%imacro", "%rmacro", "%irmacro":
		return FoldMacro, true
	case ".endm", "%endmacro", "%endm":
		return FoldMacro, false
	case ".endif", "%endif":
		return FoldConditional, false
	}
	if strings.HasPrefix(op, ".if") || strings.HasPrefix(op, "%if") {
		return FoldConditional, true
	}
	return 0, false
}

// directive notes the names that op declares and reports whether it is one that
// is written above the label it is about.
func (s *foldScan) directive(op, rest string) bool {
	switch op {
	case "global", ".global", ".globl":
		for name := range strings.SplitSeq(rest, ",") {
			name, _, _ = strings.Cut(strings.Trim(name, " \t]"), ":")
			s.entries[strings.TrimSpace(name)] = true
		}
		return true
	case ".type":
		name, kind, _ := strings.Cut(rest, ",")
		if strings.Contains(strings.ToLower(kind), "func") {
			s.entries[strings.TrimSpace(name)] = true
		}
		return true
	case ".align", ".balign", ".p2align", "align", ".hidden", ".local", ".weak":
		return true
	}
	return false
}

// instruction notes where op goes to and reports whether the code after it is
// reached only by a jump or call.
func (s *foldScan) instruction(op, operands string) (stops bool) {
	base := strings.TrimSuffix(op, "q")
	switch {
	case base == "call":
		s.entries[branchTarget(operands)] = true
	case op[0] == 'j' || strings.HasPrefix(op, "loop"):
		s.jumped[branchTarget(operands)] = true
	}
	switch base {
	case "jmp", "ret", "hlt", "ud2":
		return true
	}
	return false
}

// branchTarget returns the symbol in the operand of a jump or call, such as
// "foo" in "short foo" and "foo@PLT".
func branchTarget(operand string) string {
	for field := range strings.FieldsSeq(operand) {
		switch strings.ToLower(field) {
		case "short", "near", "far", "strict":
			continue
		}
		name, _, _ := strings.Cut(field, "@")
		return name
	}
	return ""
}

// nestFolds sorts regions, drops those that hide nothing or start where another
// does, and shortens the ones that cross another.
func nestFolds(regions []FoldRegion) []FoldRegion {
	slices.SortStableFunc(regions, func(a, b FoldRegion) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(b.End, a.End))
	})
	var around []int // indexes of the regions that the current one starts in
	for i := range regions {
		r := &regions[i]
		around = slices.DeleteFunc(around, func(j int) bool { return regions[j].End < r.Line })
		for _, j := range around {
			outer := &regions[j]
			// Only a block has its end written in the source. It stays visible when
			// something inside the block is folded.
			if outer.isBlock() {
				r.End = min(r.End, outer.End-1)
			} else if r.End > outer.End {
				if r.isBlock() {
					outer.End = r.Line - 1
				} else {
					r.End = outer.End
				}
			}
		}
		around = append(around, i)
	}
	line := 0
	return slices.DeleteFunc(regions, func(r FoldRegion) bool {
		if r.End <= r.Line || r.Line == line {
			return true
		}
		line = r.Line
		return false
	})
}
