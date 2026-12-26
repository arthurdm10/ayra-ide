package main

import (
	"sync/atomic"

	"gioui.org/layout"
	"gioui.org/op"
)

// redrawer keeps background redraw requests from getting lost. Between
// accepting one request and finishing the frame it causes, gioapp.Window
// drops every other request, so a change published while that frame is being
// laid out would stay off screen until the next input event.
type redrawer struct {
	invalidate func() // the window's Invalidate
	requested  atomic.Bool
}

// Request asks for a redraw. Call it after publishing the change to show. It
// is safe for concurrent use.
func (r *redrawer) Request() {
	r.requested.Store(true)
	r.invalidate()
}

// BeginFrame must run before the frame reads any state. After a requested
// frame it schedules one more, which shows whatever changed in the meantime.
func (r *redrawer) BeginFrame(gtx layout.Context) {
	if r.requested.Swap(false) {
		gtx.Execute(op.InvalidateCmd{})
	}
}
