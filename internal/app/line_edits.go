package app

import (
	"cmp"
	"hash/maphash"
	"maps"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/workspace"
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

// reloadEdits returns the edits that turn old into new when the changes can be
// in many places, as after another program wrote the file.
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

// unchanged returns where 1-based line is after the edits, or false when it is
// among the lines that one of them replaced. Unlike shift, it never takes a
// replaced line for a kept one, so its text is the same as before.
func (es lineEdits) unchanged(line int) (int, bool) {
	i, _ := slices.BinarySearchFunc(es, line+1, func(e lineEdit, line int) int { return cmp.Compare(e.at, line) })
	if i == 0 {
		return line, true
	}
	e := es[i-1]
	if line < e.at+e.old {
		return 0, false
	}
	return line + e.by + e.new - e.old, true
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
	old, new = editorText(old), editorText(new)
	c.moveLinesLocked(id, old, new, typedEdits(old, new))
}

// linesReloadedLocked is linesEditedLocked for a text read again from disk.
func (c *Controller) linesReloadedLocked(id, old, new string) {
	old, new = editorText(old), editorText(new)
	c.moveLinesLocked(id, old, new, reloadEdits(old, new))
}

// closeTabLocked closes tab id and reports whether it was open. What is kept by
// line, such as breakpoints, moves back to the saved text, which is remembered so
// that openTabLocked can follow what another program changes in the closed file.
func (c *Controller) closeTabLocked(id string) bool {
	doc, _ := c.ws.DocumentByID(id)
	if !c.ws.CloseTab(id) {
		return false
	}
	if doc.Scratch {
		return true
	}
	if doc.Dirty {
		c.linesReloadedLocked(id, doc.Content, doc.SavedContent)
	}
	if c.closedTexts == nil {
		c.closedTexts = make(map[string]string)
	}
	c.closedTexts[id] = doc.SavedContent
	if !doc.Deleted {
		c.setDiskCacheLocked(doc, doc.SavedContent) // the index read the tab until now
	}
	return true
}

// openTabLocked opens or focuses the workspace file relPath. Every file opened in
// the current workspace has to pass through here; see closeTabLocked.
func (c *Controller) openTabLocked(relPath string) (workspace.Document, error) {
	doc, err := c.ws.OpenFile(relPath)
	if err == nil {
		c.linesReopenedLocked(doc)
	}
	return doc, err
}

func (c *Controller) linesReopenedLocked(doc workspace.Document) {
	if old, ok := c.closedTexts[doc.ID]; ok {
		delete(c.closedTexts, doc.ID)
		c.linesReloadedLocked(doc.ID, old, doc.Content)
	}
}

// moveLinesLocked applies edits, which turn the text old of document id into new,
// to breakpoints, the trace, the marks that a build or a debug session left, and
// the table that finds the lines the session was built from. Breakpoints that an
// earlier edit removed come back when new is the text they were removed from.
func (c *Controller) moveLinesLocked(id, old, new string, edits lineEdits) {
	if len(c.breakpoints[id]) > 0 && old != new {
		c.saveBreakpointsSoonLocked() // also when only the text of a line changed
	}
	back := c.takeRemovedLocked(id, old, new)
	if len(back) > 0 {
		defer func() {
			for line, opts := range back {
				if _, taken := c.breakpoints[id][line]; !taken {
					c.setBreakpointLocked(id, line, opts)
				}
			}
			c.syncBreakpointsLocked()
		}()
	}
	if len(edits) == 0 {
		return
	}
	lost := false
	if set := c.breakpoints[id]; len(set) > 0 {
		next, removed := shiftBreakpoints(set, edits)
		if len(removed) > 0 {
			lost = true
			c.keepRemovedLocked(id, removedBreakpoints{from: textIDOf(old), to: textIDOf(new), lines: removed})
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
		if n := strings.Count(old, "\n") + 1; !ok {
			lines = make([]int, n)
			for i := range lines {
				lines[i] = i + 1
			}
		} else if len(lines) != n {
			lines = make([]int, n) // of another text: better no built line than a crash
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

// shiftBreakpoints returns where set is after edits, and the breakpoints whose
// lines the edits removed.
func shiftBreakpoints(set map[int]BreakpointOptions, edits lineEdits) (next map[int]BreakpointOptions, removed []removedBreakpoint) {
	next = make(map[int]BreakpointOptions, len(set))
	for _, line := range slices.Sorted(maps.Keys(set)) {
		to, kept := edits.shift(line)
		_, taken := next[to]
		if to == 0 || taken {
			to = 0
		} else {
			next[to] = set[line]
		}
		if !kept {
			removed = append(removed, removedBreakpoint{line: line, to: to, opts: set[line]})
		}
	}
	return next, removed
}

// discardedBreakpointsLocked returns where the breakpoints of doc are once its
// unsaved edits are gone, without moving them: the tab can still stay open. One
// on a line that only the edits have is left out, as any saved line would be
// another one.
func (c *Controller) discardedBreakpointsLocked(doc workspace.Document) map[int]BreakpointOptions {
	old, new := editorText(doc.Content), editorText(doc.SavedContent)
	set := maps.Clone(c.breakpoints[doc.ID])
	back := restoreRemoved(c.removedBPs[doc.ID], set, old, new)
	next, removed := shiftBreakpoints(set, reloadEdits(old, new))
	for _, r := range removed {
		delete(next, r.to)
	}
	for line, opts := range back {
		if _, taken := next[line]; !taken {
			next[line] = opts
		}
	}
	return next
}

// removedBreakpoints are the breakpoints whose lines one edit removed.
type removedBreakpoints struct {
	from, to textID // the text before and after the edit
	lines    []removedBreakpoint
}

type removedBreakpoint struct {
	line int // 1-based, in the text before the edit
	to   int // the line that took the breakpoint over, or 0 for none
	opts BreakpointOptions
}

// maxRemovedEdits is how many edits of a document can give their breakpoints back.
const maxRemovedEdits = 100

// textID identifies a text without keeping it.
type textID struct {
	size int
	hash uint64
}

var textSeed = maphash.MakeSeed()

func textIDOf(text string) textID {
	return textID{len(text), maphash.String(textSeed, text)}
}

func (c *Controller) keepRemovedLocked(id string, r removedBreakpoints) {
	if c.removedBPs == nil {
		c.removedBPs = make(map[string][]removedBreakpoints)
	}
	list := c.removedBPs[id]
	c.removedBPs[id] = append(list[max(len(list)+1-maxRemovedEdits, 0):], r)
}

// takeRemovedLocked returns the breakpoints, by line, to put back now that the
// text of document id changes from old to new, and forgets them.
func (c *Controller) takeRemovedLocked(id, old, new string) map[int]BreakpointOptions {
	list := c.removedBPs[id]
	if !slices.ContainsFunc(list, func(r removedBreakpoints) bool { return r.from.size == len(new) }) {
		return nil // no need to hash the text on every key
	}
	back := restoreRemoved(list, c.breakpoints[id], old, new)
	from := textIDOf(new)
	c.removedBPs[id] = slices.DeleteFunc(list, func(r removedBreakpoints) bool { return r.from == from })
	return back
}

// restoreRemoved returns the breakpoints of list to put back when a text changes
// from old to new. A breakpoint that another line of set took over is moved from
// there, so that it does not become two: it stays where it is if the user removed
// it there, or if old is not what the edit had left.
func restoreRemoved(list []removedBreakpoints, set map[int]BreakpointOptions, old, new string) map[int]BreakpointOptions {
	from, to := textIDOf(new), textIDOf(old)
	back := make(map[int]BreakpointOptions)
	for _, r := range list {
		if r.from != from {
			continue
		}
		for _, b := range r.lines {
			if b.to == 0 {
				back[b.line] = b.opts
			} else if opts, ok := set[b.to]; ok && r.to == to {
				delete(set, b.to)
				back[b.line] = opts
			}
		}
	}
	return back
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
