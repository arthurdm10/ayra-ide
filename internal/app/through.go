package app

import (
	"cmp"
	"fmt"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
)

type startOptions struct {
	replay  bool
	again   bool // replay the live session's recording if the program is still the same
	through *throughTarget
	trace   bool // continue past the first stop, for the trace table
	orDisk  bool // build the document's file when it has no tab
}

type throughTarget struct {
	docID string
	line  int // 1-based instruction line to run through
	ran   bool
}

// RunThroughLine resolves the first instruction at or below 0-based line0 in
// src, the text of open tab docID (its own content when src is empty), relaunches
// the debugger on that tab, runs to that line if not already stopped on it, and
// steps over it once with ni.
func (c *Controller) RunThroughLine(src, docID string, line0 int) {
	if line0 < 0 {
		line0 = 0
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	doc, open := c.ws.DocumentByID(docID)
	if !open {
		c.logNotOpenLocked(docID)
		c.mu.Unlock()
		c.notify()
		return
	}
	assembler := string(c.currentAssemblerLocked())
	c.mu.Unlock()

	targetLine, ok := lang.NextInstructionLine(cmp.Or(src, doc.Content), line0+1, assembler)
	if !ok {
		c.AppendLog(fmt.Sprintf("[debug] no instruction at or below line %d", line0+1))
		return
	}
	c.startDebug(src, docID, startOptions{
		through: &throughTarget{docID: docID, line: targetLine},
	})
}

// advanceThroughLocked advances an active Run Through This Line target on a
// non-refresh stop. It returns true when it launched a resume (RunToLocation
// or NextInstruction).
func (c *Controller) advanceThroughLocked(gen uint64, snap debug.Snapshot, docID string) bool {
	t := c.through
	if t == nil || c.dbg == nil {
		return false
	}
	if docID == t.docID && snap.Line == t.line {
		c.through = nil
		c.launchThroughStepLocked(gen, debug.Engine.NextInstruction)
		return true
	}
	if !t.ran {
		file, ok := c.sourceFileLocked(t.docID)
		if !ok {
			c.through = nil
			c.appendLogLocked("[debug] run through line: file is not part of the running build")
			return false
		}
		t.ran = true
		bp := debug.Breakpoint{File: file, Line: t.line}
		c.launchThroughStepLocked(gen, func(d debug.Engine) error {
			return d.RunToLocation(bp)
		})
		return true
	}
	c.through = nil
	c.appendLogLocked(fmt.Sprintf("[debug] stopped at line %d before reaching line %d", snap.Line, t.line))
	return false
}

func (c *Controller) launchThroughStepLocked(gen uint64, call func(debug.Engine) error) {
	c.debugState = DebugRunning
	c.resumeErr = ""
	dbg := c.dbg
	c.wg.Go(func() {
		if !c.applyPending(gen) {
			return
		}
		err := call(dbg)
		if err == nil {
			return
		}
		c.mu.Lock()
		if !c.closed && c.debugGen == gen {
			c.resumeErr = err.Error()
			if c.debugState == DebugRunning {
				c.debugState = DebugStopped
				c.refreshValuesLocked()
			}
		}
		c.appendLogLocked("[debug] " + err.Error())
		c.mu.Unlock()
		c.notify()
	})
}
