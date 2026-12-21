package app

import (
	"errors"
	"fmt"
	"strings"

	"asm-ide/internal/debug"
)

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
	c.wg.Go(func() {
		wp, err := dbg.AddWatchpoint(debug.WatchpointSpec{Expr: expr, Width: width, Kind: kind})
		if err != nil {
			if errors.Is(err, debug.ErrWatchpointLimit) {
				c.AppendLog("[watch] " + err.Error())
			} else {
				c.AppendLog("[watch] failed: " + err.Error())
			}
			return
		}
		list := dbg.Watchpoints()
		c.mu.Lock()
		if !c.closed && c.debugGen == gen {
			c.watchpoints = list
		}
		c.mu.Unlock()
		c.AppendLog(fmt.Sprintf("[watch] added #%d %s", wp.ID, wp.Wrapped))
		c.notify()
	})
	c.mu.Unlock()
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
	c.wg.Go(func() {
		if err := dbg.RemoveWatchpoint(id); err != nil {
			c.AppendLog("[watch] " + err.Error())
			return
		}
		list := dbg.Watchpoints()
		c.mu.Lock()
		if !c.closed && c.debugGen == gen {
			c.watchpoints = list
		}
		c.mu.Unlock()
		c.AppendLog(fmt.Sprintf("[watch] removed #%d", id))
		c.notify()
	})
	c.mu.Unlock()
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
			_ = dbg.RemoveWatchpoint(wp.ID)
		}
		list := dbg.Watchpoints()
		c.mu.Lock()
		if !c.closed && c.debugGen == gen {
			c.watchpoints = list
		}
		c.mu.Unlock()
		c.notify()
	})
	c.mu.Unlock()
}
