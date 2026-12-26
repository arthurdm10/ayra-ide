package panels

import (
	"fmt"
	"image/color"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// pointerClassColor tints a pointer class from the theme palette. The class
// name is always printed beside it, so color is never the only cue.
func (s *Shell) pointerClassColor(class string) color.NRGBA {
	p := s.th.Palette
	switch class {
	case "code":
		return p.Accent
	case "stack":
		return p.Warning
	case "heap":
		return p.Success
	case "data":
		return p.Directive
	case "rodata":
		return p.String
	}
	return p.TextMuted
}

// layoutVMMap lists the debuggee's memory mappings, one row per /proc/<pid>/maps
// line, labelled with the same pointer class the stack panel shows.
func (s *Shell) layoutVMMap(gtx layout.Context, maps []debug.ProcMap, zebra bool) layout.Dimensions {
	p := s.th.Palette
	if len(maps) == 0 {
		return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionMemory, font.Normal, "Start Debug to inspect virtual memory mappings.")
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}
	return material.List(s.th.Material, &s.vmmapList).Layout(gtx, len(maps), func(gtx layout.Context, i int) layout.Dimensions {
		m := maps[i]
		bg := p.PanelBg
		if zebra && i%2 == 1 {
			bg = p.HeaderBg
		}
		path := m.Path
		if path == "" {
			path = "[anonymous]"
		}
		class := debug.ClassifyPointer(m.Start, maps)
		if class == "" {
			class = "mapped"
		}
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, bg) },
			func(gtx layout.Context) layout.Dimensions {
				gtx = fullWidth(gtx)
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionMemory, font.Bold, fmt.Sprintf("[%-6s] ", class))
							l.Color = s.pointerClassColor(class)
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionMemory, font.Normal, fmt.Sprintf("0x%x-0x%x  %s  ", m.Start, m.End, m.Perms))
							l.Color = p.LineNum
							return l.Layout(gtx)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionMemory, font.Normal, path)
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
