package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"asm-ide/internal/debug"
	"asm-ide/internal/lang"
)

// MaxTraceRows is how many rows a trace keeps. It then removes itself from the
// program, which goes on at full speed.
const MaxTraceRows = 10_000

// TraceSpec is what the user asked to trace.
type TraceSpec struct {
	DocID   string
	Line    int    // 1-based
	Columns string // see ParseTraceColumns
	Skip    int    // passes over the line to ignore before the first row
}

// TraceRow is one pass over the traced line.
type TraceRow struct {
	Hit int // counts from 1 and includes the skipped passes
	// Values has one entry per column, and fewer when the next one could not be
	// read.
	Values []uint64
}

// TraceState is the trace table: the values of a few columns just before each
// pass over one source line. It outlives the debug session that filled it.
type TraceState struct {
	ID      uint32 // identifies this trace to the debugger; 0 means there is none
	Spec    TraceSpec
	Columns []TraceColumn
	Rows    []TraceRow
	Full    bool   // MaxTraceRows was reached
	Err     string // why the trace was turned off for the rest of the session
}

// Cell formats column i of row.
func (t TraceState) Cell(row TraceRow, i int, f RegisterFormat) string {
	if i >= len(row.Values) {
		return "unreadable"
	}
	return FormatTraceValue(row.Values[i], t.Columns[i].Bits, f)
}

// reset empties the table for a new session. The rows are dropped rather than
// truncated: snapshots still read the old ones.
func (t *TraceState) reset() { t.Rows, t.Full, t.Err = nil, false, "" }

// shared returns a copy whose rows no later append can write to.
func (t TraceState) shared() TraceState {
	t.Rows = slices.Clip(t.Rows)
	return t
}

// breakpoint is the debugger's side of the trace, or false when there is
// nothing to insert. The other arguments are those of launchFile.
func (t TraceState) breakpoint(builtID, builtPath, root string) (debug.Breakpoint, bool) {
	if t.ID == 0 || t.Full || t.Err != "" {
		return debug.Breakpoint{}, false
	}
	file, ok := launchFile(t.Spec.DocID, builtID, builtPath, root)
	if !ok {
		return debug.Breakpoint{}, false
	}
	exprs := make([]string, len(t.Columns))
	for i, col := range t.Columns {
		exprs[i] = col.Expr
	}
	return debug.Breakpoint{
		File: file, Line: t.Spec.Line, IgnoreCount: t.Spec.Skip,
		TraceID: t.ID, TraceExprs: strings.Join(exprs, "\n"),
	}, true
}

// TraceLine replaces the trace with spec, whose line may be a label or comment
// above the instruction meant. With no debug session it also starts one and runs
// it; a live session takes the trace as it is and is not resumed. src is the
// active tab's text, as for StartDebug. An error leaves the old trace alone.
func (c *Controller) TraceLine(src string, spec TraceSpec) error {
	cols, err := ParseTraceColumns(spec.Columns)
	if err != nil {
		return err
	}
	c.mu.Lock()
	doc, open := c.ws.DocumentByID(spec.DocID)
	if c.closed || !open {
		c.mu.Unlock()
		return errors.New("the traced file is not open")
	}
	text := doc.Content
	if src != "" && spec.DocID == c.ws.ActiveID() {
		text = src
	}
	line, ok := lang.NextInstructionLine(text, spec.Line)
	if !ok {
		c.mu.Unlock()
		return fmt.Errorf("no instruction at or below line %d", spec.Line)
	}
	spec.Line = line
	next := TraceState{ID: c.traceSeq + 1, Spec: spec, Columns: cols}
	bp, _ := next.breakpoint(spec.DocID, "source", "")
	if err := debug.ValidateBreakpoint(bp); err != nil {
		c.mu.Unlock()
		return err
	}
	c.traceSeq++
	c.trace, c.traceShort = next, false
	c.syncBreakpointsLocked()
	start := c.debugState == DebugIdle && !c.busy
	c.mu.Unlock()

	if start {
		c.startDebug(src, "", startOptions{trace: true})
	}
	c.notify()
	return nil
}

// ClearTrace removes the trace and its rows.
func (c *Controller) ClearTrace() {
	c.mu.Lock()
	c.trace, c.traceShort = TraceState{}, false
	c.syncBreakpointsLocked()
	c.mu.Unlock()
	c.notify()
}

// addTraceHit appends a row for hit. Hits of a replaced trace, and those past
// the limit that arrive before the debugger has removed the trace, are dropped.
func (c *Controller) addTraceHit(gen uint64, hit debug.TraceHit) {
	c.mu.Lock()
	t := &c.trace
	if c.closed || c.debugGen != gen || hit.ID != t.ID || t.Full {
		c.mu.Unlock()
		return
	}
	t.Rows = append(t.Rows, TraceRow{Hit: t.Spec.Skip + len(t.Rows) + 1, Values: hit.Values})
	c.traceShort = len(hit.Values) < len(t.Columns)
	if len(t.Rows) == MaxTraceRows {
		t.Full = true
		c.syncBreakpointsLocked()
	}
	c.mu.Unlock()
	c.notify()
}

// traceStoppedLocked turns the trace off when snap is its failure to evaluate a
// column at all, which GDB would repeat at every pass. A value that could not be
// read produces a short row first and leaves the trace on: the next pass may
// read another address.
func (c *Controller) traceStoppedLocked(docID string, snap debug.Snapshot) {
	short := c.traceShort
	c.traceShort = false
	t := &c.trace
	if t.ID == 0 || short || snap.StopReason != "logpoint-error" || docID != t.Spec.DocID || snap.Line != t.Spec.Line {
		return
	}
	t.Err = "a column names something this program does not have; see the Console"
	c.syncBreakpointsLocked()
}
