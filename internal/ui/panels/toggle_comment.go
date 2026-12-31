package panels

import "strings"

// toggleComment comments the selected lines, or the caret's line, out or in again.
// A selection that ends at column 0 does not include that line.
func (s *Shell) toggleComment() {
	id, before := s.loadedTabID, s.sourceText()
	from, to := s.editor.Selection()
	first, _ := lineCol(before, min(from, to))
	last, col := lineCol(before, max(from, to))
	if from != to && col == 0 {
		last--
	}
	if !s.ctrl.ToggleComment(id, first+1, last+1) {
		s.ctrl.AppendLog("[comment] nothing to toggle: the lines are blank or part of a block comment")
		return
	}
	s.refreshState() // the editor takes the text over
	if s.loadedTabID == id {
		s.editor.SetCaret(selectionAfterToggle(before, s.sourceText(), from, to))
	}
}

// lineCol returns the line and column of a character of text, all counted from 0.
func lineCol(text string, off int) (line, col int) {
	for _, r := range text {
		if off == 0 {
			break
		}
		off--
		col++
		if r == '\n' {
			line, col = line+1, 0
		}
	}
	return line, col
}

// selectionAfterToggle returns where the ends of a selection of before are in
// after, in which lines have got or lost a comment marker behind their indent.
// Each end stays at its text, and the selection covers the same lines.
func selectionAfterToggle(before, after string, from, to int) (newFrom, newTo int) {
	old, now := strings.Split(before, "\n"), strings.Split(after, "\n")
	if len(old) != len(now) {
		return from, to
	}
	move := func(off int) int {
		line, col := lineCol(before, off)
		indent := len(old[line]) - len(strings.TrimLeft(old[line], " \t"))
		length := len([]rune(now[line]))
		moved := col
		// A selection from the first character on takes a new marker in.
		if col > indent || col == indent && from == to {
			moved = max(indent, col+length-len([]rune(old[line])))
		}
		if moved == 0 && col > 0 && off == max(from, to) && from != to {
			moved = length // at column 0 the selection would not include the line
		}
		return lineColToRuneOff(after, line+1, moved+1)
	}
	return move(from), move(to)
}
