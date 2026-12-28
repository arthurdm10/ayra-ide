package lang

import (
	"slices"
	"strings"
	"testing"
)

// refFoldLabel is a label in a code section, as the first pass finds it.
type refFoldLabel struct {
	name string
	line int
	// afterStop says that the code above cannot run into the label.
	afterStop bool
}

// refFoldScan is what FoldRegions gathers from a source before it knows which
// labels are functions.
type refFoldScan struct {
	regions  []FoldRegion // macros, conditionals and comments
	sections []int
	labels   []refFoldLabel
	entries  map[string]bool // names that are exported, typed as functions or called
	jumped   map[string]bool // names that a jump goes to
	attached []bool          // by 1-based line: belongs to what comes below it
}

// foldRegionsReference is FoldRegions as it was when it read the whole source
// on each edit. It returns the parts of src that can be folded, in order of their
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
func foldRegionsReference(docID, src, assembler string) []FoldRegion {
	if src == "" {
		return nil
	}
	scan := refScanFolds(dialectOf(assembler, docID), src)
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
func (s *refFoldScan) isFunction(l refFoldLabel) bool {
	switch {
	case isLocalName(l.name) || l.name[0] >= '0' && l.name[0] <= '9':
		return false
	case l.name == "_start" || l.name == "main" || s.entries[l.name]:
		return true
	}
	return l.afterStop && !s.jumped[l.name]
}

func refScanFolds(rules dialect, src string) *refFoldScan {
	s := &refFoldScan{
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
					s.labels = append(s.labels, refFoldLabel{name, ln.num, afterStop})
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

// directive notes the names that op declares and reports whether it is one that
// is written above the label it is about.
func (s *refFoldScan) directive(op, rest string) bool {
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
func (s *refFoldScan) instruction(op, operands string) (stops bool) {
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

func TestFoldCacheMatchesReference(t *testing.T) {
	t.Parallel()
	randomEdits(t, func() func(*testing.T, string, string) {
		var c FoldCache
		return func(t *testing.T, src, assembler string) {
			want := foldRegionsReference("a.s", src, assembler)
			assertItems(t, want, FoldRegions("a.s", src, assembler), "the whole source")
			assertItems(t, want, c.Update("a.s", src, assembler), "the changed lines")
		}
	})
}
