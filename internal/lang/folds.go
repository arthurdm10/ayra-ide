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

// foldEventKind is what a foldEvent says of its line.
type foldEventKind uint8

const (
	foldBlank        foldEventKind = iota // no code and no comment
	foldNote                              // a comment without code
	foldCode                              // code that says nothing else
	foldBegin                             // a block of foldEvent.block begins
	foldEnd                               // a block of foldEvent.block ends
	foldTextSection                       // a section with code begins
	foldOtherSection                      // another section begins
	foldName                              // a label is defined
	foldEntry                             // a name is exported, typed as a function or called
	foldJumped                            // a jump goes to a name
	foldAttached                          // a directive that is written above its label
	foldRuns                              // an instruction that the code after it follows
	foldStops                             // one after which code is reached only by a jump or call
)

// foldEvent is one thing in a source that decides about folds.
type foldEvent struct {
	name  string
	line  int32 // from 0, in its block
	kind  foldEventKind
	block FoldKind
}

// foldFacts is what folds need to know of a block of source. It does not depend
// on what stands above, such as an open macro: scanFolds sees to that.
type foldFacts struct {
	lines  int
	events []foldEvent // in order; what a repeated event would say is left out
}

func (f foldFacts) equal(o foldFacts) bool {
	return f.lines == o.lines && slices.Equal(f.events, o.events)
}

// FoldCache gives the FoldRegions of a source that is edited, reading only the
// lines that changed. The zero value is ready to use. It is not safe for
// concurrent use.
type FoldCache struct {
	blocks  blockCache[foldFacts]
	regions []FoldRegion
}

// Update returns the regions of src, which the caller must not change.
func (c *FoldCache) Update(docID, src, assembler string) []FoldRegion {
	rules := dialectOf(assembler, docID)
	change := c.blocks.update(rules, src, false, func(block string) foldFacts { return readFoldFacts(rules, block) })
	if change.new == 0 {
		return c.regions
	}
	// Most edits are in an operand or a comment and say nothing new.
	if !slices.EqualFunc(c.blocks.cut, c.blocks.facts[change.first:change.first+change.new], foldFacts.equal) {
		c.regions = foldRegions(c.blocks.facts)
	}
	return c.regions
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
	return foldRegions([]foldFacts{readFoldFacts(dialectOf(assembler, docID), src)})
}

// foldRegions is FoldRegions for the facts of the source's blocks.
func foldRegions(blocks []foldFacts) []FoldRegion {
	scan := scanFolds(blocks)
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

// readFoldFacts reads the facts of block.
func readFoldFacts(rules dialect, block string) foldFacts {
	r := foldReader{foldFacts: foldFacts{lines: strings.Count(block, "\n") + 1}}
	for ln := range codeLines(rules, block) {
		r.line = int32(ln.num - 1)
		if ln.isBlank() {
			// An empty line inside a block comment has no comment text of its own.
			if ln.comment != "" || ln.fixed {
				r.add(foldNote, "")
			} else {
				r.add(foldBlank, "")
			}
			continue
		}
		before := len(r.events)
		for _, st := range ln.stmts {
			r.statement(strings.Trim(st.code, " \t\r"))
		}
		// Code ends a comment, which may also stand in the block above.
		if len(r.events) == before && (before == 0 || r.events[before-1].kind == foldNote) {
			r.add(foldCode, "")
		}
	}
	if len(r.events) == 1 && r.events[0] == plainFold[0] {
		r.events = plainFold
	}
	return r.foldFacts
}

// plainFold are the events of most lines, which share them.
var plainFold = []foldEvent{{kind: foldRuns}}

// foldReader collects the events of a block.
type foldReader struct {
	foldFacts
	line int32
}

func (r *foldReader) add(kind foldEventKind, name string) {
	r.events = append(r.events, foldEvent{kind: kind, name: name, line: r.line})
}

func (r *foldReader) statement(code string) {
	op, rest := splitFirstWord(code)
	op = strings.ToLower(op)
	if kind, begins := foldBlock(op); kind != 0 {
		event := foldEvent{kind: foldEnd, line: r.line, block: kind}
		if begins {
			event.kind = foldBegin
		}
		r.events = append(r.events, event)
		return
	}
	if name, _, ok := parseSectionDirective(code); ok {
		name, _, _ = strings.Cut(name, ",")
		if isTextSection(strings.ToLower(name)) {
			r.add(foldTextSection, "")
		} else {
			r.add(foldOtherSection, "")
		}
		return
	}
	for {
		name, _, ok := parseLabelDef(code)
		if !ok {
			break
		}
		r.add(foldName, name)
		_, code, _ = strings.Cut(code, ":")
		code = strings.TrimLeft(code, " \t")
		op, rest = splitFirstWord(code)
		op = strings.ToLower(op)
	}
	switch {
	case op == "" || r.directive(strings.TrimPrefix(op, "["), rest):
	case strings.HasPrefix(op, ".") || strings.HasPrefix(op, "%"):
	default:
		r.instruction(op, rest)
	}
}

// scanFolds goes through the events of all blocks in order.
func scanFolds(blocks []foldFacts) *foldScan {
	lines := 0
	for i := range blocks {
		lines += blocks[i].lines
	}
	s := &foldScan{
		entries:  map[string]bool{},
		jumped:   map[string]bool{},
		attached: make([]bool, lines+1),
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
	first := 1 // line of the block
	for i := range blocks {
		for j := range blocks[i].events {
			e := &blocks[i].events[j]
			line := first + int(e.line)
			if e.kind == foldNote {
				s.attached[line] = true
				if comment == 0 {
					comment = line
				}
				continue
			}
			if comment > 0 {
				closeComment(line)
			}
			switch e.kind {
			case foldBlank:
				s.attached[line] = true
				continue
			case foldBegin:
				open = append(open, FoldRegion{Kind: e.block, Line: line})
				if e.block == FoldMacro {
					macros++
				}
				continue
			case foldEnd:
				// An end closes the nearest block of its kind, and any left open in it.
				for i, r := range slices.Backward(open) {
					if r.Kind != e.block {
						continue
					}
					for _, dropped := range open[i:] {
						if dropped.Kind == FoldMacro {
							macros--
						}
					}
					open = open[:i]
					r.End = line
					s.regions = append(s.regions, r)
					break
				}
				continue
			}
			if macros > 0 {
				continue // the body is not code of this place
			}
			switch e.kind {
			case foldTextSection, foldOtherSection:
				inText, afterStop = e.kind == foldTextSection, true
				s.sections = append(s.sections, line)
			case foldName:
				if inText {
					s.labels = append(s.labels, foldLabel{e.name, line, afterStop})
				}
			case foldEntry:
				s.entries[e.name] = true
			case foldJumped:
				s.jumped[e.name] = true
			case foldAttached:
				s.attached[line] = true
			case foldRuns, foldStops:
				afterStop = e.kind == foldStops
			}
		}
		first += blocks[i].lines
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
func (r *foldReader) directive(op, rest string) bool {
	switch op {
	case "global", ".global", ".globl":
		for name := range strings.SplitSeq(rest, ",") {
			name, _, _ = strings.Cut(strings.Trim(name, " \t]"), ":")
			r.add(foldEntry, strings.TrimSpace(name))
		}
	case ".type":
		name, kind, _ := strings.Cut(rest, ",")
		if strings.Contains(strings.ToLower(kind), "func") {
			r.add(foldEntry, strings.TrimSpace(name))
		}
	case ".align", ".balign", ".p2align", "align", ".hidden", ".local", ".weak":
	default:
		return false
	}
	r.add(foldAttached, "")
	return true
}

// instruction notes where op goes to and whether the code after it is reached
// only by a jump or call.
func (r *foldReader) instruction(op, operands string) {
	base := strings.TrimSuffix(op, "q")
	switch {
	case base == "call":
		r.add(foldEntry, branchTarget(operands))
	case op[0] == 'j' || strings.HasPrefix(op, "loop"):
		r.add(foldJumped, branchTarget(operands))
	}
	switch base {
	case "jmp", "ret", "hlt", "ud2":
		r.add(foldStops, "")
		return
	}
	if n := len(r.events); n == 0 || r.events[n-1].kind != foldRuns {
		r.add(foldRuns, "")
	}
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
