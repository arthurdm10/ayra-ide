package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// MaxTraceRows is how many rows a trace keeps. It then removes itself from the
// program, which goes on at full speed.
const MaxTraceRows = 10_000

// TraceSpec is what the user asked to trace.
type TraceSpec struct {
	DocID   string
	Line    int    // 1-based
	Columns string // see ParseTraceColumns
	// Condition is a GDB expression. Passes for which it is false are neither
	// rows nor counted by Skip and TraceRow.Hit. "" takes every pass.
	Condition string
	Skip      int // passes to ignore before the first row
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
func (t TraceState) breakpoint(builtID, builtPath, root string, moves entryMoves) (debug.Breakpoint, bool) {
	if t.ID == 0 || t.Full || t.Err != "" {
		return debug.Breakpoint{}, false
	}
	file, ok := launchFile(t.Spec.DocID, builtID, builtPath, root, moves)
	if !ok {
		return debug.Breakpoint{}, false
	}
	exprs := make([]string, len(t.Columns))
	for i, col := range t.Columns {
		exprs[i] = col.Expr
	}
	return debug.Breakpoint{
		File: file, Line: t.Spec.Line, Condition: t.Spec.Condition, IgnoreCount: t.Spec.Skip,
		TraceID: t.ID, TraceExprs: strings.Join(exprs, "\n"),
	}, true
}

// TraceLine replaces the trace with spec, whose line may be a label or comment
// above the instruction meant. With no debug session it also starts one and runs
// it; a live session takes the trace as it is and is not resumed. That program is
// src as tab tabID, as for StartDebug. An error leaves the old trace alone.
func (c *Controller) TraceLine(src, tabID string, spec TraceSpec) error {
	cols, err := ParseTraceColumns(spec.Columns)
	if err != nil {
		return err
	}
	spec.Condition = strings.TrimSpace(spec.Condition)
	if why := forbiddenIn(spec.Condition); why != "" {
		return errors.New("the condition " + why)
	}
	c.mu.Lock()
	doc, open := c.ws.DocumentByID(spec.DocID)
	if c.closed || !open {
		c.mu.Unlock()
		return errors.New("the traced file is not open")
	}
	text := doc.Content
	if src != "" && spec.DocID == tabID {
		text = src
	}
	line, ok := lang.NextInstructionLine(text, spec.Line, string(c.currentAssemblerLocked()))
	if !ok {
		c.mu.Unlock()
		return fmt.Errorf("no instruction at or below line %d", spec.Line)
	}
	spec.Line = line
	next := TraceState{ID: c.traceSeq + 1, Spec: spec, Columns: cols}
	bp, _ := next.breakpoint(spec.DocID, "source", "", nil)
	if err := debug.ValidateBreakpoint(bp); err != nil {
		c.mu.Unlock()
		return err
	}
	c.traceSeq++
	c.trace = next
	c.syncBreakpointsLocked()
	start := c.debugState == DebugIdle && !c.busy
	c.mu.Unlock()

	if start {
		c.startDebug(src, tabID, startOptions{trace: true})
	}
	c.notify()
	return nil
}

// ClearTrace removes the trace and its rows.
func (c *Controller) ClearTrace() {
	c.mu.Lock()
	c.trace = TraceState{}
	c.syncBreakpointsLocked()
	c.mu.Unlock()
	c.notify()
}

// addTraceHit appends a row for hit, or turns the trace off when it cannot be
// evaluated, since GDB would pause the program at every pass. Hits of a replaced
// trace, and those past the limit that arrive before the debugger has removed the
// trace, are dropped.
func (c *Controller) addTraceHit(gen uint64, hit debug.TraceHit) {
	c.mu.Lock()
	t := &c.trace
	if c.closed || c.debugGen != gen || hit.ID != t.ID || t.Full {
		c.mu.Unlock()
		return
	}
	if hit.Err != "" {
		t.Err = "the trace is off: " + hit.Err
	} else {
		t.Rows = append(t.Rows, TraceRow{Hit: t.Spec.Skip + len(t.Rows) + 1, Values: hit.Values})
		t.Full = len(t.Rows) == MaxTraceRows
	}
	if t.Full || t.Err != "" {
		c.syncBreakpointsLocked()
	}
	c.mu.Unlock()
	c.notify()
}

// refuseTraceLocked turns the trace off when msg, the debugger's reason for
// refusing one of bps, is about it. Where another breakpoint shares its line, msg
// may be about that one, and the trace is left alone.
func (c *Controller) refuseTraceLocked(msg string, bps []debug.Breakpoint) {
	i := slices.IndexFunc(bps, func(b debug.Breakpoint) bool { return b.TraceID != 0 && b.TraceID == c.trace.ID })
	if i < 0 {
		return
	}
	at := bps[i]
	reason, ok := strings.CutPrefix(msg, fmt.Sprintf("%s:%d: ", at.File, at.Line))
	for j, b := range bps {
		ok = ok && (j == i || b.File != at.File || b.Line != at.Line)
	}
	if ok {
		c.trace.Err = "the trace is off: " + reason
	}
}

// stopsAtLocked reports whether a user breakpoint stops the program at the
// first pass over line of document id.
func (c *Controller) stopsAtLocked(id string, line int) bool {
	opts, ok := c.breakpoints[id][line]
	return ok && !opts.Disabled && opts.LogMessage == "" && opts.IgnoreCount == 0
}
