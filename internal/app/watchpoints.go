package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

// syncWatchpoints publishes dbg's watchpoint list for the session gen.
// Watchpoint changes run in their own goroutines; without watchSyncMu one that
// read the list earlier could store it after a newer one and drop a watchpoint
// from the panel.
func (c *Controller) syncWatchpoints(dbg debug.Engine, gen uint64) {
	c.watchSyncMu.Lock()
	defer c.watchSyncMu.Unlock()
	list := dbg.Watchpoints()
	c.mu.Lock()
	if !c.closed && c.debugGen == gen {
		c.watchpoints = list
	}
	c.mu.Unlock()
}

// refreshWatchpointsLocked runs syncWatchpoints in the background, after the
// engine removed watchpoints by itself. The controller must be open with a session.
func (c *Controller) refreshWatchpointsLocked(gen uint64) {
	dbg := c.dbg
	c.wg.Go(func() {
		c.syncWatchpoints(dbg, gen)
		c.notify()
	})
}

// AddWatchpoint asynchronously installs a typed hardware watchpoint on the
// active debug session and refreshes the controller's watchpoint list.
func (c *Controller) AddWatchpoint(expr string, width int, kind debug.WatchKind) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		c.AppendLog("[watch] watchpoint expression is empty")
		return
	}
	c.mu.Lock()
	if c.closed || (c.debugState != DebugStopped && c.debugState != DebugRunning) || c.dbg == nil {
		c.mu.Unlock()
		c.AppendLog("[watch] start a debug session before adding watchpoints")
		return
	}
	dbg := c.dbg
	gen := c.debugGen
	c.wg.Go(func() { c.installWatchpoint(dbg, gen, debug.WatchpointSpec{Expr: expr, Width: width, Kind: kind}) })
	c.mu.Unlock()
}

// installWatchpoint adds spec to the session gen and logs the outcome.
func (c *Controller) installWatchpoint(dbg debug.Engine, gen uint64, spec debug.WatchpointSpec) {
	wp, err := dbg.AddWatchpoint(spec)
	if err != nil {
		if errors.Is(err, debug.ErrWatchpointLimit) {
			c.AppendLog("[watch] " + err.Error())
		} else {
			c.AppendLog("[watch] failed: " + err.Error())
		}
		return
	}
	c.syncWatchpoints(dbg, gen)
	c.AppendLog(fmt.Sprintf("[watch] added #%d %s", wp.ID, wp.Wrapped))
	c.notify()
}

// GuardSlot asynchronously sets a watchpoint that stops the program when
// something writes over the stack slot of g, or removes the one that is there. The
// engine removes it when the function of g has returned. It does nothing unless
// the program is paused, because g describes a call at a stop.
func (c *Controller) GuardSlot(g debug.StackGuard) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil {
		return
	}
	dbg, gen := c.dbg, c.debugGen
	c.wg.Go(func() {
		c.guardMu.Lock()
		defer c.guardMu.Unlock()
		list := dbg.Watchpoints() // c.watchpoints can lack one that is being added
		if i := slices.IndexFunc(list, func(w debug.Watchpoint) bool { return w.Spec.Guard == g }); i >= 0 {
			c.uninstallWatchpoint(dbg, gen, list[i].ID)
			return
		}
		c.installWatchpoint(dbg, gen, debug.WatchpointSpec{Guard: g})
	})
}

// GuardHitText words the change of a guarded stack slot as two lines: what wrote,
// and the values. backward is Snapshot.Backward. It claims no more than h does:
// "overwritten" only where the function is known to be running.
func GuardHitText(h debug.GuardHit, backward bool) (title, detail string) {
	writer := ""
	if h.Insn != "" {
		writer = " by  " + strings.Join(strings.Fields(h.Insn), " ") // GDB pads the mnemonic
		if h.File != "" {
			writer += fmt.Sprintf("  (%s:%d)", filepath.Base(h.File), h.Line)
		}
	}
	before, after := h.OldText, fmt.Sprintf("0x%x", h.New)
	if before == "" {
		before = fmt.Sprintf("0x%x", h.Old)
	}
	if h.FromLastStop {
		if backward {
			after += " at the last stop"
		} else {
			before += " at the last stop"
		}
	}
	detail = "was " + before + ", now " + after
	slot := h.Guard.What + " of " + h.Guard.Func
	if h.Unproven {
		if writer != "" {
			writer = "," + writer
		}
		return "Guarded slot written: " + slot + writer, detail + "; " + h.Guard.Func + " may already have returned"
	}
	return strings.ToUpper(slot[:1]) + slot[1:] + " overwritten" + writer, detail
}

// guardLogLines returns the Console lines for the guards that a stop concerns.
func guardLogLines(snap debug.Snapshot) []string {
	var out []string
	if snap.GuardHit != nil {
		title, detail := GuardHitText(*snap.GuardHit, snap.Backward)
		out = append(out, "[guard] "+title, "[guard] "+detail)
	}
	why := "the function returned"
	if snap.Backward {
		why = "the function is not running here"
	}
	for _, g := range snap.GuardsReleased {
		out = append(out, fmt.Sprintf("[guard] %s of %s released: %s", g.What, g.Func, why))
	}
	return out
}

// RemoveWatchpoint asynchronously deletes the watchpoint identified by id from
// the active debug session.
func (c *Controller) RemoveWatchpoint(id int) {
	c.mu.Lock()
	if c.closed || c.dbg == nil || c.debugState == DebugIdle {
		c.mu.Unlock()
		return
	}
	dbg := c.dbg
	gen := c.debugGen
	c.wg.Go(func() { c.uninstallWatchpoint(dbg, gen, id) })
	c.mu.Unlock()
}

// uninstallWatchpoint removes watchpoint id from the session gen and logs the
// outcome.
func (c *Controller) uninstallWatchpoint(dbg debug.Engine, gen uint64, id int) {
	if err := c.removeWatchpoint(dbg, gen, id); err != nil {
		c.AppendLog("[watch] " + err.Error())
		return
	}
	c.syncWatchpoints(dbg, gen)
	c.AppendLog(fmt.Sprintf("[watch] removed #%d", id))
	c.notify()
}

// ClearWatchpoints asynchronously removes all watchpoints from the active
// debug session.
func (c *Controller) ClearWatchpoints() {
	c.mu.Lock()
	if c.closed || c.dbg == nil || c.debugState == DebugIdle {
		c.watchpoints = nil
		c.mu.Unlock()
		c.notify()
		return
	}
	dbg := c.dbg
	gen := c.debugGen
	cur := append([]debug.Watchpoint(nil), c.watchpoints...)
	c.wg.Go(func() {
		for _, wp := range cur {
			_ = c.removeWatchpoint(dbg, gen, wp.ID)
		}
		c.syncWatchpoints(dbg, gen)
		c.notify()
	})
	c.mu.Unlock()
}
