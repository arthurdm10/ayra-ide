package app

import (
	"maps"
	"slices"
	"strings"
)

// lineEdit says that old lines of a text, from 1-based line at on, became new
// lines.
type lineEdit struct{ at, old, new int }

// diffLines returns the smallest edit that turns old into new, or false when
// the number of lines is the same and no line has to move. Separate changes made
// in one step count as one edit that spans them.
func diffLines(old, new string) (lineEdit, bool) {
	if strings.Count(old, "\n") == strings.Count(new, "\n") {
		return lineEdit{}, false
	}
	a, b := strings.Split(old, "\n"), strings.Split(new, "\n")
	head := 0
	for head < min(len(a), len(b)) && a[head] == b[head] {
		head++
	}
	a, b = a[head:], b[head:]
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return lineEdit{at: head + 1, old: len(a), new: len(b)}, true
}

// shift returns where 1-based line is after the edit. kept is false when the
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
// from old to new: breakpoints, the trace, the marks that a build or a debug
// session left, and the table that finds the lines the session was built from. Every change of a
// document's text has to pass through here.
func (c *Controller) linesEditedLocked(id, old, new string) {
	edit, ok := diffLines(old, new)
	if !ok {
		return
	}
	lost := false
	if set := c.breakpoints[id]; len(set) > 0 {
		next := make(map[int]BreakpointOptions, len(set))
		for _, line := range slices.Sorted(maps.Keys(set)) {
			to, kept := edit.shift(line)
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
		to, kept := edit.shift(c.trace.Spec.Line)
		lost = lost || !kept
		c.trace.Spec.Line = to
		if to == 0 {
			c.trace = TraceState{}
		}
	}
	if c.stopDocID == id && c.activeLine > 0 {
		c.activeLine, _ = edit.shift(c.activeLine)
	}
	if set := c.coverage.byDoc[id]; len(set) > 0 {
		next := make(map[int]bool, len(set))
		for line := range set {
			if to, kept := edit.shift(line); kept {
				next[to] = true
			}
		}
		c.coverage.byDoc[id] = next
	}
	c.history.buf = slices.Clone(c.history.buf) // snapshots still read the old one
	for i := range c.history.buf {
		if e := &c.history.buf[i]; e.DocID == id && e.Line > 0 {
			e.Line, _ = edit.shift(e.Line)
		}
	}
	for i := range c.diags {
		if d := &c.diags[i]; d.DocID == id && d.Line > 0 {
			d.Line, _ = edit.shift(d.Line)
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
		from, keep := edit.at-1, min(edit.old, edit.new)
		c.builtLines[id] = slices.Replace(lines, from+keep, from+edit.old, make([]int, edit.new-keep)...)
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
