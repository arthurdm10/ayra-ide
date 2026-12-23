package panels

import (
	"fmt"
	"image"
	"image/color"
	"slices"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/layout"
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
	}
	if len(lines) == 0 {
		return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			txt := "Build, debug or open a binary to view disassembly."
			if outside != "" {
				txt = outside
			}
			l := s.th.Label(config.SectionEditor, font.Normal, txt)
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}

	// Ensure per-row clickable slices match line count.
	for len(s.disasmBPRows) < len(lines) {
		s.disasmBPRows = append(s.disasmBPRows, widget.Clickable{})
		s.disasmAddrRows = append(s.disasmAddrRows, widget.Clickable{})
		s.disasmRunRows = append(s.disasmRunRows, widget.Clickable{})
		s.disasmSetPCRows = append(s.disasmSetPCRows, widget.Clickable{})
	}

	// Auto-scroll to RIP when it changes.
	if snap.Debug.RIP != 0 && snap.Debug.RIP != s.lastDisasmRIP {
		s.lastDisasmRIP = snap.Debug.RIP
		for i, dl := range lines {
			if dl.Address == snap.Debug.RIP {
				s.disasmList.ScrollTo(max(0, i-3))
				break
			}
		}
	}

	flavorLabel := "AT&T"
	if snap.DisasmFlavor == "intel" {
		flavorLabel = "Intel"
	}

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
						return components.CompactButton(gtx, s.th, config.SectionEditor, &s.btnDisasmSyntax, "Flavor: "+flavorLabel, p.Accent, false)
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
				hasBP := slices.Contains(snap.Debug.BreakpointAddrs, dl.Address)
				isRIP := dl.Address == snap.Debug.RIP

				bg := p.PanelBg
				if snap.ZebraRows && i%2 == 1 {
					bg = p.HeaderBg
				}
				if isRIP {
					bg = p.ActiveRIPBg
				}

				weight := font.Normal
				if isRIP {
					weight = font.Bold
				}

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
									mark := " "
									fg := p.TextMuted
									if hasBP {
										mark = "●"
										fg = p.BreakpointDot
									}
									return s.disasmBPRows[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Dp(unit.Dp(14))
										l := s.th.Label(config.SectionEditor, font.Bold, mark)
										l.Color = fg
										return l.Layout(gtx)
									})
								}),
								// RIP marker
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return s.rowMark(gtx, isRIP, p.Warning, "Current instruction")
								}),
								// Clickable hex address
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return s.disasmAddrRows[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										l := s.th.Label(config.SectionEditor, font.Normal, fmt.Sprintf("0x%x  ", dl.Address))
										l.Color = p.LineNum
										return l.Layout(gtx)
									})
								}),
								// Instruction text. It shares the row with the opcodes and is cut,
								// not wrapped: a library's long addresses leave it little room.
								layout.Flexed(0.65, func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(config.SectionEditor, weight, dl.Text)
									l.Color = p.Text
									l.MaxLines = 1
									return l.Layout(gtx)
								}),
								// Opcodes (subtle)
								layout.Flexed(0.35, func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(config.SectionEditor, font.Normal, dl.Opcodes+" ")
									l.Color = p.TextMuted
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
			})
		}),
	)
}
