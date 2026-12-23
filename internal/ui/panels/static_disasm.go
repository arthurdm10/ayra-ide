package panels

import (
	"fmt"
	"image/color"
	"strings"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// staticRow holds the widgets of one visible instruction of the static
// listing. Rows share a fixed pool, so their number does not grow with the file.
type staticRow struct {
	index  int              // instruction this slot belongs to; -1 = free
	click  widget.Clickable // select
	follow widget.Clickable // go to Target or Ref
}

// staticRowPool must exceed the rows any window can show at once.
const staticRowPool = 512

// staticRowFor returns the slot of instruction i, reset when it changes owner
// so that nothing left of the previous row is taken for a click on this one.
func (s *Shell) staticRowFor(i int) *staticRow {
	if s.staticRows == nil {
		s.staticRows = make([]staticRow, staticRowPool)
		for j := range s.staticRows {
			s.staticRows[j].index = -1
		}
	}
	r := &s.staticRows[i%staticRowPool]
	if r.index != i {
		*r = staticRow{index: i}
	}
	return r
}

// staticDisasmShown reports whether the Disasm tab shows the static listing
// rather than the live window of a debug session.
func staticDisasmShown(snap app.StateSnapshot) bool {
	a := &snap.Analysis
	return snap.DebugState == app.DebugIdle && (a.Listing != nil || a.Err != "" || a.Busy)
}

// syncStaticListing keeps the selection on its address when the same file is
// listed again (new syntax or build), and starts over for another file.
func (s *Shell) syncStaticListing(a app.Analysis) {
	file := a.Name
	if a.Opened {
		file = a.Path // a build's path is a new private copy every time
	}
	if a.Listing == nil || a.Listing == s.staticListing && file == s.staticFile {
		return
	}
	sel := -1
	if file != s.staticFile {
		s.staticList.ScrollTo(0)
	} else if old := s.staticListing; old != nil && s.staticSel >= 0 && s.staticSel < len(old.Insns) {
		in := old.Insns[s.staticSel]
		if i, ok := a.Listing.Find(in.Addr, in.Section); ok {
			sel = i
		}
	}
	s.staticListing, s.staticFile, s.staticSel = a.Listing, file, sel
	s.staticShownRows = s.staticShownRows[:0]
}

// layoutStaticDisasm draws the listing of the analyzed binary: a header, the
// load state, and the virtualized instructions.
func (s *Shell) layoutStaticDisasm(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	a := snap.Analysis
	s.staticList.Axis = layout.Vertical
	s.syncStaticListing(a)

	// Clicks are read before the list moves a slot to another row.
	for _, i := range s.staticShownRows {
		if r := s.staticRowFor(i); r.click.Clicked(gtx) {
			s.staticSel = i
		}
	}
	s.staticShownRows = s.staticShownRows[:0]

	var insns []toolchain.Insn
	info := ""
	if d := a.Listing; d != nil {
		insns = d.Insns
		info = fmt.Sprintf("%d instructions", len(insns))
		if d.Truncated {
			info += " · partial"
		}
	}

	message := func(txt string, danger bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if txt == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionEditor, font.Normal, txt)
				l.Color = p.TextMuted
				if danger {
					l.Color = p.Danger
				}
				return l.Layout(gtx)
			})
		})
	}
	loading := ""
	if a.Busy {
		loading = "Loading…"
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutStaticHeader(gtx, a, info)
		}),
		message(loading, false),
		message(a.Err, true),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.List(s.th.Material, &s.staticList).Layout(gtx, len(insns), func(gtx layout.Context, i int) layout.Dimensions {
				return s.layoutStaticRow(gtx, snap.ZebraRows, i, &insns[i])
			})
		}),
	)
}

func (s *Shell) layoutStaticHeader(gtx layout.Context, a app.Analysis, info string) layout.Dimensions {
	p := s.th.Palette
	text := func(weight font.Weight, txt string, muted bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionEditor, weight, txt)
			l.MaxLines = 1
			if muted {
				l.Color = p.TextMuted
			}
			return l.Layout(gtx)
		}
	}
	return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(text(font.Bold, a.Name, false)),
					layout.Rigid(text(font.Normal, info, true)),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if a.Listing == nil {
					return layout.Dimensions{}
				}
				label := "Flavor: AT&T"
				if a.Listing.Syntax == "intel" {
					label = "Flavor: Intel"
				}
				return components.CompactButton(gtx, s.th, config.SectionEditor, &s.btnDisasmSyntax, label, p.Accent, false)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !a.Opened {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.CompactIconButton(gtx, s.th, config.SectionEditor, &s.btnCloseBinary, components.IconClose, p.TextMuted, false)
				})
			}),
		)
	})
}

// layoutStaticRow draws instruction i, under its label when it has one, as one
// list item so that list indexes stay instruction indexes.
func (s *Shell) layoutStaticRow(gtx layout.Context, zebra bool, i int, in *toolchain.Insn) layout.Dimensions {
	p := s.th.Palette
	s.staticShownRows = append(s.staticShownRows, i)
	r := s.staticRowFor(i)

	selected := i == s.staticSel
	bg, addrColor, sideColor := p.PanelBg, p.LineNum, p.TextMuted
	if zebra && i%2 == 1 {
		bg = p.HeaderBg
	}
	marker, weight := " ", font.Normal
	if selected {
		// Only Text is contrast-checked on ActiveLineBg for every theme.
		bg, addrColor, sideColor = p.ActiveLineBg, p.Text, p.Text
		marker, weight = "›", font.Bold
	}
	symbol := ""
	// A direct branch already names its symbol in the instruction.
	if in.Symbol != "" && !strings.Contains(in.Text, in.Symbol+">") {
		symbol = "<" + in.Symbol + ">"
	}

	cell := func(weight font.Weight, txt string, fg color.NRGBA) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionEditor, weight, txt)
			l.Color = fg
			l.MaxLines = 1
			return l.Layout(gtx)
		}
	}

	dims := r.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx = fullWidth(gtx)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if in.Label == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(4), Left: unit.Dp(6)}.Layout(gtx, cell(font.Bold, in.Label+":", p.Text))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, bg) },
					func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.X = gtx.Dp(unit.Dp(14))
									return cell(font.Bold, marker, p.Text)(gtx)
								}),
								layout.Rigid(cell(font.Normal, fmt.Sprintf("0x%-10x ", in.Addr), addrColor)),
								// Shares, so long opcodes cannot push the instruction out.
								layout.Flexed(0.5, cell(weight, in.Text, p.Text)),
								layout.Flexed(0.2, cell(font.Normal, symbol, sideColor)),
								layout.Flexed(0.3, cell(font.Normal, in.Opcodes, sideColor)),
							)
						})
					},
				)
			}),
		)
	})
	if gtx.Focused(&r.click) {
		strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), p.FocusRing)
	}
	return dims
}
