package panels

import (
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
)

// disasmTabID is the ID of the Disassembly tab in the main tab strip. No
// document can have it: a path never holds a NUL.
const disasmTabID = "\x00disassembly"

// moveDisasm moves the disassembly panel to the main panel, or back to the
// inspector, and focuses it there. Its widgets exist once, so this must run
// before the frame is laid out.
func (s *Shell) moveDisasm(gtx layout.Context, toMain bool) {
	s.placeDisasm(toMain)
	tag := s.disasmTag()
	if s.cfg.active {
		tag = &s.cfg.tag
	}
	s.focusDisasm(gtx, tag)
}

func (s *Shell) placeDisasm(toMain bool) {
	s.disasmMain = toMain
	if !toMain {
		s.disasmFront = false
	} else if s.activeInspectorTab == inspectorTabDisasm {
		s.activeInspectorTab = inspectorTabStack
	}
}

// showDisasm makes the disassembly visible where it is, without moving focus.
func (s *Shell) showDisasm() {
	if !s.disasmMain {
		s.activeInspectorTab = inspectorTabDisasm
		return
	}
	s.tabBar.Reveal(disasmTabID)
	if s.disasmFront {
		return
	}
	s.disasmFront = true
	// These belong to the source, which is no longer drawn.
	if s.findBar != nil && s.findBar.Open() {
		s.findBar.Close()
		s.applyFindDecorations()
	}
	s.clearHover()
	s.sigHelpActive = false
}

// lessonStep identifies the lesson step on display.
type lessonStep struct {
	pack, lesson, syntax string
	step                 int
}

// showSource brings the source in front of the disassembly, whose tab stays open.
func (s *Shell) showSource() {
	if !s.disasmFront {
		return
	}
	s.disasmFront = false
	if s.lastPanel == panelEditor {
		s.focusEditor = true // what had the focus is no longer drawn
	}
}

// syncMainTab brings the source to the front when the user navigated to a place
// in it, opened the solution of a lesson, or reached a lesson step about it. The
// active source tab says none of these: a debug stop in another file changes it
// too. A step about the disassembly moves that to the main panel, in front.
func (s *Shell) syncMainTab(snap app.StateSnapshot) {
	defer func() { s.explorer.learn.sourceHidden = s.disasmFront }()
	if snap.Reveal.Seq != s.seenReveal {
		s.seenReveal = snap.Reveal.Seq
		s.showSource()
	}
	if learn := &s.explorer.learn; learn.openedSource {
		learn.openedSource = false
		s.showSource()
	}
	if snap.Tutorial == nil || snap.Tutorial.Active == nil {
		s.seenStep = lessonStep{}
		return
	}
	// A lesson that is not on display keeps seenStep, so coming back to the same
	// step does not hide the disassembly. Another lesson, or this one for the other
	// assembler, makes every step new.
	a := snap.Tutorial.Active
	if s.shownTutorial(snap) == nil {
		if a.PackID != s.seenStep.pack || a.ID != s.seenStep.lesson || a.Syntax != s.seenStep.syntax {
			s.seenStep = lessonStep{}
		}
		return
	}
	if step := (lessonStep{a.PackID, a.ID, a.Syntax, a.Step}); step != s.seenStep {
		s.seenStep = step
		switch a.FocusTarget {
		case "editor":
			s.showSource()
		case "disasm":
			s.placeDisasm(true)
			s.showDisasm()
		}
	}
}

// cycleTab selects the tab step places from the one shown. The disassembly,
// while it is in the main panel, comes after the source tabs.
func (s *Shell) cycleTab(gtx layout.Context, snap app.StateSnapshot, step int) bool {
	n := len(snap.Tabs)
	cur := slices.IndexFunc(snap.Tabs, func(t app.TabSummary) bool { return t.ID == s.loadedTabID })
	if s.disasmFront {
		cur = n
	}
	if s.disasmMain {
		n++
	}
	next := ((cur+step)%n + n) % n
	if next == len(snap.Tabs) {
		s.showDisasm()
		s.focusPanel(gtx, panelEditor)
		return false
	}
	s.showSource()
	return s.ctrl.SelectTab(snap.Tabs[next].ID)
}

// focusDisasm shows the disassembly and focuses tag, one of its targets.
func (s *Shell) focusDisasm(gtx layout.Context, tag event.Tag) {
	s.showDisasm()
	s.lastPanel = s.disasmPanel()
	gtx.Execute(key.FocusCmd{Tag: tag})
	gtx.Execute(op.InvalidateCmd{})
}

// disasmContent tells apart the contents of the disassembly panel that have
// focus targets of their own.
type disasmContent struct{ visible, static, graph bool }

func (s *Shell) disasmContent(snap app.StateSnapshot) disasmContent {
	return disasmContent{s.disasmVisible(), staticDisasmShown(snap), s.cfg.active}
}

// keepDisasmFocus returns the focus to the disassembly when the graph or field
// that held it is no longer drawn, as Gio then leaves nothing focused. A graph
// that comes back in the main panel takes the focus from the panel itself.
func (s *Shell) keepDisasmFocus(gtx layout.Context, snap app.StateSnapshot) {
	if !s.disasmVisible() || s.lastPanel != s.disasmPanel() || s.modalOpen(snap) {
		return
	}
	if gtx.Focused(nil) || (s.disasmFront && s.cfg.active && gtx.Focused(&s.mainFocus)) {
		s.focusPanel(gtx, s.disasmPanel())
	}
}

// disasmTag is the focus target of the disassembly panel itself. The inspector
// keeps its own while the panel is in the main panel.
func (s *Shell) disasmTag() event.Tag {
	if s.disasmMain {
		return &s.mainFocus
	}
	return &s.subFocus
}

// disasmPanel is the panel the disassembly is part of.
func (s *Shell) disasmPanel() panelID {
	if s.disasmMain {
		return panelEditor
	}
	return panelInspector
}

func (s *Shell) disasmVisible() bool {
	if s.disasmMain {
		return s.disasmFront
	}
	return s.activeInspectorTab == inspectorTabDisasm
}

// disasmScrollList is the list that panel scroll keys move.
func (s *Shell) disasmScrollList(snap app.StateSnapshot) *widget.List {
	if staticDisasmShown(snap) {
		return s.staticScrollList(snap)
	}
	return &s.disasmList
}

// applyStripAction runs the click on the Disassembly tab that the last layout
// read, now that nothing is drawn yet.
func (s *Shell) applyStripAction(gtx layout.Context) {
	switch s.stripAction {
	case components.TabSelect:
		s.showDisasm()
		s.focusPanel(gtx, s.disasmPanel())
	case components.TabClose:
		s.moveDisasm(gtx, false)
	}
	s.stripAction = components.TabNone
}

// layoutTabStrip draws the source tabs, followed by the Disassembly tab while it
// is in the main panel. It returns the state after any click.
func (s *Shell) layoutTabStrip(gtx layout.Context, snap app.StateSnapshot) (layout.Dimensions, app.StateSnapshot) {
	items := make([]components.TabItem, len(snap.Tabs), len(snap.Tabs)+1)
	for i, tab := range snap.Tabs {
		items[i] = components.TabItem{
			ID:      tab.ID,
			Title:   tab.Title,
			Dirty:   tab.Dirty,
			Active:  tab.ID == snap.ActiveTabID && !s.disasmFront,
			IsEntry: tab.IsEntry,
		}
	}
	if s.disasmMain {
		items = append(items, components.TabItem{ID: disasmTabID, Title: "Disassembly", Active: s.disasmFront})
	}

	dims, act := s.tabBar.Layout(gtx, s.th, items)
	if act.ID == disasmTabID {
		s.stripAction = act.Kind
		gtx.Execute(op.InvalidateCmd{})
		return dims, snap
	}
	switch act.Kind {
	case components.TabSelect:
		s.showSource()
		gtx.Execute(op.InvalidateCmd{})
		if s.ctrl.SelectTab(act.ID) {
			snap, _ = s.refreshState()
		}
	case components.TabClose:
		if s.ctrl.CloseTab(act.ID) {
			snap, _ = s.refreshState()
		}
	}
	return dims, snap
}

// layoutMainDisasm draws the disassembly in the editor's place, with Copy and
// Dock merged onto the tab strip row.
func (s *Shell) layoutMainDisasm(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	button := func(btn *widget.Clickable, label string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, s.th, config.SectionEditor, btn, label, p.Text, false)
			})
		})
	}
	components.FillRect(gtx, p.PanelBg)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Background{}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					return fillMinRect(gtx, p.HeaderBg)
				},
				func(gtx layout.Context) layout.Dimensions {
					gtx = fullWidth(gtx)
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							var dims layout.Dimensions
							dims, snap = s.layoutTabStrip(gtx, snap)
							return dims
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									button(&s.btnDisasmCopy, "Copy"),
									button(&s.btnDisasmPlace, "Dock"),
								)
							})
						}),
					)
				},
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			s.layoutDisasm(gtx, snap)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
	)
}
