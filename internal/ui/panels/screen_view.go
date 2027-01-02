package panels

import (
	"fmt"
	"image"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
)

// machineView keeps what the inspector shows of an emulated machine, ready to
// draw. Each stop has a MachineState of its own, so the pointer tells them apart.
type machineView struct {
	of     *debug.MachineState
	cells  [3]string // mode, CS and SS
	screen []string
}

func (v *machineView) update(m *debug.MachineState) {
	if v.of == m {
		return
	}
	*v = machineView{of: m}
	if m == nil {
		return
	}
	v.cells[0] = m.Mode()
	for i, seg := range m.Segments[:min(len(m.Segments), 2)] {
		v.cells[i+1] = fmt.Sprintf("%s %04X base 0x%X", seg.Name, seg.Selector, seg.Base)
	}
	v.screen = app.ScreenLines(m.Screen)
}

// hasScreen reports whether there is a machine to show the screen of, or the
// project can start one.
func hasScreen(snap *app.StateSnapshot) bool {
	return snap.Debug.Machine != nil || snap.Project.Machine != ""
}

// layoutCPU draws the mode, the code and stack segments and the control
// registers of a machine.
func (s *Shell) layoutCPU(gtx layout.Context, m *debug.MachineState) layout.Dimensions {
	s.machine.update(m)
	p := s.th.Palette
	height := layout.Inset{Top: unit.Dp(4), Left: unit.Dp(20), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		cell := func(i int, weight font.Weight) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionRegisters, weight, s.machine.cells[i])
				l.Color = p.Text
				return l.Layout(gtx)
			}
		}
		return wrapRow(gtx, gtx.Dp(14), []layout.Widget{cell(0, font.Bold), cell(1, font.Normal), cell(2, font.Normal)})
	}).Size.Y
	row := func(w func(layout.Context) layout.Dimensions) {
		off := op.Offset(image.Pt(0, height)).Push(gtx.Ops)
		height += w(gtx).Size.Y
		off.Pop()
	}
	for _, r := range m.Control {
		row(func(gtx layout.Context) layout.Dimensions { return s.layoutFPControlRow(gtx, r) })
	}
	row(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) })
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, height)}
}

// layoutScreen draws the text screen of a machine, which scrolls both ways.
func (s *Shell) layoutScreen(gtx layout.Context, m *debug.MachineState) layout.Dimensions {
	s.machine.update(m)
	if len(s.machine.screen) == 0 {
		return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			text := "No machine is being debugged."
			if m != nil {
				text = "The text screen could not be read."
			}
			l := s.th.Label(config.SectionConsole, font.Normal, text)
			l.Color = s.th.Palette.TextMuted
			return l.Layout(gtx)
		})
	}
	return material.List(s.th.Material, &s.screenList).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		return material.List(s.th.Material, &s.screenColumns).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
			pad := gtx.Dp(8)
			size := image.Pt(0, pad)
			line := gtx
			line.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
			for _, text := range s.machine.screen {
				l := s.th.Label(config.SectionConsole, font.Normal, text)
				l.Color = s.th.Palette.Text
				l.MaxLines = 1
				off := op.Offset(image.Pt(pad, size.Y)).Push(gtx.Ops)
				dims := l.Layout(line)
				off.Pop()
				size = image.Pt(max(size.X, dims.Size.X+2*pad), size.Y+dims.Size.Y)
			}
			size.Y += pad
			return layout.Dimensions{Size: size}
		})
	})
}
