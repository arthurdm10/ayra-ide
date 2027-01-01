// Package components provides reusable, accessible Gio UI primitives styled
// exclusively from ResolvedTheme (flat buttons with focus rings, vector icons,
// status pills, hairline dividers, panel headers, single-line text inputs,
// dropdown lists, context menus, draggable split panes, and scrollable multi-tab
// bars).
package components

import (
	"image"
	"image/color"
	"math"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

const hoverContrastDelta uint8 = 14

// FillRect paints a solid rectangle filling gtx.Constraints.Max.
func FillRect(gtx layout.Context, c color.NRGBA) {
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// HDivider draws a 1dp horizontal hairline divider constrained by gtx.Constraints.
func HDivider(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	h := max(gtx.Dp(unit.Dp(1)), 1)
	sz := gtx.Constraints.Constrain(image.Pt(gtx.Constraints.Max.X, h))
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

// VDivider draws a 1dp vertical hairline divider constrained by gtx.Constraints.
func VDivider(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	w := max(gtx.Dp(unit.Dp(1)), 1)
	sz := gtx.Constraints.Constrain(image.Pt(w, gtx.Constraints.Max.Y))
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

// Flow lays children out left to right and starts a new line when the next one
// does not fit, so a row of buttons stays whole in a narrow panel; a Flex would
// squeeze its last children instead. gap separates both children and lines, and
// children are centered vertically in their line. A child without width takes no
// gap. The lines start at the left of any minimum width.
func Flow(gtx layout.Context, gap unit.Dp, children ...layout.Widget) layout.Dimensions {
	gapPx := gtx.Dp(gap)
	outer := gtx.Constraints
	gtx.Constraints.Min = image.Point{}
	maxW := outer.Max.X

	type item struct {
		call op.CallOp
		size image.Point
	}
	line := make([]item, 0, len(children))
	var size image.Point
	lineW, lineH := 0, 0
	flush := func() {
		if len(line) == 0 {
			return
		}
		if size.Y > 0 {
			size.Y += gapPx
		}
		x := 0
		for _, it := range line {
			off := op.Offset(image.Pt(x, size.Y+(lineH-it.size.Y)/2)).Push(gtx.Ops)
			it.call.Add(gtx.Ops)
			off.Pop()
			x += it.size.X + gapPx
		}
		size.X = max(size.X, lineW)
		size.Y += lineH
		line, lineW, lineH = line[:0], 0, 0
	}
	for _, child := range children {
		m := op.Record(gtx.Ops)
		sz := child(gtx).Size
		call := m.Stop()
		if sz.X == 0 {
			continue
		}
		if len(line) > 0 && lineW+gapPx+sz.X > maxW {
			flush()
		}
		if len(line) > 0 {
			lineW += gapPx
		}
		line = append(line, item{call, sz})
		lineW += sz.X
		lineH = max(lineH, sz.Y)
	}
	flush()
	return layout.Dimensions{Size: outer.Constrain(size)}
}

// CompactButton renders a flat, rounded IDE button styled from th and sec's
// typography. Filled buttons use accent as the background with Palette.Bg text;
// outlined buttons use Palette.HeaderBg with accent text. Hovering shifts
// background lightness according to Palette.Dark so hover feedback stays
// legible on both dark and light themes, and keyboard focus draws a ring using
// Palette.FocusRing at th.FocusRingWidth fully inside the button bounds.
func CompactButton(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	sec config.FontSection,
	btn *widget.Clickable,
	label string,
	accent color.NRGBA,
	filled bool,
) layout.Dimensions {
	return compactButtonFrame(gtx, th, btn, accent, filled, func(gtx layout.Context, fg color.NRGBA) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(9), Right: unit.Dp(9)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := th.Label(sec, font.SemiBold, label)
			l.Color = fg
			l.MaxLines = 1
			return l.Layout(gtx)
		})
	})
}

// NavItem renders one entry of a vertical tab column, as wide as the column.
// The selected entry is filled and bold, and reported to accessibility tools.
func NavItem(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, btn *widget.Clickable, label string, selected bool) layout.Dimensions {
	accent, weight := th.Palette.Text, font.Normal
	if selected {
		accent, weight = th.Palette.Accent, font.Bold
	}
	return compactButtonFrame(gtx, th, btn, accent, selected, func(gtx layout.Context, fg color.NRGBA) layout.Dimensions {
		semantic.SelectedOp(selected).Add(gtx.Ops)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(9), Right: unit.Dp(9)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := th.Label(sec, weight, label)
			l.Color = fg
			l.MaxLines = 1
			return l.Layout(gtx)
		})
	})
}

// CompactIconButton renders a flat icon-only button matching the vertical
// height and chrome of CompactButton for the same font section. name is what
// assistive tools read, since the button shows no text.
func CompactIconButton(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	sec config.FontSection,
	btn *widget.Clickable,
	id IconID,
	name string,
	accent color.NRGBA,
	filled bool,
) layout.Dimensions {
	sz := sectionIconSize(th, sec)
	return compactButtonFrame(gtx, th, btn, accent, filled, func(gtx layout.Context, fg color.NRGBA) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return Mark(gtx, id, sz, fg, name)
		})
	})
}

// CompactButtonWithIcon renders a CompactButton with a leading vector icon.
func CompactButtonWithIcon(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	sec config.FontSection,
	btn *widget.Clickable,
	id IconID,
	label string,
	accent color.NRGBA,
	filled bool,
) layout.Dimensions {
	iconSz := th.Section(sec).Size * 1.15
	return compactButtonFrame(gtx, th, btn, accent, filled, func(gtx layout.Context, fg color.NRGBA) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(9), Right: unit.Dp(9)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return DrawIcon(gtx, id, iconSz, fg)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := th.Label(sec, font.SemiBold, label)
					l.Color = fg
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
			)
		})
	})
}

// CompactMenuButton renders a CompactButton with a trailing chevron icon for
// opening a popup menu without using non-builtin Unicode runes.
func CompactMenuButton(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	sec config.FontSection,
	btn *widget.Clickable,
	label string,
	accent color.NRGBA,
	filled bool,
) layout.Dimensions {
	iconSz := sectionIconSize(th, sec)
	return compactButtonFrame(gtx, th, btn, accent, filled, func(gtx layout.Context, fg color.NRGBA) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := th.Label(sec, font.SemiBold, label)
					l.Color = fg
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return DrawIcon(gtx, IconTreeExpanded, iconSz, fg)
				}),
			)
		})
	})
}

// ColumnToggle draws a table column's heading followed by an eye icon, open while
// the column is shown. A narrow column cuts or drops the label, never the icon.
func ColumnToggle(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, btn *widget.Clickable, label string, shown bool) layout.Dimensions {
	p := th.Palette
	size := th.Section(sec).Size
	id, col, action := IconShown, p.Text, "Hide "
	if !shown {
		id, col, action = IconHidden, p.TextMuted, "Show "
	}
	if btn.Hovered() {
		col = p.Accent
	}
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		dims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gap := gtx.Dp(unit.Dp(4))
				gtx.Constraints.Max.X -= gtx.Sp(size) + gap
				if gtx.Constraints.Max.X <= 0 {
					return layout.Dimensions{}
				}
				l := th.Label(sec, font.Bold, label)
				l.Color = col
				l.MaxLines = 1
				dims := l.Layout(gtx)
				dims.Size.X += gap
				return dims
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return Mark(gtx, id, size, col, action+label+" column")
			}),
		)
		if gtx.Focused(btn) {
			strokeInsetRoundedBox(gtx.Ops, dims.Size, gtx.Dp(unit.Dp(3)), max(gtx.Dp(th.FocusRingWidth), 1), p.FocusRing)
		}
		return dims
	})
}

// buttonColors are the colors a compact button is painted with. band is zero
// except on a focused filled button, whose ring would not stand out from the
// fill: a band in the window background separates the two.
type buttonColors struct{ bg, fg, border, band color.NRGBA }

func compactButtonColors(p config.Palette, accent color.NRGBA, filled, hovered, focused bool) buttonColors {
	c := buttonColors{bg: p.HeaderBg, fg: accent, border: p.Border}
	if filled {
		c = buttonColors{bg: accent, fg: p.Bg, border: accent}
	}
	if hovered {
		c.bg = adjustHover(c.bg, p.Dark, hoverContrastDelta)
		if !filled {
			c.border = accent
		}
	}
	if focused {
		c.border = p.FocusRing
		if filled {
			c.band = p.Bg
		}
	}
	return c
}

func compactButtonFrame(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	btn *widget.Clickable,
	accent color.NRGBA,
	filled bool,
	content func(gtx layout.Context, fg color.NRGBA) layout.Dimensions,
) layout.Dimensions {
	p := th.Palette
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		c := compactButtonColors(p, accent, filled, btn.Hovered(), gtx.Focused(btn))
		strokePx := max(gtx.Dp(unit.Dp(1)), 1)
		if gtx.Focused(btn) {
			strokePx = max(gtx.Dp(th.FocusRingWidth), 1)
		}

		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Min
				r := gtx.Dp(unit.Dp(6))
				fillRoundedBox(gtx.Ops, sz, r, c.bg)
				strokeInsetRoundedBox(gtx.Ops, sz, r, strokePx, c.border)
				if c.band.A != 0 {
					in := image.Pt(strokePx, strokePx)
					off := op.Offset(in).Push(gtx.Ops)
					strokeInsetRoundedBox(gtx.Ops, sz.Sub(in.Mul(2)), r-strokePx, max(gtx.Dp(unit.Dp(2)), 1), c.band)
					off.Pop()
				}
				return layout.Dimensions{Size: sz}
			},
			func(gtx layout.Context) layout.Dimensions {
				return content(gtx, c.fg)
			},
		)
	})
}

// Checkbox draws a box with a check mark while checked, and label beside it.
func Checkbox(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, btn *widget.Clickable, label string, checked bool) layout.Dimensions {
	p := th.Palette
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.CheckBox.Add(gtx.Ops)
		semantic.SelectedOp(checked).Add(gtx.Ops)
		dims := layout.UniformInset(unit.Dp(3)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					size := th.Section(sec).Size
					side := gtx.Sp(size) + gtx.Dp(unit.Dp(2))
					box, r := image.Pt(side, side), gtx.Dp(unit.Dp(3))
					if !checked {
						border := p.TextMuted
						if btn.Hovered() {
							border = p.Accent
						}
						strokeInsetRoundedBox(gtx.Ops, box, r, max(gtx.Dp(unit.Dp(1)), 1), border)
						return layout.Dimensions{Size: box}
					}
					fillRoundedBox(gtx.Ops, box, r, p.Accent)
					defer op.Offset(image.Pt(gtx.Dp(unit.Dp(1)), gtx.Dp(unit.Dp(1)))).Push(gtx.Ops).Pop()
					DrawIcon(gtx, IconCheck, size, p.Bg)
					return layout.Dimensions{Size: box}
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := th.Label(sec, font.Medium, label)
					l.Color = p.Text
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
			)
		})
		if gtx.Focused(btn) {
			strokeInsetRoundedBox(gtx.Ops, dims.Size, gtx.Dp(unit.Dp(4)), max(gtx.Dp(th.FocusRingWidth), 1), p.FocusRing)
		}
		return dims
	})
}

// Pill renders a compact rounded capsule badge for status tags and RFLAGS indicators
// using sec's bold font metrics and the supplied background and foreground colors.
func Pill(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, txt string, bg, fg color.NRGBA) layout.Dimensions {
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			fillRoundedBox(gtx.Ops, sz, sz.Y/2, bg)
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(7), Right: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(sec, font.Bold, txt)
				l.Color = fg
				l.MaxLines = 1
				return l.Layout(gtx)
			})
		},
	)
}

// PillWithDot renders a bordered capsule badge with a leading circular dot
// tinted dotColor, used for the execution status indicator.
func PillWithDot(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, txt string, bg, border, fg, dotColor color.NRGBA) layout.Dimensions {
	dotSz := th.Section(sec).Size * 0.65
	strokePx := max(gtx.Dp(unit.Dp(1)), 1)
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			r := sz.Y / 2
			fillRoundedBox(gtx.Ops, sz, r, bg)
			strokeInsetRoundedBox(gtx.Ops, sz, r, strokePx, border)
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(9), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return DrawIcon(gtx, IconDirtyDot, dotSz, dotColor)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(sec, font.SemiBold, txt)
						l.Color = fg
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
				)
			})
		},
	)
}

// Card renders a rounded 6dp surface container with a 1dp hairline border.
func Card(gtx layout.Context, th *uitheme.ResolvedTheme, bg, border color.NRGBA, content layout.Widget) layout.Dimensions {
	strokePx := max(gtx.Dp(unit.Dp(1)), 1)
	r := gtx.Dp(unit.Dp(6))
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			fillRoundedBox(gtx.Ops, sz, r, bg)
			strokeInsetRoundedBox(gtx.Ops, sz, r, strokePx, border)
			return layout.Dimensions{Size: sz}
		},
		content,
	)
}

// StripTab renders a compact borderless tab chip for inspector and console tab
// bars with a 2dp Accent bottom bar when active.
func StripTab(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, btn *widget.Clickable, label string, active bool) layout.Dimensions {
	p := th.Palette
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.SelectedOp(active).Add(gtx.Ops)
		hovered := btn.Hovered()
		focused := gtx.Focused(btn)
		fg := p.TextMuted
		weight := font.Medium
		if active {
			fg = p.Accent
			weight = font.Bold
		} else if hovered {
			fg = p.Text
		}
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Min
				if hovered && !active {
					fillRoundedBox(gtx.Ops, sz, gtx.Dp(unit.Dp(4)), adjustHover(p.HeaderBg, p.Dark, hoverContrastDelta))
				}
				if active && sz.X > 0 && sz.Y > 0 {
					barH := min(max(gtx.Dp(unit.Dp(2)), 2), sz.Y)
					defer clip.Rect(image.Rect(0, sz.Y-barH, sz.X, sz.Y)).Push(gtx.Ops).Pop()
					paint.ColorOp{Color: p.Accent}.Add(gtx.Ops)
					paint.PaintOp{}.Add(gtx.Ops)
				}
				if focused {
					strokeInsetRoundedBox(gtx.Ops, sz, gtx.Dp(unit.Dp(3)), max(gtx.Dp(th.FocusRingWidth), 1), p.FocusRing)
				}
				return layout.Dimensions{Size: sz}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := th.Label(sec, weight, label)
					l.Color = fg
					l.MaxLines = 1
					return l.Layout(gtx)
				})
			},
		)
	})
}

// FilterChip renders a compact capsule filter button: filled Accent when active,
// soft borderless surface when inactive.
func FilterChip(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, btn *widget.Clickable, label string, active bool) layout.Dimensions {
	p := th.Palette
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.SelectedOp(active).Add(gtx.Ops)
		hovered := btn.Hovered()
		focused := gtx.Focused(btn)
		bg, fg, weight := p.PanelBg, p.TextMuted, font.Medium
		if active {
			bg, fg, weight = p.Accent, p.Bg, font.SemiBold
		}
		if hovered {
			bg = adjustHover(bg, p.Dark, hoverContrastDelta)
			if !active {
				fg = p.Text
			}
		}
		strokePx := max(gtx.Dp(th.FocusRingWidth), 1)
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Min
				r := sz.Y / 2
				fillRoundedBox(gtx.Ops, sz, r, bg)
				if focused {
					strokeInsetRoundedBox(gtx.Ops, sz, r, strokePx, p.FocusRing)
					if active {
						in := image.Pt(strokePx, strokePx)
						off := op.Offset(in).Push(gtx.Ops)
						strokeInsetRoundedBox(gtx.Ops, sz.Sub(in.Mul(2)), max(r-strokePx, 0), max(gtx.Dp(unit.Dp(1)), 1), p.Bg)
						off.Pop()
					}
				}
				return layout.Dimensions{Size: sz}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := th.Label(sec, weight, label)
					l.Color = fg
					l.MaxLines = 1
					return l.Layout(gtx)
				})
			},
		)
	})
}

// SegmentedGroup wraps borderless SegmentedItem controls inside a rounded track.
func SegmentedGroup(gtx layout.Context, th *uitheme.ResolvedTheme, children ...layout.Widget) layout.Dimensions {
	p := th.Palette
	strokePx := max(gtx.Dp(unit.Dp(1)), 1)
	r := gtx.Dp(unit.Dp(6))
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			fillRoundedBox(gtx.Ops, sz, r, p.Bg)
			strokeInsetRoundedBox(gtx.Ops, sz, r, strokePx, p.Border)
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				var buf [12]layout.FlexChild
				var items []layout.FlexChild
				need := max(len(children)*2-1, 0)
				if need <= len(buf) {
					items = buf[:0]
				} else {
					items = make([]layout.FlexChild, 0, need)
				}
				for i, child := range children {
					if i > 0 {
						items = append(items, layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout))
					}
					items = append(items, layout.Rigid(child))
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, items...)
			})
		},
	)
}

// SegmentedItem renders a single segment inside a SegmentedGroup.
func SegmentedItem(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, btn *widget.Clickable, label string, active, enabled bool) layout.Dimensions {
	p := th.Palette
	if !enabled {
		gtx = gtx.Disabled()
	}
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.SelectedOp(active).Add(gtx.Ops)
		hovered := enabled && btn.Hovered()
		focused := enabled && gtx.Focused(btn)
		bg, fg, weight := color.NRGBA{}, p.TextMuted, font.Medium
		if active {
			bg, fg, weight = p.Accent, p.Bg, font.Bold
		} else if hovered {
			bg = adjustHover(p.HeaderBg, p.Dark, hoverContrastDelta)
			fg = p.Text
		}
		if !enabled && !active {
			fg.A = 115
		}
		strokePx := max(gtx.Dp(th.FocusRingWidth), 1)
		r := gtx.Dp(unit.Dp(4))
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Min
				if bg.A != 0 {
					fillRoundedBox(gtx.Ops, sz, r, bg)
				}
				if focused {
					strokeInsetRoundedBox(gtx.Ops, sz, r, strokePx, p.FocusRing)
					if active {
						in := image.Pt(strokePx, strokePx)
						off := op.Offset(in).Push(gtx.Ops)
						strokeInsetRoundedBox(gtx.Ops, sz.Sub(in.Mul(2)), max(r-strokePx, 0), max(gtx.Dp(unit.Dp(1)), 1), p.Bg)
						off.Pop()
					}
				}
				return layout.Dimensions{Size: sz}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := th.Label(sec, weight, label)
					l.Color = fg
					l.MaxLines = 1
					return l.Layout(gtx)
				})
			},
		)
	})
}

// RailButton renders a vertical 44dp activity-rail button with a centered icon,
// compact label, optional top-right badge, and a 2dp Accent left bar when active.
func RailButton(gtx layout.Context, th *uitheme.ResolvedTheme, btn *widget.Clickable, id IconID, label, badge string, active bool) layout.Dimensions {
	p := th.Palette
	minW := gtx.Dp(unit.Dp(40))
	minH := gtx.Dp(unit.Dp(42))
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.SelectedOp(active).Add(gtx.Ops)
		hovered := btn.Hovered()
		focused := gtx.Focused(btn)
		fg := p.TextMuted
		bg := color.NRGBA{}
		weight := font.Medium
		if active {
			fg = p.Accent
			bg = p.HeaderBg
			weight = font.SemiBold
		} else if hovered {
			fg = p.Text
			bg = adjustHover(p.Bg, p.Dark, hoverContrastDelta)
		}
		if gtx.Constraints.Min.X < minW {
			gtx.Constraints.Min.X = min(minW, gtx.Constraints.Max.X)
		}
		if gtx.Constraints.Min.Y < minH {
			gtx.Constraints.Min.Y = min(minH, gtx.Constraints.Max.Y)
		}
		baseSz := th.Section(config.SectionWorkspace).Size
		iconSz := baseSz * 1.45
		labelSz := max(baseSz*0.78, 9)
		badgeSz := max(baseSz*0.68, 8)
		return layout.Stack{Alignment: layout.Center}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Min
				r := gtx.Dp(unit.Dp(6))
				if bg.A != 0 {
					fillRoundedBox(gtx.Ops, sz, r, bg)
				}
				if active && sz.Y > 0 {
					barW := max(gtx.Dp(unit.Dp(2)), 2)
					barPad := min(gtx.Dp(unit.Dp(6)), sz.Y/4)
					defer clip.Rect(image.Rect(0, barPad, barW, sz.Y-barPad)).Push(gtx.Ops).Pop()
					paint.ColorOp{Color: p.Accent}.Add(gtx.Ops)
					paint.PaintOp{}.Add(gtx.Ops)
				}
				if focused {
					strokeInsetRoundedBox(gtx.Ops, sz, r, max(gtx.Dp(th.FocusRingWidth), 1), p.FocusRing)
				}
				return layout.Dimensions{Size: sz}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(4), Left: unit.Dp(3), Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return DrawIcon(gtx, id, iconSz, fg)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, weight, label)
							l.TextSize = labelSz
							l.LineHeight = labelSz * 1.15
							l.Color = fg
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
					)
				})
			}),
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				if badge == "" {
					return layout.Dimensions{}
				}
				return layout.NE.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Background{}.Layout(gtx,
							func(gtx layout.Context) layout.Dimensions {
								sz := gtx.Constraints.Min
								fillRoundedBox(gtx.Ops, sz, sz.Y/2, p.Accent)
								return layout.Dimensions{Size: sz}
							},
							func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									l := th.Label(config.SectionWorkspace, font.Bold, badge)
									l.TextSize = badgeSz
									l.LineHeight = badgeSz * 1.1
									l.Color = p.Bg
									l.MaxLines = 1
									return l.Layout(gtx)
								})
							},
						)
					})
				})
			}),
		)
	})
}

// IconPill renders a compact rounded badge containing a single vector icon
// sized to sec's text size.
func IconPill(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, id IconID, bg, fg color.NRGBA) layout.Dimensions {
	iconSz := th.Section(sec).Size
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			r := gtx.Dp(unit.Dp(4))
			fillRoundedBox(gtx.Ops, sz, r, bg)
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return DrawIcon(gtx, id, iconSz, fg)
			})
		},
	)
}

// PanelHeader renders a full-width panel header bar styled with Palette.HeaderBg
// and sec's typography, pinning title to the left and an optional muted subtitle
// to the right.
func PanelHeader(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, title, subtitle string) layout.Dimensions {
	p := th.Palette
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
			paint.ColorOp{Color: p.HeaderBg}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return panelHeaderContent(gtx, th, sec, title, subtitle)
		},
	)
}

func panelHeaderContent(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, title, subtitle string) layout.Dimensions {
	p := th.Palette
	if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < math.MaxInt/2 {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
	}
	return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := th.Label(sec, font.Bold, title)
				l.Color = p.Text
				return l.Layout(gtx)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if subtitle == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := th.Label(sec, font.Normal, subtitle)
					l.Color = p.TextMuted
					return l.Layout(gtx)
				})
			}),
		)
	})
}

// TextField renders a compact bordered single-line text input styled from th
// and sec's typography. It enforces ed.SingleLine = true and draws an inset
// focus ring using Palette.FocusRing at th.FocusRingWidth when ed is focused.
func TextField(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, ed *widget.Editor, hint string) layout.Dimensions {
	ed.SingleLine = true
	p := th.Palette
	st := th.Section(sec)
	border := p.Border
	strokePx := max(gtx.Dp(unit.Dp(1)), 1)
	if gtx.Focused(ed) {
		border = p.FocusRing
		strokePx = max(gtx.Dp(th.FocusRingWidth), 1)
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			r := gtx.Dp(unit.Dp(4))
			fillRoundedBox(gtx.Ops, sz, r, p.EditorBg)
			strokeInsetRoundedBox(gtx.Ops, sz, r, strokePx, border)
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				m := material.Editor(th.Material, ed, hint)
				m.Font = st.Font
				m.TextSize = st.Size
				m.LineHeight = st.LineHeight
				m.Color = p.Text
				m.HintColor = p.TextMuted
				m.SelectionColor = p.SelectionBg
				dims := m.Layout(gtx)
				if th.ReduceMotion && gtx.Focused(ed) && !ed.ReadOnly {
					paintSteadyCaret(gtx, ed, gtx.Sp(st.Size), p.Text, dims.Size)
				}
				return dims
			})
		},
	)
}

// SteadyCaretRect returns the rectangle a steady caret covers for a caret
// baseline position pos, text height textPx and half stroke width halfWidthPx,
// all in pixels. Gio's own caret spans roughly the text height above and 0.3
// of it below the baseline, so this rectangle hides the blinking one beneath it
// and is slightly taller.
func SteadyCaretRect(pos f32.Point, textPx, halfWidthPx int) image.Rectangle {
	x, y := int(math.Round(float64(pos.X))), int(math.Round(float64(pos.Y)))
	return image.Rect(x-halfWidthPx, y-textPx, x+halfWidthPx, y+int(math.Ceil(0.3*float64(textPx))))
}

// paintSteadyCaret draws a non-blinking caret over ed's blinking one. Gio's
// widget.Editor has no switch to stop blinking, so accessibility.reduce_motion
// paints this on top: the blinking caret still shows through when it is on.
func paintSteadyCaret(gtx layout.Context, ed *widget.Editor, textPx int, c color.NRGBA, viewSize image.Point) {
	r := SteadyCaretRect(ed.CaretCoords(), textPx, max(gtx.Dp(unit.Dp(1)), 1)).Intersect(image.Rectangle{Max: viewSize})
	if r.Empty() {
		return
	}
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, c)
}

func fillRoundedBox(ops *op.Ops, sz image.Point, radius int, fill color.NRGBA) {
	if sz.X <= 0 || sz.Y <= 0 {
		return
	}
	r := max(min(radius, min(sz.X, sz.Y)/2), 0)
	rr := clip.UniformRRect(image.Rectangle{Max: sz}, r)
	paint.FillShape(ops, fill, rr.Op(ops))
}

// strokeInsetRoundedBox strokes a rounded rectangle inset by half the stroke
// width so the entire stroke stays inside sz and is never clipped by callers.
func strokeInsetRoundedBox(ops *op.Ops, sz image.Point, radius int, strokePx int, border color.NRGBA) {
	if sz.X <= 0 || sz.Y <= 0 || strokePx <= 0 {
		return
	}
	whalf := (strokePx + 1) / 2
	maxR := min(sz.X, sz.Y) / 2
	if sz.X <= 2*whalf || sz.Y <= 2*whalf {
		rr := clip.UniformRRect(image.Rectangle{Max: sz}, max(min(radius, maxR), 0))
		paint.FillShape(ops, border, clip.Stroke{Path: rr.Path(ops), Width: float32(strokePx)}.Op())
		return
	}
	r := max(min(radius, maxR)-whalf, 0)
	insetRect := image.Rect(whalf, whalf, sz.X-whalf, sz.Y-whalf)
	rr := clip.UniformRRect(insetRect, r)
	paint.FillShape(ops, border, clip.Stroke{Path: rr.Path(ops), Width: float32(strokePx)}.Op())
}

// adjustHover shifts c toward higher contrast for hover feedback: lighter on
// dark themes and darker on light themes, preserving alpha.
func adjustHover(c color.NRGBA, dark bool, delta uint8) color.NRGBA {
	if dark {
		return lighten(c, delta)
	}
	return darken(c, delta)
}

func lighten(c color.NRGBA, delta uint8) color.NRGBA {
	add := func(v uint8) uint8 {
		return uint8(min(int(v)+int(delta), 255))
	}
	return color.NRGBA{R: add(c.R), G: add(c.G), B: add(c.B), A: c.A}
}

func darken(c color.NRGBA, delta uint8) color.NRGBA {
	sub := func(v uint8) uint8 {
		return uint8(max(int(v)-int(delta), 0))
	}
	return color.NRGBA{R: sub(c.R), G: sub(c.G), B: sub(c.B), A: c.A}
}
