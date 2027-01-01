package panels

import (
	"fmt"
	"image"
	"image/color"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// markWidth is the width of the column that marks a row with a sign.
const markWidth = unit.Dp(14)

// rowMark draws the arrow that marks one row of a list, or as much room.
func (s *Shell) rowMark(gtx layout.Context, show bool, col color.NRGBA, name string) layout.Dimensions {
	w := gtx.Dp(markWidth)
	if !show {
		return layout.Dimensions{Size: image.Pt(w, 0)}
	}
	gtx.Constraints = layout.Constraints{Max: image.Pt(w, gtx.Constraints.Max.Y)}
	dims := components.Mark(gtx, components.IconPlay, s.th.Section(config.SectionEditor).LineHeight, col, name)
	dims.Size.X = w
	return dims
}

// rowButton lays out content as one of a row's own targets: named for screen
// readers, with a hand cursor and a focus ring, and at least as wide as width so
// that the columns stay aligned.
func (s *Shell) rowButton(gtx layout.Context, btn *widget.Clickable, width unit.Dp, name string, content layout.Widget) layout.Dimensions {
	dims := btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.DescriptionOp(name).Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		gtx.Constraints.Min.X = gtx.Dp(width)
		return content(gtx)
	})
	if gtx.Focused(btn) {
		strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), s.th.Palette.FocusRing)
	}
	return dims
}

// breakpointCell draws the breakpoint column of a row, with the marks of the
// editor's gutter. With canSet an unmarked row shows the ring: a click on it, or
// F9, sets a breakpoint there.
func (s *Shell) breakpointCell(gtx layout.Context, btn *widget.Clickable, mark app.BreakpointMark, canSet bool) layout.Dimensions {
	return s.rowButton(gtx, btn, markWidth, "Toggle breakpoint", func(gtx layout.Context) layout.Dimensions {
		// Without a sign too, the cell is as high as the row's text, all of it to click.
		dims := s.th.Label(config.SectionEditor, font.Bold, " ").Layout(gtx)
		name := "No breakpoint yet"
		switch mark {
		case app.PlainBreakpoint:
			name = "Breakpoint"
		case app.BreakpointWithOptions:
			name = "Breakpoint with options"
		case app.DisabledBreakpoint:
			name = "Disabled breakpoint"
		case app.BreakpointElsewhere:
			name = "Its line has a breakpoint" // no sign: a ring would promise a new one
		case app.NoBreakpoint:
			if !canSet {
				return dims
			}
		}
		semantic.LabelOp(name).Add(gtx.Ops)
		paintBreakpoint(gtx, layout.FPt(dims.Size).Div(2), mark, false, s.th.Palette)
		return dims
	})
}

// liveStopKey identifies the stop on display: a live one by its number, a past
// one by its place in the history. RIP would not do, as a loop stops at the same
// address again.
type liveStopKey struct {
	seq    uint64
	cursor int
}

// syncLiveSelection selects the current instruction at each stop on display, and
// drops a selection whose address a refresh took out of the window. The address
// is kept rather than the row, because rows move when the window is reloaded.
func (s *Shell) syncLiveSelection(snap app.StateSnapshot) {
	switch snap.DebugState {
	case app.DebugIdle:
		s.liveSelOK, s.liveStop = false, liveStopKey{}
	case app.DebugStopped:
		if stop := (liveStopKey{snap.StopSeq, snap.HistoryCursor}); stop != s.liveStop {
			s.liveStop = stop
			s.selectLive(snap.Debug.RIP)
			s.liveScroll = true
		} else if _, ok := s.liveSelected(snap); !ok {
			s.liveSelOK = false
		}
	}
}

func (s *Shell) selectLive(addr uint64) { s.liveSel, s.liveSelOK = addr, true }

// liveSelected returns the row of the selected instruction in the live window.
func (s *Shell) liveSelected(snap app.StateSnapshot) (int, bool) {
	if !s.liveSelOK {
		return 0, false
	}
	i := slices.IndexFunc(snap.Debug.Disasm, func(l debug.DisasmLine) bool { return l.Address == s.liveSel })
	return max(i, 0), i >= 0
}

// liveKeys moves the live selection with Up and Down while the panel itself holds
// focus. As staticKeys, it runs before the panel's scroll keys.
func (s *Shell) liveKeys(gtx layout.Context, snap app.StateSnapshot) {
	lines, pos := snap.Debug.Disasm, s.disasmList.Position
	sel, ok := s.liveSelected(snap)
	for {
		ev, more := gtx.Event(
			key.Filter{Focus: &s.mainFocus, Name: key.NameUpArrow},
			key.Filter{Focus: &s.mainFocus, Name: key.NameDownArrow},
		)
		if !more {
			return
		}
		ke, isKey := ev.(key.Event)
		if !isKey || ke.State != key.Press || len(lines) == 0 {
			continue
		}
		switch {
		case !ok:
			sel, ok = pos.First, true
		case ke.Name == key.NameUpArrow:
			sel--
		default:
			sel++
		}
		sel = max(0, min(sel, len(lines)-1))
		s.selectLive(lines[sel].Address)
		scrollToSelection(&s.disasmList, pos, sel)
		gtx.Execute(op.InvalidateCmd{})
	}
}

// scrollToSelection keeps row sel fully inside list, which was last drawn at pos.
func scrollToSelection(list *widget.List, pos layout.Position, sel int) {
	if sel <= pos.First {
		list.ScrollTo(sel)
	} else if sel >= pos.First+pos.Count-1 {
		list.ScrollTo(max(sel-pos.Count+2, 0))
	}
}

func (s *Shell) layoutOpenBinaryButton(gtx layout.Context) layout.Dimensions {
	gtx.Constraints.Min.X = 0 // as wide as its label
	return components.CompactButton(gtx, s.th, config.SectionEditor, &s.btnOpenBinary, "Open Binary…", s.th.Palette.Accent, false)
}

func (s *Shell) layoutDisasm(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	if staticDisasmShown(snap) {
		return s.layoutStaticDisasm(gtx, snap)
	}
	p := s.th.Palette
	lines := snap.Debug.Disasm
	// Why the listing of the debugged binary is not what is shown.
	outside := ""
	if outsideBinary(snap) {
		outside = "Outside " + snap.BinaryName
		if snap.BinaryUnlisted {
			outside = snap.BinaryName + " is not in the static listing"
		}
	}
	if len(lines) == 0 {
		return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			txt := "Build, debug or open a binary to view disassembly."
			if outside != "" {
				txt = outside
			}
			l := s.th.Label(config.SectionEditor, font.Normal, txt)
			l.Color = p.TextMuted
			if snap.DebugState != app.DebugIdle {
				return l.Layout(gtx)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(l.Layout),
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(s.layoutOpenBinaryButton),
			)
		})
	}

	// Ensure per-row clickable slices match line count.
	for len(s.disasmBPRows) < len(lines) {
		s.disasmRows = append(s.disasmRows, widget.Clickable{})
		s.disasmBPRows = append(s.disasmBPRows, widget.Clickable{})
		s.disasmAddrRows = append(s.disasmAddrRows, widget.Clickable{})
		s.disasmRunRows = append(s.disasmRunRows, widget.Clickable{})
		s.disasmSetPCRows = append(s.disasmSetPCRows, widget.Clickable{})
	}

	s.liveKeys(gtx, snap)
	sel, selected := s.liveSelected(snap)

	// Auto-scroll to RIP when it changes, and at every stop.
	if snap.Debug.RIP != 0 && (snap.Debug.RIP != s.lastDisasmRIP || s.liveScroll) {
		s.liveScroll = false
		s.lastDisasmRIP = snap.Debug.RIP
		for i, dl := range lines {
			if dl.Address == snap.Debug.RIP {
				s.disasmList.ScrollTo(max(0, i-3))
				break
			}
		}
	}

	flavor, _ := flavorLabel("", snap.DisasmFlavor)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionEditor, font.Normal, fmt.Sprintf("%d insns", len(lines)))
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if outside == "" {
							return flexSpacer(gtx)
						}
						l := s.th.Label(config.SectionEditor, font.Bold, outside)
						l.MaxLines = 1
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, l.Layout)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionEditor, &s.btnDisasmSyntax, "Flavor: "+flavor, p.Accent, false)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.List(s.th.Material, &s.disasmList).Layout(gtx, len(lines), func(gtx layout.Context, i int) layout.Dimensions {
				dl := lines[i]
				isRIP := dl.Address == snap.Debug.RIP

				bg, addrColor, sideColor := p.PanelBg, p.LineNum, p.TextMuted
				if snap.ZebraRows && i%2 == 1 {
					bg = p.HeaderBg
				}
				marker, weight := " ", font.Normal
				if selected && i == sel {
					// As in the static listing: LineNum and TextMuted are not contrast-checked here.
					bg, addrColor, sideColor = config.ThinTint(p.ActiveLineBg, p.PanelBg), p.Text, p.Text
					marker, weight = "›", font.Bold
				}
				if isRIP {
					bg, addrColor, sideColor = config.ThinTint(p.ActiveRIPBg, p.PanelBg), p.Text, p.Text
					weight = font.Bold
				}

				row := func(gtx layout.Context) layout.Dimensions {
					return layout.Background{}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							return fillMinRect(gtx, bg)
						},
						func(gtx layout.Context) layout.Dimensions {
							gtx = fullWidth(gtx)
							return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									// BP gutter toggle
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										btn := &s.disasmBPRows[i]
										return s.breakpointCell(gtx, btn, snap.DisasmBreakpoints[dl.Address], selected && i == sel || btn.Hovered())
									}),
									// Selection marker
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Dp(unit.Dp(14))
										l := s.th.Label(config.SectionEditor, font.Bold, marker)
										l.Color = p.Text
										return l.Layout(gtx)
									}),
									// RIP marker
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return s.rowMark(gtx, isRIP, p.Warning, "Current instruction")
									}),
									// Clickable hex address
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return s.disasmAddrRows[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											l := s.th.Label(config.SectionEditor, font.Normal, fmt.Sprintf("0x%x  ", dl.Address))
											l.Color = addrColor
											return l.Layout(gtx)
										})
									}),
									// Instruction text. It shares the row with the opcodes and is cut,
									// not wrapped: a library's long addresses leave it little room.
									layout.Flexed(0.65, func(gtx layout.Context) layout.Dimensions {
										l := s.th.Label(config.SectionEditor, weight, dl.Text)
										l.MaxLines = 1
										if !insnColored(nil, isRIP) {
											return l.Layout(gtx)
										}
										return layoutTokens(gtx, &s.th.Palette, l, s.insnTokens(dl.Text))
									}),
									// Opcodes (subtle)
									layout.Flexed(0.35, func(gtx layout.Context) layout.Dimensions {
										l := s.th.Label(config.SectionEditor, font.Normal, dl.Opcodes+" ")
										l.Color = sideColor
										l.MaxLines = 1
										return l.Layout(gtx)
									}),
									// Set PC and Run-to-address buttons when paused
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if snap.DebugState != app.DebugStopped {
											return layout.Dimensions{}
										}
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												return s.disasmSetPCRows[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
														// Not "↦": the built-in font has no such glyph.
														l := s.th.Label(config.SectionEditor, font.Bold, "|→")
														l.Color = p.Warning
														return l.Layout(gtx)
													})
												})
											}),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												return s.disasmRunRows[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													l := s.th.Label(config.SectionEditor, font.Bold, "→")
													l.Color = p.Accent
													return l.Layout(gtx)
												})
											}),
										)
									}),
								)
							})
						},
					)
				}
				dims := s.disasmRows[i].Layout(gtx, row)
				if gtx.Focused(&s.disasmRows[i]) {
					strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), p.FocusRing)
				}
				return dims
			})
		}),
	)
}
