package panels

import (
	"strconv"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

// activityRail holds click state and cached badge strings for the slim left
// vertical navigation rail so rendering allocates zero strings per frame.
type activityRail struct {
	btnCode   widget.Clickable
	btnDebug  widget.Clickable
	btnBinary widget.Clickable
	btnLearn  widget.Clickable

	learnCount int
	learnBadge string
	debugCount int
	debugBadge string
}

func (r *activityRail) syncBadges(snap app.StateSnapshot) {
	lc := 0
	if snap.Tutorial != nil {
		lc = len(snap.Tutorial.Catalog)
	}
	if lc != r.learnCount {
		r.learnCount = lc
		if lc > 0 {
			r.learnBadge = strconv.Itoa(lc)
		} else {
			r.learnBadge = ""
		}
	}

	dc := len(snap.Breakpoints) + len(snap.Watchpoints)
	if snap.SyscallCatch {
		dc++
	}
	if dc != r.debugCount {
		r.debugCount = dc
		if dc > 0 {
			r.debugBadge = strconv.Itoa(dc)
		} else {
			r.debugBadge = ""
		}
	}
}

func (s *Shell) handleActivityRailClicks(gtx layout.Context) {
	r := &s.rail
	if r.btnCode.Clicked(gtx) {
		inCodeTab := s.explorer.activeTab == explorerTabFiles || s.explorer.activeTab == explorerTabOutline || s.explorer.activeTab == explorerTabSearch
		if inCodeTab && !s.disasmFront {
			s.sidebarHidden = !s.sidebarHidden
		} else {
			s.sidebarHidden = false
			s.explorer.activeTab = explorerTabFiles
			s.showSource()
		}
	}
	if r.btnDebug.Clicked(gtx) {
		if s.explorer.activeTab == explorerTabDebug && !s.sidebarHidden {
			s.sidebarHidden = true
		} else {
			s.sidebarHidden = false
			s.explorer.activeTab = explorerTabDebug
		}
	}
	if r.btnBinary.Clicked(gtx) {
		s.placeDisasm(true)
		s.showDisasm()
	}
	if r.btnLearn.Clicked(gtx) {
		if s.explorer.activeTab == explorerTabLearn && !s.sidebarHidden {
			s.sidebarHidden = true
		} else {
			s.sidebarHidden = false
			s.openLearn()
		}
	}
}

func (s *Shell) layoutActivityRail(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	r := &s.rail
	r.syncBadges(snap)

	railW := gtx.Dp(unit.Dp(48))
	gtx.Constraints.Min.X = railW
	gtx.Constraints.Max.X = railW

	inCodeTab := s.explorer.activeTab == explorerTabFiles || s.explorer.activeTab == explorerTabOutline || s.explorer.activeTab == explorerTabSearch
	codeActive := !s.sidebarHidden && inCodeTab && !s.disasmFront
	debugActive := !s.sidebarHidden && s.explorer.activeTab == explorerTabDebug
	binaryActive := s.disasmFront
	learnActive := !s.sidebarHidden && s.explorer.activeTab == explorerTabLearn

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.Bg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(3), Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.RailButton(gtx, s.th, &r.btnCode, components.IconCode, "Code", "", codeActive)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.RailButton(gtx, s.th, &r.btnDebug, components.IconDebug, "Debug", r.debugBadge, debugActive)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.RailButton(gtx, s.th, &r.btnBinary, components.IconBinary, "Binary", "", binaryActive)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.RailButton(gtx, s.th, &r.btnLearn, components.IconLearn, "Learn", r.learnBadge, learnActive)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{Size: gtx.Constraints.Min}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims := components.RailButton(gtx, s.th, &s.btnSettings, components.IconSettings, "Prefs", "", s.settings.Open())
						defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
						semantic.LabelOp("Settings").Add(gtx.Ops)
						return dims
					}),
				)
			})
		},
	)
}
