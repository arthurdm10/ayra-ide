package app

import "maps"

// coverageTracker remembers which 1-based source lines the debugger has
// stopped on, per document, so the editor can mark them executed.
type coverageTracker struct {
	byDoc map[string]map[int]bool
}

// mark records that docID's line1 was reached. Unmapped stops (empty docID) and
// invalid lines are ignored.
func (t *coverageTracker) mark(docID string, line1 int) {
	if docID == "" || line1 < 1 {
		return
	}
	if t.byDoc == nil {
		t.byDoc = make(map[string]map[int]bool)
	}
	set := t.byDoc[docID]
	if set == nil {
		set = make(map[int]bool)
		t.byDoc[docID] = set
	}
	set[line1] = true
}

// lines returns a copy of docID's executed lines.
func (t *coverageTracker) lines(docID string) map[int]bool {
	return maps.Clone(t.byDoc[docID])
}

func (t *coverageTracker) count(docID string) int {
	return len(t.byDoc[docID])
}

func (t *coverageTracker) clear() {
	clear(t.byDoc)
}

// ClearCoverage removes all recorded executed-line coverage markers.
func (c *Controller) ClearCoverage() {
	c.mu.Lock()
	c.coverage.clear()
	c.mu.Unlock()
	c.notify()
}
