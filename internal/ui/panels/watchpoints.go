package panels

import (
	"fmt"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// layoutWatchTab draws the watched values above the watchpoints. Both forms are
// rows of the one list, or a short pane would have no room for what they add.
func (s *Shell) layoutWatchTab(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	if s.watchWidth == 0 {
		s.watchWidth = 8
	}
	for {
		ev, ok := s.watchExprInput.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			if expr := strings.TrimSpace(s.watchExprInput.Text()); expr != "" {
				s.ctrl.AddWatchpoint(expr, s.watchWidth, s.watchKind)
				s.watchExprInput.SetText("")
			}
		}
	}
	snap = s.updateValues(gtx, snap)
	for len(s.watchRemoveBtns) < len(snap.Watchpoints) {
		s.watchRemoveBtns = append(s.watchRemoveBtns, widget.Clickable{})
	}

	form := watchpointFormRow(snap)
	rows := form + 1 + max(len(snap.Watchpoints), 1)
	return material.List(s.th.Material, &s.watchList).Layout(gtx, rows, func(gtx layout.Context, i int) layout.Dimensions {
		switch {
		case i == 0:
			return s.layoutValueForm(gtx, snap)
		case i == form:
			return s.layoutWatchpointForm(gtx, snap)
		case i < form && len(snap.Values) == 0:
			return s.watchHint(gtx, "Add a register, a flag or memory to see its value at every stop.")
		case i < form:
			return s.layoutValueRow(gtx, snap, i-1)
		case len(snap.Watchpoints) == 0:
			return s.watchHint(gtx, "No active watchpoints (x86-64 supports up to 4 DR0–DR3).")
		default:
			return s.layoutWatchpointRow(gtx, snap, i-form-1)
		}
	})
}

// watchpointFormRow is the row of the Watch tab where the watchpoints begin: after
// the form of the values and their rows, or the hint that there are none.
func watchpointFormRow(snap app.StateSnapshot) int { return 1 + max(len(snap.Values), 1) }

// watchHint stands in the place of the rows of an empty list.
func (s *Shell) watchHint(gtx layout.Context, text string) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := s.th.Label(config.SectionMemory, font.Normal, text)
		l.Color = s.th.Palette.TextMuted
		return l.Layout(gtx)
	})
}

func (s *Shell) layoutWatchpointForm(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	used := len(snap.Watchpoints)
	limit := snap.WatchLimit
	if limit <= 0 {
		limit = debug.MaxHardwareWatchpoints
	}
	badgeFg := p.Accent
	if used >= limit {
		badgeFg = p.Warning
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMemory, font.Bold, "HARDWARE WATCH")
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionMemory, fmt.Sprintf("%d / %d DR", used, limit), p.HeaderBg, badgeFg)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.TextField(gtx, s.th, config.SectionMemory, &s.watchExprInput, "symbol or 0x402000")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnWatchAdd, "Add", p.Accent, false)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				wBtn := func(btn *widget.Clickable, label string, w int) layout.FlexChild {
					return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, btn, label, p.Accent, s.watchWidth == w)
					})
				}
				kBtn := func(btn *widget.Clickable, label string, k debug.WatchKind) layout.FlexChild {
					return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, btn, label, p.Warning, s.watchKind == k)
					})
				}
				gap := layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					wBtn(&s.btnWatchW1, "1B", 1), gap,
					wBtn(&s.btnWatchW2, "2B", 2), gap,
					wBtn(&s.btnWatchW4, "4B", 4), gap,
					wBtn(&s.btnWatchW8, "8B", 8),
					layout.Flexed(1, flexSpacer),
					kBtn(&s.btnWatchKW, "W", debug.WatchWrite), gap,
					kBtn(&s.btnWatchKR, "R", debug.WatchRead), gap,
					kBtn(&s.btnWatchKA, "RW", debug.WatchAccess),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
	)
}

func (s *Shell) layoutWatchpointRow(gtx layout.Context, snap app.StateSnapshot, i int) layout.Dimensions {
	p, wp := s.th.Palette, snap.Watchpoints[i]
	if s.watchRemoveBtns[i].Clicked(gtx) {
		s.ctrl.RemoveWatchpoint(wp.ID)
	}
	kindLabel := "W"
	switch wp.Spec.Kind {
	case debug.WatchRead:
		kindLabel = "R"
	case debug.WatchAccess:
		kindLabel = "RW"
	}
	bg := p.PanelBg
	if snap.ZebraRows && i%2 == 1 {
		bg = p.HeaderBg
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, bg) },
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionMemory, fmt.Sprintf("%s %dB", kindLabel, wp.Spec.Width), p.HeaderBg, p.Warning)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMemory, font.Normal, wp.Wrapped)
						l.Color = p.Text
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.watchRemoveBtns[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionMemory, font.Bold, "×")
							l.Color = p.Danger
							return l.Layout(gtx)
						})
					}),
				)
			})
		},
	)
}
