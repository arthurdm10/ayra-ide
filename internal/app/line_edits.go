package app

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// lineEdit says that old lines of a text, from 1-based line at on, became new
// lines. by is how far the edits above it moved the lines.
type lineEdit struct{ at, old, new, by int }

// lineEdits are the separate edits of one change, from top to bottom.
type lineEdits []lineEdit

// typedEdits returns the smallest single edit that turns old into new, or none
// when the number of lines is the same and no line has to move. It is cheap
// enough for every key; separate changes made in one step count as one edit that
// spans them.
func typedEdits(old, new string) lineEdits {
	if strings.Count(old, "\n") == strings.Count(new, "\n") {
		return nil
	}
	return lineEdits(nil).diff(strings.Split(old, "\n"), strings.Split(new, "\n"), 1, 0)
}

// maxDiffDepth bounds the time reloadEdits takes, whatever the texts are.
const maxDiffDepth = 16

// reloadEdits returns the edits that turn old into new when another program
// made the change, which can be in many places.
func reloadEdits(old, new string) lineEdits {
	if old == new {
		return nil
	}
	return lineEdits(nil).diff(strings.Split(old, "\n"), strings.Split(new, "\n"), 1, maxDiffDepth)
}

// diff appends the edits that turn the lines a, the first of which is line at,
// into b. This is a patience diff: the lines that occur once in both texts split
// them, and the parts are compared the same way, at most depth times.
func (es lineEdits) diff(a, b []string, at, depth int) lineEdits {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
		at++
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if len(a) == 0 && len(b) == 0 {
		return es
	}
	var common []linePair
	if depth > 0 && len(a) > 0 && len(b) > 0 {
		common = uniqueCommonLines(a, b)
	}
	if len(common) == 0 {
		e := lineEdit{at: at, old: len(a), new: len(b)}
		if n := len(es); n > 0 {
			e.by = es[n-1].by + es[n-1].new - es[n-1].old
		}
		return append(es, e)
	}
	var from linePair
	for _, p := range common {
		es = es.diff(a[from.a:p.a], b[from.b:p.b], at+from.a, depth-1)
		from = linePair{p.a + 1, p.b + 1}
	}
	return es.diff(a[from.a:], b[from.b:], at+from.a, depth-1)
}

// linePair is the index of one line in two texts.
type linePair struct{ a, b int }

// uniqueCommonLines returns the longest list of lines that occur once in a and
// once in b and are in the same order in both.
func uniqueCommonLines(a, b []string) []linePair {
	type place struct {
		linePair
		inA, inB int
	}
	places := make(map[string]*place, len(a))
	for i, line := range a {
		p := places[line]
		if p == nil {
			p = &place{}
			places[line] = p
		}
		p.a = i
		p.inA++
	}
	for i, line := range b {
		if p := places[line]; p != nil {
			p.b = i
			p.inB++
		}
	}

	// Longest increasing subsequence of the places in b, taken in the order of a.
	type link struct {
		linePair
		prev int
	}
	var links []link
	var tails []int // tails[n] ends the list of n+1 lines that ends highest in b
	for _, line := range a {
		p := places[line]
		if p.inA != 1 || p.inB != 1 {
			continue
		}
		n, _ := slices.BinarySearchFunc(tails, p.b, func(l, b int) int { return cmp.Compare(links[l].b, b) })
		prev := -1
		if n > 0 {
			prev = tails[n-1]
		}
		if n == len(tails) {
			tails = append(tails, 0)
		}
		tails[n] = len(links)
		links = append(links, link{p.linePair, prev})
	}
	out := make([]linePair, len(tails))
	if len(tails) > 0 {
		for i, l := len(tails)-1, tails[len(tails)-1]; i >= 0; i-- {
			out[i] = links[l].linePair
			l = links[l].prev
		}
	}
	return out
}

// shift returns where 1-based line is after the edits, as lineEdit.shift does.
func (es lineEdits) shift(line int) (shifted int, kept bool) {
	// The last edit that starts at line or above it has moved it the most.
	i, _ := slices.BinarySearchFunc(es, line+1, func(e lineEdit, line int) int { return cmp.Compare(e.at, line) })
	if i == 0 {
		return line, true
	}
	shifted, kept = es[i-1].shift(line)
	if shifted > 0 {
		shifted += es[i-1].by
	}
	return shifted, kept
}

// shift returns where 1-based line is after this edit alone. kept is false when the
// line is gone: it is then the last line that replaced it, or 0 for none.
func (e lineEdit) shift(line int) (shifted int, kept bool) {
	switch {
	case line < e.at+min(e.old, e.new):
		return line, true
	case line >= e.at+e.old:
		return line + e.new - e.old, true
	case e.new > 0:
		return e.at + e.new - 1, false
	}
	return 0, false
}

// linesEditedLocked keeps line numbers on their text after document id changed
// from old to new in the editor. Every change of a document's text has to pass
// through here or through linesReloadedLocked.
func (c *Controller) linesEditedLocked(id, old, new string) {
	c.moveLinesLocked(id, old, typedEdits(old, new))
}

// linesReloadedLocked is linesEditedLocked for a text read again from disk.
func (c *Controller) linesReloadedLocked(id, old, new string) {
	c.moveLinesLocked(id, old, reloadEdits(old, new))
}

// moveLinesLocked applies edits of the text old of document id to breakpoints,
// the trace, the marks that a build or a debug session left, and the table that
// finds the lines the session was built from.
func (c *Controller) moveLinesLocked(id, old string, edits lineEdits) {
	if len(edits) == 0 {
		return
	}
	lost := false
	if set := c.breakpoints[id]; len(set) > 0 {
		next := make(map[int]BreakpointOptions, len(set))
		for _, line := range slices.Sorted(maps.Keys(set)) {
			to, kept := edits.shift(line)
			lost = lost || !kept
			if _, taken := next[to]; to > 0 && !taken {
				next[to] = set[line]
			}
		}
		c.breakpoints[id] = next
		if len(next) == 0 {
			delete(c.breakpoints, id)
		}
	}
	if c.trace.ID != 0 && c.trace.Spec.DocID == id {
		to, kept := edits.shift(c.trace.Spec.Line)
		lost = lost || !kept
		c.trace.Spec.Line = to
		if to == 0 {
			c.trace = TraceState{}
		}
	}
	if c.stopDocID == id && c.activeLine > 0 {
		c.activeLine, _ = edits.shift(c.activeLine)
	}
	if set := c.coverage.byDoc[id]; len(set) > 0 {
		next := make(map[int]bool, len(set))
		for line := range set {
			if to, kept := edits.shift(line); kept {
				next[to] = true
			}
		}
		c.coverage.byDoc[id] = next
	}
	c.history.buf = slices.Clone(c.history.buf) // snapshots still read the old one
	for i := range c.history.buf {
		if e := &c.history.buf[i]; e.DocID == id && e.Line > 0 {
			e.Line, _ = edits.shift(e.Line)
		}
	}
	for i := range c.diags {
		if d := &c.diags[i]; d.DocID == id && d.Line > 0 {
			d.Line, _ = edits.shift(d.Line)
			c.diagVersion++
		}
	}
	if c.builtLines != nil {
		lines, ok := c.builtLines[id]
		if !ok {
			lines = make([]int, strings.Count(old, "\n")+1)
			for i := range lines {
				lines[i] = i + 1
			}
		}
		var next []int
		from := 0
		for _, e := range edits {
			keep := min(e.old, e.new)
			next = append(next, lines[from:e.at-1+keep]...)
			next = append(next, make([]int, e.new-keep)...) // built from no line
			from = e.at - 1 + e.old
		}
		c.builtLines[id] = append(next, lines[from:]...)
	}
	if lost {
		c.syncBreakpointsLocked()
	}
}

// builtLineLocked returns the line of the debugged program's source that is now
// line of document id, or 0 when that line was added since.
func (c *Controller) builtLineLocked(id string, line int) int {
	lines, edited := c.builtLines[id]
	switch {
	case !edited:
		return line
	case line < 1 || line > len(lines):
		return 0
	}
	return lines[line-1]
}

// editorLineLocked is the reverse of builtLineLocked: 0 means that the line was
// deleted.
func (c *Controller) editorLineLocked(id string, built int) int {
	lines, edited := c.builtLines[id]
	if !edited || built < 1 {
		return built
	}
	return slices.Index(lines, built) + 1
}
