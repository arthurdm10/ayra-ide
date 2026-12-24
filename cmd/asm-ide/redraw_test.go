package main

import (
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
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

	if frame(func() {}) {
		t.Fatal("a frame nobody requested scheduled another")
	}
	r.Request()
	if !frame(r.Request) {
		t.Fatal("no frame follows a requested one, so a change made during it stays hidden")
	}
	if !frame(func() {}) {
		t.Fatal("the request made during the last frame was forgotten")
	}
	if frame(func() {}) {
		t.Fatal("frames keep coming after the last request")
	}
}
