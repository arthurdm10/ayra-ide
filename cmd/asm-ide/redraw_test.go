package main

import (
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/stretchr/testify/require"
)

// A change published during a requested frame must reach the screen even
// though the window ignores the request that announces it.
func TestRedrawerShowsChangeMadeDuringFrame(t *testing.T) {
	r := redrawer{invalidate: func() {}}
	var router input.Router
	frame := func(during func()) (again bool) {
		var ops op.Ops
		r.BeginFrame(layout.Context{Ops: &ops, Source: router.Source()})
		during()
		router.Frame(&ops)
		_, again = router.WakeupTime()
		return again
	}

	require.False(t, frame(func() {}), "a frame nobody requested scheduled another")
	r.Request()
	require.True(t, frame(r.Request), "no frame follows a requested one, so a change made during it stays hidden")
	require.True(t, frame(func() {}), "the request made during the last frame was forgotten")
	require.False(t, frame(func() {}), "frames keep coming after the last request")
}
