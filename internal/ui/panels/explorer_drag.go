package panels

import (
	"image"
	"math"
	"path"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

const (
	dragSlop        = unit.Dp(4)  // a shorter movement is a click
	dragEdge        = unit.Dp(24) // where holding the pointer scrolls the tree
	dragRowsPerSec  = 14
	dragMaxFrameGap = 100 * time.Millisecond // a late frame must not jump far
)

// explorerDrag is a tree row held with the mouse. It keeps the path, not the
// row, because the tree may be rescanned or scrolled meanwhile.
type explorerDrag struct {
	pressed  bool
	active   bool // moved far enough to be a drag
	rel      string
	root     string
	start    f32.Point
	pos      f32.Point
	scrolled time.Time // the last frame that scrolled
}

// CancelDrag drops nothing and reports whether a drag was under way.
func (e *ExplorerPanel) CancelDrag() bool {
	active := e.drag.active
	e.drag = explorerDrag{}
	return active
}

// updateDrag follows the pointer event pe on the tree. Only the mouse drags
// rows, as a finger scrolls the tree.
func (e *ExplorerPanel) updateDrag(gtx layout.Context, ctrl *app.Controller, root string, pe pointer.Event) {
	d := &e.drag
	switch pe.Kind {
	case pointer.Press:
		if d.pressed {
			e.CancelDrag() // another button
			return
		}
		if pe.Source != pointer.Mouse || pe.Buttons != pointer.ButtonPrimary {
			return
		}
		row, ok := e.rowAt(int(pe.Position.Y))
		if ok && int(pe.Position.X) < e.rowBtns[row.node.RelPath].size.X { // not the scrollbar
			*d = explorerDrag{pressed: true, rel: row.node.RelPath, root: root, start: pe.Position, pos: pe.Position}
		}
	case pointer.Drag:
		if !d.pressed {
			return
		}
		d.pos = pe.Position
		moved := d.pos.Sub(d.start)
		if !d.active && math.Hypot(float64(moved.X), float64(moved.Y)) > float64(gtx.Dp(dragSlop)) {
			d.active = true
			d.scrolled = gtx.Now
			gtx.Execute(pointer.GrabCmd{Tag: &e.treeTag, ID: pe.PointerID}) // cancels the row's click
		}
	case pointer.Release:
		d.pos = pe.Position
		dir, ok := e.dropDir()
		rel, from := d.rel, d.root
		e.CancelDrag()
		if ok {
			e.changeEntry(ctrl, nil, func() error { return ctrl.MoveEntry(from, rel, dir) })
		}
	case pointer.Cancel:
		e.CancelDrag()
	}
}

// dropDir returns the folder that dropping now moves the dragged entry into, ""
// for the workspace root. ok is false when a drop would do nothing.
func (e *ExplorerPanel) dropDir() (dir string, ok bool) {
	at := e.drag.pos.Round()
	if !e.drag.active || !at.In(image.Rectangle{Max: e.bodySize}) {
		return "", false
	}
	if row, onRow := e.rowAt(at.Y); onRow {
		dir = row.node.RelPath
		if !row.node.IsDir {
			dir = path.Dir(dir)
		}
		if dir == "." {
			dir = ""
		}
	}
	return dir, workspace.CanMove(e.drag.rel, dir)
}

// scrollDrag scrolls the tree while a drag is held near its top or bottom.
func (e *ExplorerPanel) scrollDrag(gtx layout.Context) {
	at := e.drag.pos.Round()
	if !e.drag.active || !at.In(image.Rectangle{Max: e.bodySize}) {
		return
	}
	pos, edge := e.list.Position, gtx.Dp(dragEdge)
	var dir float32
	switch {
	case at.Y < edge && (pos.First > 0 || pos.Offset > 0):
		dir = -1
	case at.Y >= e.bodySize.Y-edge && pos.BeforeEnd && pos.Count < len(e.visibleRows):
		dir = 1
	default:
		e.drag.scrolled = gtx.Now
		return
	}
	dt := min(gtx.Now.Sub(e.drag.scrolled), dragMaxFrameGap)
	e.drag.scrolled = gtx.Now
	e.list.ScrollBy(dir * dragRowsPerSec * float32(dt.Seconds()))
	gtx.Execute(op.InvalidateCmd{})
}

// layoutDrag outlines the tree when the drop goes to the workspace root, and
// draws the dragged name at the pointer. layoutTreeRow outlines a folder.
func (e *ExplorerPanel) layoutDrag(gtx layout.Context, th *uitheme.ResolvedTheme) {
	if !e.drag.active {
		return
	}
	p := th.Palette
	if dir, ok := e.dropDir(); ok && dir == "" {
		strokeInsetRect(gtx.Ops, e.bodySize, max(gtx.Dp(th.FocusRingWidth), 1), p.FocusRing)
	}
	pointer.CursorGrabbing.Add(gtx.Ops)

	rec := op.Record(gtx.Ops)
	op.Offset(e.drag.pos.Round().Add(image.Pt(gtx.Dp(12), gtx.Dp(8)))).Add(gtx.Ops)
	gtx.Constraints.Min = image.Point{}
	components.Pill(gtx, th, config.SectionWorkspace, path.Base(e.drag.rel), p.Accent, p.Bg)
	op.Defer(gtx.Ops, rec.Stop())
}
