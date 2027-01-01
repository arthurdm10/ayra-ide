package panels

import (
	"github.com/arthurdm10/ayra-ide/internal/app"
	"image"
	"math"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
)

// panelID names the five keyboard-reachable panels in Ctrl+F6 cycle order.
type panelID int

const (
	panelExplorer panelID = iota
	panelEditor
	panelRegisters
	// panelInspector is whichever of Stack, Memory or Disassembly is shown.
	panelInspector
	panelConsole
	panelCount
)

// cyclePanel returns the panel dir steps from cur, wrapping at both ends.
func cyclePanel(cur panelID, dir int) panelID {
	n := int(panelCount)
	return panelID(((int(cur)+dir)%n + n) % n)
}

// stepPanel returns the panel dir steps from cur, passing those not on screen.
func (s *Shell) stepPanel(snap app.StateSnapshot, cur panelID, dir int) panelID {
	for range panelCount {
		cur = cyclePanel(cur, dir)
		switch cur {
		case panelExplorer:
			if s.sidebarHidden {
				continue
			}
		case panelRegisters:
			if s.inspectorHidden {
				continue
			}
		case panelInspector:
			if s.inspectorHidden || s.binaryContextActive(snap) {
				continue
			}
		}
		break
	}
	return cur
}

// panelTag is a focus target for a panel region. It has a non-zero size so
// every field of a Shell has a distinct address, which Gio uses as the tag.
type panelTag struct{ _ byte }

// panelTag returns the Gio focus tag of panel id; the editor is its own tag.
func (s *Shell) panelTag(id panelID) event.Tag {
	switch id {
	case panelExplorer:
		return &s.explorerFocus
	case panelRegisters:
		return &s.regFocus
	case panelInspector:
		return &s.subFocus
	case panelConsole:
		return &s.consoleFocus
	case panelEditor:
		switch {
		case s.disasmFront && s.cfg.active:
			return &s.cfg.tag // the graph stands where the editor was
		case s.disasmFront:
			return &s.mainFocus
		}
		return s.editor
	default:
		return s.editor
	}
}

// focusedPanel reports the panel that holds keyboard focus, counting focus on
// a panel's own text fields. When focus sits on something else, such as a
// button inside a panel, it returns the last panel known to hold focus.
func (s *Shell) focusedPanel(gtx layout.Context) panelID {
	switch {
	case gtx.Focused(&s.cfg.tag):
		s.lastPanel = s.disasmPanel()
	case gtx.Focused(&s.gotoInput), gtx.Focused(&s.binaryFilter), gtx.Focused(&s.binaryArgs):
		s.lastPanel = s.disasmPanel()
	case gtx.Focused(s.editor), gtx.Focused(&s.mainFocus), s.findBarFocused(gtx):
		s.lastPanel = panelEditor
	case gtx.Focused(&s.explorerFocus), gtx.Focused(&s.explorer.input), gtx.Focused(&s.explorer.searchInput), gtx.Focused(&s.explorer.learn.predInput), s.explorer.menu.Focused(gtx):
		s.lastPanel = panelExplorer
	case gtx.Focused(&s.regFocus), gtx.Focused(&s.regEditInput), gtx.Focused(&s.binaryDock.filter):
		s.lastPanel = panelRegisters
	case gtx.Focused(&s.subFocus), gtx.Focused(&s.memInput), gtx.Focused(&s.memWriteAddr), gtx.Focused(&s.memWriteHex), gtx.Focused(&s.simdEditInput), gtx.Focused(&s.watchExprInput),
		gtx.Focused(&s.traceCols), gtx.Focused(&s.traceSkip), gtx.Focused(&s.traceCond), s.values.inputFocused(gtx), s.inspectorMoreMenu.Focused(gtx):
		s.lastPanel = panelInspector
	case gtx.Focused(&s.consoleFocus), gtx.Focused(&s.consoleInput):
		s.lastPanel = panelConsole
	}
	return s.lastPanel
}

func (s *Shell) findBarFocused(gtx layout.Context) bool {
	return s.findBar != nil && (gtx.Focused(&s.findBar.findInput) || gtx.Focused(&s.findBar.replaceInput))
}

// focusPanel moves keyboard focus to panel id. The region tag takes focus on
// the next frame, so lastPanel is updated now to keep a second key press in
// the same frame cycling from the new panel.
func (s *Shell) focusPanel(gtx layout.Context, id panelID) {
	s.lastPanel = id
	gtx.Execute(key.FocusCmd{Tag: s.panelTag(id)})
}

var panelScrollKeys = []key.Name{
	key.NameUpArrow, key.NameDownArrow, key.NamePageUp, key.NamePageDown, key.NameHome, key.NameEnd,
}

// panelFrame lays out w as panel id: it recedes the header strips of a panel
// that does not hold focus when dim_unfocused is on, makes the panel a focus
// target, scrolls list with the arrow, page and home/end keys while the panel
// holds focus, and draws a FocusRing border on the focused panel. The editor
// brings its own focus target and keys, so only its dimming and ring apply.
func (s *Shell) panelFrame(gtx layout.Context, id panelID, list *widget.List, w layout.Widget) layout.Dimensions {
	focused := s.focusedPanel(gtx)
	// region is the tag of the panel's area. It stays registered while a graph in
	// it holds the focus, so that focus can come back in the same frame.
	region := s.panelTag(id)
	if id == panelEditor && s.disasmFront {
		region = &s.mainFocus
	}
	// A press landed in this panel last frame. Widgets in it that take focus
	// have done so by now; when none did, the panel region takes it.
	if s.pressedTag != nil && s.pressedTag == region {
		s.pressedTag = nil
		// Tab onto a button of the lower pane leaves the last panel as it was,
		// which may be the registers.
		if focused != id || (id == panelRegisters && s.regSplit.lower) {
			s.focusPanel(gtx, id)
			focused = id
		}
	}
	orig := s.th
	dimmed := orig.DimUnfocused && id != focused
	if dimmed {
		s.th = s.dimTh
	}
	callID, callout, isTarget := tutorialCalloutTarget(s.tutorialPtr)
	isTarget = isTarget && callID == id
	if isTarget {
		w = s.calloutStrip(callout, w)
	}
	dims := w(gtx)
	// A refreshState inside w may have installed a newer theme; keep it.
	if dimmed && s.th == s.dimTh {
		s.th = orig
	}

	tag := s.panelTag(id)
	defer clip.Rect(image.Rectangle{Max: dims.Size}).Push(gtx.Ops).Pop()
	if region != s.editor {
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, region)
		pass.Pop()
		s.handlePanelKeys(gtx, region, list)
	}
	if gtx.Focused(tag) || (s.th.DimUnfocused && id == s.lastPanel) {
		strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), s.th.Palette.FocusRing)
	} else if isTarget && id != focused {
		strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(2), 1), s.th.Palette.Accent)
	}
	return dims
}

// handlePanelKeys accepts focus for tag, notes pointer presses so a click
// moves the panel's focus, and scrolls list on navigation keys.
func (s *Shell) handlePanelKeys(gtx layout.Context, tag event.Tag, list *widget.List) {
	filters := make([]event.Filter, 0, len(panelScrollKeys)+2)
	filters = append(filters, key.FocusFilter{Target: tag}, pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Release | pointer.Cancel})
	for _, n := range panelScrollKeys {
		filters = append(filters, key.Filter{Focus: tag, Name: n})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		if pe, ok := ev.(pointer.Event); ok {
			s.regSplit.held = pe.Kind == pointer.Press
			if pe.Kind == pointer.Press {
				s.pressedTag = tag
				gtx.Execute(op.InvalidateCmd{})
			}
			continue
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press || list == nil || list.Position.Count == 0 {
			continue
		}
		step, page := scrollSteps(list.Position)
		switch ke.Name {
		case key.NameUpArrow:
			list.ScrollBy(-step)
		case key.NameDownArrow:
			list.ScrollBy(step)
		case key.NamePageUp:
			list.ScrollBy(-page)
		case key.NamePageDown:
			list.ScrollBy(page)
		case key.NameHome:
			list.ScrollTo(0)
		case key.NameEnd:
			list.ScrollTo(math.MaxInt)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
}

// scrollSteps returns how many rows the arrow and page keys move a list by.
// With no row whole on screen they move by part of one, so that no part of a
// tall row is skipped.
func scrollSteps(pos layout.Position) (step, page float32) {
	whole := pos.Count
	if pos.Offset > 0 {
		whole--
	}
	if pos.OffsetLast < 0 {
		whole--
	}
	if whole < 1 {
		return 0.25, 0.25
	}
	return 1, float32(pos.Count)
}
