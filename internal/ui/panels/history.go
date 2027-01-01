package panels

import (
	"fmt"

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

// recordStatusText describes the recording state in words, so it never relies
// on color alone.
func recordStatusText(rec debug.RecordStatus) string {
	switch rec.Mode {
	case debug.RecordFull:
		return fmt.Sprintf("Recording on: %d of %d instructions logged", rec.Logged, rec.Max)
	case debug.RecordReadOnly:
		if rec.Message != "" {
			return "Recording stopped (read-only): " + rec.Message
		}
		return "Recording stopped (read-only)"
	case debug.RecordReplay:
		switch {
		case rec.AtHistoryEnd:
			return "End of the recording: step backward, or restart to replay it from the start"
		case rec.AtHistoryStart:
			return "Start of the recording"
		}
		return "Replaying an rr recording: step backward freely; registers and memory are read-only"
	}
	return "Recording off: press Rec to step backward"
}

// layoutHistory renders the History tab: an Older / Newer / Live bar, the recording status,
// and the bounded stop list newest first. Clicking a row inspects that stop
// read-only; the row being inspected is marked by an icon and the newest is "live".
func (s *Shell) layoutHistory(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	entries := snap.History
	for len(s.historyRows) < len(entries) {
		s.historyRows = append(s.historyRows, widget.Clickable{})
	}
	for i := range entries {
		if s.historyRows[i].Clicked(gtx) {
			s.ctrl.HistorySelect(i)
		}
	}
	status := func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionStack, font.Normal, recordStatusText(snap.RecordStatus))
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}
	bar := func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.CompactButtonWithIcon(gtx, s.th, config.SectionStack, &s.btnHistPrev, components.IconChevronLeft, "Older", p.Accent, false)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.CompactButtonWithIcon(gtx, s.th, config.SectionStack, &s.btnHistNext, components.IconChevronRight, "Newer", p.Accent, false)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.CompactButton(gtx, s.th, config.SectionStack, &s.btnHistLive, "Live", p.Success, snap.HistoryCursor < 0)
				}),
			)
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(bar),
		layout.Rigid(status),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(entries) == 0 {
				return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := s.th.Label(config.SectionStack, font.Normal, "Stops appear here as you step. Click one to inspect it read-only.")
					l.Color = p.TextMuted
					return l.Layout(gtx)
				})
			}
			return material.List(s.th.Material, &s.historyList).Layout(gtx, len(entries), func(gtx layout.Context, row int) layout.Dimensions {
				i := len(entries) - 1 - row
				return s.layoutHistoryRow(gtx, snap, i, row)
			})
		}),
	)
}

func (s *Shell) layoutHistoryRow(gtx layout.Context, snap app.StateSnapshot, i, row int) layout.Dimensions {
	p := s.th.Palette
	e := snap.History[i]
	selected := snap.HistoryCursor == i
	live := i == len(snap.History)-1
	txt := fmt.Sprintf("#%d  0x%x", e.Seq, e.RIP)
	if e.Line > 0 {
		txt += fmt.Sprintf("  line %d", e.Line)
	}
	if e.Insn != "" {
		txt += "  " + e.Insn
	}
	if sum := e.Summary(); sum != "" {
		txt += "  " + sum
	}
	if live {
		txt += "  (live)"
	}
	bg := p.PanelBg
	switch {
	case selected:
		bg = p.SelectionBg
	case snap.ZebraRows && row%2 == 1:
		bg = p.HeaderBg
	}
	weight := font.Normal
	if selected {
		weight = font.Bold
	}
	return s.historyRows[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, bg) },
			func(gtx layout.Context) layout.Dimensions {
				gtx = fullWidth(gtx)
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if live && snap.HistoryCursor < 0 {
								gtx.Constraints.Min.X = gtx.Dp(markWidth)
								l := s.th.Label(config.SectionStack, weight, "●")
								l.Color = p.Text
								return l.Layout(gtx)
							}
							return s.rowMark(gtx, selected, p.Text, "Inspected stop")
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionStack, weight, txt)
							l.Color = p.Text
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
					)
				})
			},
		)
	})
}

// layoutHistoryBanner marks that the panels show a past stop, not the live
// process, and offers the way back.
func (s *Shell) layoutHistoryBanner(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	e := snap.History[snap.HistoryCursor]
	where := fmt.Sprintf("stop #%d  0x%x", e.Seq, e.RIP)
	if e.Line > 0 {
		where += fmt.Sprintf("  line %d", e.Line)
	}
	return s.banner(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Pill(gtx, s.th, config.SectionRegisters, "HISTORY", p.PanelBg, p.Warning)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionRegisters, font.Normal, where+" (read-only)")
				l.Color = p.Text
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, s.th, config.SectionRegisters, &s.btnHistBannerLive, "Live", p.Success, false)
			}),
		)
	})
}

// isMinorFlag reports whether flag is hidden by default in the compact flag
// explainer banner.
func isMinorFlag(flag string) bool {
	return flag == "PF" || flag == "AF"
}

// layoutFlagReasonsBanner explains the flags the last forward instruction
// changed in plain language. Minor flags (PF, AF) stay collapsed behind a
// toggle button by default to keep register list height steady.
func (s *Shell) layoutFlagReasonsBanner(gtx layout.Context, reasons []debug.FlagReason) layout.Dimensions {
	if s.btnToggleMinorFlags.Clicked(gtx) {
		s.showMinorFlags = !s.showMinorFlags
	}
	var hasPF, hasAF bool
	for _, r := range reasons {
		switch r.Flag {
		case "PF":
			hasPF = true
		case "AF":
			hasAF = true
		}
	}
	hasMinor := hasPF || hasAF
	toggleLabel := ""
	if hasMinor {
		switch {
		case s.showMinorFlags && hasPF && hasAF:
			toggleLabel = "Hide PF/AF"
		case s.showMinorFlags && hasPF:
			toggleLabel = "Hide PF"
		case s.showMinorFlags:
			toggleLabel = "Hide AF"
		case hasPF && hasAF:
			toggleLabel = "+ PF/AF"
		case hasPF:
			toggleLabel = "+ PF"
		default:
			toggleLabel = "+ AF"
		}
	}
	p := s.th.Palette
	var buf [10]layout.FlexChild
	children := buf[:0]
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		var hdr [5]layout.FlexChild
		h := hdr[:0]
		h = append(h,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Pill(gtx, s.th, config.SectionRegisters, "FLAGS", p.PanelBg, p.Accent)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionRegisters, font.SemiBold, "changed by "+reasons[0].Insn)
				l.Color = p.Text
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
		)
		if hasMinor {
			h = append(h,
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					accent := p.TextMuted
					if s.showMinorFlags {
						accent = p.Accent
					}
					return components.CompactButton(gtx, s.th, config.SectionRegisters, &s.btnToggleMinorFlags, toggleLabel, accent, s.showMinorFlags)
				}),
			)
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, h...)
	}))
	for _, r := range reasons {
		if isMinorFlag(r.Flag) && !s.showMinorFlags {
			continue
		}
		bit := 0
		if r.Set {
			bit = 1
		}
		txt := fmt.Sprintf("%s=%d  %s", r.Flag, bit, r.Reason)
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionRegisters, font.Normal, txt)
			l.Color = p.Text
			return layout.Inset{Left: unit.Dp(4), Top: unit.Dp(2)}.Layout(gtx, l.Layout)
		}))
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, p.PanelBg) },
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.Card(gtx, s.th, p.Bg, p.Border, func(gtx layout.Context) layout.Dimensions {
					gtx = fullWidth(gtx)
					return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
					})
				})
			})
		},
	)
}

// banner draws content on the inspector's banner strip, as the branch and
// syscall banners do.
func (s *Shell) banner(gtx layout.Context, content layout.Widget) layout.Dimensions {
	p := s.th.Palette
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, p.HeaderBg) },
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, content)
		},
	)
}
