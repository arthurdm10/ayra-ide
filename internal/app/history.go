package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

const maxStopHistory = 256

// RegDiff captures one register transition at a historical stop.
type RegDiff struct {
	Name      string
	PrevValue uint64
	Value     uint64
}

// FlagDiff captures one RFLAGS bit transition at a historical stop.
type FlagDiff struct {
	Name string
	Set  bool
}

// StopHistoryEntry is one immutable record in the bounded stop ring buffer.
type StopHistoryEntry struct {
	Seq       uint64
	DocID     string
	File      string
	Line      int
	RIP       uint64
	Insn      string
	RegDiffs  []RegDiff
	FlagDiffs []FlagDiff
	Snapshot  debug.Snapshot
}

// Summary formats a compact single-line inlay string describing the state
// delta produced when execution reached this stop.
func (e StopHistoryEntry) Summary() string {
	var parts []string
	for _, r := range e.RegDiffs {
		if r.Name == "RIP" {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=0x%x", r.Name, r.Value))
		if len(parts) >= 3 {
			break
		}
	}
	for _, f := range e.FlagDiffs {
		if len(parts) >= 4 {
			break
		}
		bit := 0
		if f.Set {
			bit = 1
		}
		parts = append(parts, fmt.Sprintf("%s=%d", f.Name, bit))
	}
	if len(parts) == 0 {
		return ""
	}
	return "← " + strings.Join(parts, " ")
}

type stopHistory struct {
	buf     []StopHistoryEntry
	nextSeq uint64
}

func (h *stopHistory) reset() {
	h.buf = nil
	h.nextSeq = 0
}

func (h *stopHistory) push(e StopHistoryEntry) {
	if e.Seq == 0 {
		h.nextSeq++
		e.Seq = h.nextSeq
	} else if e.Seq > h.nextSeq {
		h.nextSeq = e.Seq
	}
	if len(h.buf) >= maxStopHistory {
		// A full ring gets a fresh array, never an in-place shift: views handed
		// out by entries() keep reading the old, unchanged one.
		h.buf = append(slices.Clone(h.buf[1:]), e)
		return
	}
	h.buf = append(h.buf, e)
}

// retarget moves the stops of oldID to newID. As with breakpoints, they replace
// those held under newID, which stay in the history without a document.
func (h *stopHistory) retarget(oldID, newID string) {
	if !slices.ContainsFunc(h.buf, func(e StopHistoryEntry) bool { return e.DocID == oldID }) {
		return
	}
	h.buf = slices.Clone(h.buf) // snapshots still read the old one
	for i := range h.buf {
		switch e := &h.buf[i]; e.DocID {
		case oldID:
			e.DocID = newID
		case newID:
			e.DocID = ""
		}
	}
}

// forget leaves the stops in the files at or under rel without a document. They
// stay in the history, whose entries the user can be stepping through.
func (h *stopHistory) forget(rel string) {
	h.buf = slices.Clone(h.buf) // snapshots still read the old one
	for i := range h.buf {
		if e := &h.buf[i]; workspace.IsAtOrUnder(e.DocID, rel) {
			e.DocID = ""
		}
	}
}

// entries returns the buffered stops oldest first without copying: entries are
// immutable once pushed (push deep-copies the snapshot), append only writes past
// the returned length, and a full ring is replaced rather than shifted, so the
// view stays valid while stops keep arriving. Callers must not modify it.
func (h *stopHistory) entries() []StopHistoryEntry {
	return h.buf[:len(h.buf):len(h.buf)]
}

func (h *stopHistory) inlaysForDoc(docID string) map[int]string {
	if docID == "" || len(h.buf) == 0 {
		return nil
	}
	out := make(map[int]string)
	for _, e := range h.buf {
		if e.DocID != docID || e.Line <= 0 {
			continue
		}
		if s := e.Summary(); s != "" {
			out[e.Line] = s
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func makeHistoryEntry(docID string, snap debug.Snapshot) StopHistoryEntry {
	var rdiffs []RegDiff
	for _, r := range snap.Registers {
		if r.Changed {
			rdiffs = append(rdiffs, RegDiff{Name: r.Name, PrevValue: r.PrevValue, Value: r.Value})
		}
	}
	var fdiffs []FlagDiff
	for _, f := range snap.Flags {
		if f.Changed {
			fdiffs = append(fdiffs, FlagDiff{Name: f.Name, Set: f.Set})
		}
	}
	return StopHistoryEntry{
		DocID:     docID,
		File:      snap.File,
		Line:      snap.Line,
		RIP:       snap.RIP,
		Insn:      snap.CurrentInsn,
		RegDiffs:  rdiffs,
		FlagDiffs: fdiffs,
		Snapshot:  cloneDebugSnapshot(snap),
	}
}

// ToggleRecording toggles GDB `record full` execution logging on the paused target.
func (c *Controller) ToggleRecording() {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil {
		c.mu.Unlock()
		c.AppendLog("[record] toggle recording requires a paused debug session")
		return
	}
	if c.debugSnap.Record.Mode == debug.RecordReplay {
		c.mu.Unlock()
		c.AppendLog("[record] an rr replay is always recorded")
		return
	}
	enable := c.debugSnap.Record.Mode != debug.RecordFull
	dbg := c.dbg
	c.wg.Go(func() {
		if err := dbg.SetRecording(enable); err != nil {
			c.AppendLog("[record] " + err.Error())
		}
	})
	c.mu.Unlock()
}

// ReverseStepDebug issues a reverse execution step ("rsi", "rni", "rcontinue").
// When live recording is in RecordReadOnly mode, "rsi" degrades cleanly to
// read-only stop-snapshot browsing via HistoryStepBack.
func (c *Controller) ReverseStepDebug(action string) {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	if mode := c.debugSnap.Record.Mode; mode != debug.RecordFull && mode != debug.RecordReplay {
		readOnly := c.debugSnap.Record.Mode == debug.RecordReadOnly
		msg := c.debugSnap.Record.Message
		c.mu.Unlock()
		if readOnly && action == "rsi" {
			c.HistoryStepBack()
			if msg != "" {
				c.AppendLog("[record] " + msg)
			}
			return
		}
		c.AppendLog("[record] enable recording (Rec) before stepping backward")
		return
	}
	var call func(debug.Engine) error
	switch action {
	case "rsi":
		call = debug.Engine.ReverseStepInstruction
	case "rni":
		call = debug.Engine.ReverseNextInstruction
	case "rcontinue":
		call = debug.Engine.ReverseContinue
	default:
		c.mu.Unlock()
		return
	}
	c.historyCursor = -1
	c.debugState = DebugRunning
	dbg := c.dbg
	gen := c.debugGen

	c.wg.Go(func() {
		if !c.applyPending(gen) {
			return
		}
		err := call(dbg)
		if err == nil {
			return
		}
		c.mu.Lock()
		if !c.closed && c.debugGen == gen && c.debugState == DebugRunning {
			c.debugState = DebugStopped
			c.refreshValuesLocked()
		}
		c.mu.Unlock()
		c.AppendLog("[record] " + err.Error())
	})
	c.mu.Unlock()
	c.notify()
}

// HistoryStepBack moves the read-only history cursor one stop earlier than the
// one shown. From the live state that is the stop before the live one.
func (c *Controller) HistoryStepBack() {
	c.mu.Lock()
	n := len(c.history.buf)
	if n == 0 {
		c.mu.Unlock()
		return
	}
	switch {
	case c.historyCursor < 0:
		// The newest entry is the live stop itself, so the first Back lands on
		// the one before it; a lone stop has nothing older to show.
		if n >= 2 {
			c.historyCursor = n - 2
		}
	case c.historyCursor > 0:
		c.historyCursor--
	}
	c.mu.Unlock()
	c.notify()
}

// HistoryStepForward moves the read-only history cursor one stop newer, and
// returns to the live snapshot on reaching the newest stop, which is the live one.
func (c *Controller) HistoryStepForward() {
	c.mu.Lock()
	n := len(c.history.buf)
	if c.historyCursor < 0 {
		c.mu.Unlock()
		return
	}
	if c.historyCursor+1 >= n-1 { // the newest entry is the live stop
		c.historyCursor = -1
	} else {
		c.historyCursor++
	}
	c.mu.Unlock()
	c.notify()
}

// HistorySelect jumps the read-only history view to entry index idx.
func (c *Controller) HistorySelect(idx int) {
	c.mu.Lock()
	switch {
	case idx == len(c.history.buf)-1: // the newest stop is the live one
		c.historyCursor = -1
	case idx >= 0 && idx < len(c.history.buf):
		c.historyCursor = idx
	}
	c.mu.Unlock()
	c.notify()
}

// HistoryReturnToLive exits read-only history inspection and restores the live stop state.
func (c *Controller) HistoryReturnToLive() {
	c.mu.Lock()
	c.historyCursor = -1
	c.mu.Unlock()
	c.notify()
}

// ToggleHistoryInlays shows or hides end-of-line history delta inlays in the editor.
func (c *Controller) ToggleHistoryInlays() {
	c.mu.Lock()
	c.showInlays = !c.showInlays
	c.mu.Unlock()
	c.notify()
}
