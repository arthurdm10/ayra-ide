package panels

import (
	"fmt"
	"image"
	"image/color"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type debugBPRow struct {
	line    int
	label   string
	code    string // the text of the line
	note    string // why the program does not stop on the line
	summary string
	mark    app.BreakpointMark
	opts    app.BreakpointOptions
}

// debugSidebar holds widget state and cached display strings for the Debug
// activity-rail sidebar (Breakpoints, Watchpoints, Syscall Catchpoints).
type debugSidebar struct {
	btnBPAdd widget.Clickable
	btnWPAdd widget.Clickable
	btnCatch widget.Clickable

	bpRevealBtns []widget.Clickable
	bpEditBtns   []widget.Clickable
	bpRemoveBtns []widget.Clickable
	wpRemoveBtns []widget.Clickable

	bpDocID string
	bpLines []int
	bpOpts  map[int]app.BreakpointOptions
	bpText  string // what bpItems show the lines of
	bpAsm   toolchain.Kind
	bpItems []debugBPRow
	cards   []layout.FlexChild // of the section being drawn, kept between frames

	wpUsed  int
	wpLimit int
	wpBadge string

	sysName    string
	sysNum     int
	sysPhase   string
	sysSummary string
}

func (d *debugSidebar) syncBreakpoints(snap app.StateSnapshot, stops *lineStops) {
	if d.bpDocID == snap.ActiveTabID && d.bpText == snap.ActiveContent && d.bpAsm == snap.Assembler && slices.Equal(d.bpLines, snap.Breakpoints) && maps.Equal(d.bpOpts, snap.BreakpointOpts) {
		return
	}
	d.bpDocID, d.bpText, d.bpAsm = snap.ActiveTabID, snap.ActiveContent, snap.Assembler
	d.bpLines = append(d.bpLines[:0], snap.Breakpoints...)
	if len(snap.BreakpointOpts) == 0 {
		clear(d.bpOpts)
	} else {
		if d.bpOpts == nil {
			d.bpOpts = make(map[int]app.BreakpointOptions, len(snap.BreakpointOpts))
		} else {
			clear(d.bpOpts)
		}
		maps.Copy(d.bpOpts, snap.BreakpointOpts)
	}
	d.bpItems = d.bpItems[:0]
	rest, at := snap.ActiveContent, 1 // the source from line at on
	for _, line := range snap.Breakpoints {
		for ; at < line; at++ {
			_, rest, _ = strings.Cut(rest, "\n")
		}
		code, _, _ := strings.Cut(rest, "\n")
		opts := snap.BreakpointOpts[line]
		var parts []string
		if opts.Disabled {
			parts = append(parts, "disabled")
		}
		if opts.Condition != "" {
			parts = append(parts, "when "+opts.Condition)
		}
		if opts.IgnoreCount > 0 {
			parts = append(parts, "skip "+strconv.Itoa(opts.IgnoreCount))
		}
		if opts.LogMessage != "" {
			parts = append(parts, "log: "+opts.LogMessage)
		}
		d.bpItems = append(d.bpItems, debugBPRow{
			line:    line,
			label:   "Line " + strconv.Itoa(line),
			summary: strings.Join(parts, " · "),
			code:    strings.Join(strings.Fields(code), " "),
			note:    stops.note(line-1, opts),
			mark:    stops.mark(line-1, opts),
			opts:    opts,
		})
	}
}

func (d *debugSidebar) syncWatchBadge(used, limit int) {
	if d.wpUsed == used && d.wpLimit == limit && d.wpBadge != "" {
		return
	}
	d.wpUsed, d.wpLimit = used, limit
	d.wpBadge = fmt.Sprintf("%d / %d DR", used, limit)
}

func (d *debugSidebar) syncSyscallSummary(info *app.SyscallInfo) {
	if info == nil {
		d.sysName, d.sysNum, d.sysPhase, d.sysSummary = "", 0, "", ""
		return
	}
	if d.sysName == info.Name && d.sysNum == info.Number && d.sysPhase == info.Phase && d.sysSummary != "" {
		return
	}
	d.sysName, d.sysNum, d.sysPhase = info.Name, info.Number, info.Phase
	name := info.Name
	if name == "" {
		name = "#" + strconv.Itoa(info.Number)
	}
	d.sysSummary = fmt.Sprintf("Last: %s (%s)", name, info.Phase)
}

func (s *Shell) layoutDebugSidebar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	ds := &s.debugSide

	ds.syncBreakpoints(snap, &s.bpGutter.stops)
	limit := snap.WatchLimit
	if limit <= 0 {
		limit = debug.MaxHardwareWatchpoints
	}
	ds.syncWatchBadge(len(snap.Watchpoints), limit)
	ds.syncSyscallSummary(snap.LastSyscall)

	for len(ds.bpRevealBtns) < len(ds.bpItems) {
		ds.bpRevealBtns = append(ds.bpRevealBtns, widget.Clickable{})
		ds.bpEditBtns = append(ds.bpEditBtns, widget.Clickable{})
		ds.bpRemoveBtns = append(ds.bpRemoveBtns, widget.Clickable{})
	}
	for len(ds.wpRemoveBtns) < len(snap.Watchpoints) {
		ds.wpRemoveBtns = append(ds.wpRemoveBtns, widget.Clickable{})
	}

	if ds.btnBPAdd.Clicked(gtx) && s.loadedTabID != "" {
		line, _ := s.editor.CaretPos()
		opts, _ := s.ctrl.BreakpointAt(s.loadedTabID, line)
		s.bpDialog.Open(s.loadedTabID, line, opts)
	}
	if ds.btnWPAdd.Clicked(gtx) {
		s.showInspectorTab(inspectorTabWatch)
		s.watchList.ScrollTo(watchpointFormRow(snap))
		gtx.Execute(key.FocusCmd{Tag: &s.watchExprInput})
	}
	if ds.btnCatch.Clicked(gtx) {
		s.ctrl.ToggleSyscallCatch()
	}
	for i, item := range ds.bpItems {
		if ds.bpRevealBtns[i].Clicked(gtx) && s.loadedTabID != "" {
			s.showSource()
			s.ctrl.RevealLocation(s.loadedTabID, item.line, 1)
		}
		if ds.bpEditBtns[i].Clicked(gtx) && s.loadedTabID != "" {
			s.bpDialog.Open(s.loadedTabID, item.line-1, item.opts)
		}
		if ds.bpRemoveBtns[i].Clicked(gtx) && s.loadedTabID != "" {
			s.ctrl.ToggleBreakpoint(s.loadedTabID, item.line-1)
		}
	}
	for i, wp := range snap.Watchpoints {
		if ds.wpRemoveBtns[i].Clicked(gtx) {
			s.ctrl.RemoveWatchpoint(wp.ID)
		}
	}

	catching := snap.SyscallCatch // its closure reaches the heap, and would take all of snap with it
	sectionHeader := func(gtx layout.Context, title string, right layout.Widget) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := s.th.Label(config.SectionWorkspace, font.Bold, title)
					l.Color = p.TextMuted
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Flexed(1, flexSpacer),
				layout.Rigid(right),
			)
		})
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.PanelHeader(gtx, s.th, config.SectionWorkspace, "DEBUG", "")
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.List(s.th.Material, &s.explorer.debugList).Layout(gtx, 3, func(gtx layout.Context, section int) layout.Dimensions {
				switch section {
				case 0:
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return sectionHeader(gtx, "BREAKPOINTS", func(gtx layout.Context) layout.Dimensions {
								return components.CompactIconButton(gtx, s.th, config.SectionWorkspace, &ds.btnBPAdd, components.IconAdd, "Add Breakpoint", p.Accent, false)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if len(ds.bpItems) == 0 {
								return layout.Inset{Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(config.SectionWorkspace, font.Normal, "No breakpoints in active file.")
									l.Color = p.TextMuted
									return l.Layout(gtx)
								})
							}
							ds.cards = ds.cards[:0]
							for i := range ds.bpItems {
								ds.cards = append(ds.cards, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return s.layoutBreakpointCard(gtx, i, &ds.bpItems[i])
								}))
							}
							return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ds.cards...)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.HDivider(gtx, p.Border)
						}),
					)
				case 1:
					badgeFg := p.Accent
					if len(snap.Watchpoints) >= limit {
						badgeFg = p.Warning
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return sectionHeader(gtx, "WATCHPOINTS", func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.Pill(gtx, s.th, config.SectionWorkspace, ds.wpBadge, p.HeaderBg, badgeFg)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.CompactIconButton(gtx, s.th, config.SectionWorkspace, &ds.btnWPAdd, components.IconAdd, "Add Watchpoint", p.Accent, false)
									}),
								)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if len(snap.Watchpoints) == 0 {
								return layout.Inset{Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(config.SectionWorkspace, font.Normal, "Add a register or memory address to pause on changes.")
									l.Color = p.TextMuted
									return l.Layout(gtx)
								})
							}
							ds.cards = ds.cards[:0]
							for i, wp := range snap.Watchpoints {
								kindLabel := "W"
								switch wp.Spec.Kind {
								case debug.WatchRead:
									kindLabel = "R"
								case debug.WatchAccess:
									kindLabel = "RW"
								}
								ds.cards = append(ds.cards, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return components.Card(gtx, s.th, p.Bg, p.Border, func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														return components.Pill(gtx, s.th, config.SectionWorkspace, fmt.Sprintf("%s %dB", kindLabel, wp.Spec.Width), p.HeaderBg, p.Warning)
													}),
													layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
													layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
														l := s.th.Label(config.SectionWorkspace, font.Normal, wp.Wrapped)
														l.Color = p.Text
														l.MaxLines = 1
														return l.Layout(gtx)
													}),
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														return components.CompactIconButton(gtx, s.th, config.SectionWorkspace, &ds.wpRemoveBtns[i], components.IconClose, "Remove watchpoint", p.Danger, false)
													}),
												)
											})
										})
									})
								}))
							}
							return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ds.cards...)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.HDivider(gtx, p.Border)
						}),
					)
				default:
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return sectionHeader(gtx, "SYSCALL CATCHPOINTS", func(gtx layout.Context) layout.Dimensions {
								return layout.Dimensions{}
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Bottom: unit.Dp(10), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								var buf [4]layout.FlexChild
								items := buf[:0]
								items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, s.th, config.SectionWorkspace, &ds.btnCatch, "Catch Syscalls", p.Accent, catching)
								}))
								if ds.sysSummary != "" {
									items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return components.Pill(gtx, s.th, config.SectionWorkspace, ds.sysSummary, p.HeaderBg, p.Accent)
										})
									}))
								}
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
							})
						}),
					)
				}
			})
		}),
	)
}

// layoutBreakpointCard draws a breakpoint of the Debug sidebar. The buttons share
// only its first line, so that the code gets the whole width.
func (s *Shell) layoutBreakpointCard(gtx layout.Context, i int, item *debugBPRow) layout.Dimensions {
	p, ds := s.th.Palette, &s.debugSide
	base := s.th.Section(config.SectionWorkspace)
	line := func(section config.FontSection, text string, col color.NRGBA, maxLines int) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if text == "" {
				return layout.Dimensions{}
			}
			l := s.th.Label(section, font.Normal, text)
			l.TextSize, l.LineHeight = base.Size, base.LineHeight
			l.Color = col
			l.MaxLines = maxLines
			return l.Layout(gtx)
		})
	}
	content := func(gtx layout.Context) layout.Dimensions {
		gtx = fullWidth(gtx)
		m := op.Record(gtx.Ops)
		free := gtx
		free.Constraints.Min = image.Point{}
		buttons := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(free,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactIconButton(gtx, s.th, config.SectionWorkspace, &ds.bpEditBtns[i], components.IconEdit, "Edit "+item.label, p.TextMuted, false)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactIconButton(gtx, s.th, config.SectionWorkspace, &ds.bpRemoveBtns[i], components.IconClose, "Remove "+item.label, p.Danger, false)
			}),
		)
		drawButtons := m.Stop()

		title := func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = max(gtx.Constraints.Max.X-buttons.Size.X, 0)
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, buttons.Size.Y)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					side := gtx.Dp(10)
					paintBreakpoint(gtx, f32.Pt(float32(side)/2, float32(side)/2), item.mark, false, p)
					return layout.Dimensions{Size: image.Pt(side, side)}
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0 // centered beside the mark
					l := s.th.Label(config.SectionWorkspace, font.SemiBold, item.label)
					l.Color = p.Text
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
			)
		}
		dims := ds.bpRevealBtns[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(title),
				line(config.SectionEditor, item.code, p.Text, 1),
				line(config.SectionWorkspace, item.note, p.Warning, 0),
				line(config.SectionWorkspace, item.summary, p.TextMuted, 1),
			)
		})
		defer op.Offset(image.Pt(dims.Size.X-buttons.Size.X, 0)).Push(gtx.Ops).Pop()
		drawButtons.Add(gtx.Ops)
		return dims
	}
	return layout.Inset{Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		dims := components.Card(gtx, s.th, p.Bg, p.Border, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(7), Right: unit.Dp(4)}.Layout(gtx, content)
		})
		if gtx.Focused(&ds.bpRevealBtns[i]) {
			strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), p.FocusRing)
		}
		return dims
	})
}
