package app

import (
	"errors"
	"fmt"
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
		c.syncWatchpoints(dbg, gen)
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
		if err := c.removeWatchpoint(dbg, gen, id); err != nil {
			c.AppendLog("[watch] " + err.Error())
			return
		}
		c.syncWatchpoints(dbg, gen)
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
			_ = c.removeWatchpoint(dbg, gen, wp.ID)
		}
		c.syncWatchpoints(dbg, gen)
		c.notify()
	})
	c.mu.Unlock()
}
