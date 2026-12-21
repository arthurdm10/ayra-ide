package panels

import (
	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/lang"
	"asm-ide/internal/ui/components"
	"cmp"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
)

func (s *Shell) layoutToolbar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Bold, "ASM-IDE")
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionMenu, "x86-64", p.PanelBg, p.Accent)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnRun, components.IconPlay, keyLabel("Run", app.CmdRun), p.Success, true)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						// In a session F5 continues and Restart has its own key;
						// a Debug button there would start over from the active tab.
						if snap.DebugState != app.DebugIdle {
							return layout.Dimensions{}
						}
						return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnDebug, components.IconDebug, keyLabel("Debug", app.CmdDebugContinue), p.Accent, false)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutDebugControls(gtx, snap.DebugState, snap.ProgramRunning)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := "ASM: " + strings.ToUpper(string(snap.Assembler))
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnAsm, label, p.Directive, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						flavor := cmp.Or(s.syntaxFlavor, lang.SyntaxATT)
						fg := p.Warning
						if flavor == lang.SyntaxIntel {
							fg = p.Accent
						}
						return components.Pill(gtx, s.th, config.SectionMenu, "Syntax: "+string(flavor), p.PanelBg, fg)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						fmtLabel := "View: HEX"
						if snap.ShowDecimal {
							fmtLabel = "View: DEC"
						}
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnFormat, fmtLabel, p.Text, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnSettings, "Settings", p.Accent, s.settings.Open())
					}),
				)
			})
		},
	)
}

// layoutDebugControls shows only the debug actions valid in state: stepping
// while stopped, Interrupt while running, and Stop in any active state. A
// Run's executing program (programRunning, DebugState idle) gets Interrupt
// (^C) and Stop too, since with run_timeout_sec 0 nothing else ends it.
func (s *Shell) layoutDebugControls(gtx layout.Context, state app.DebugState, programRunning bool) layout.Dimensions {
	if state == app.DebugIdle && !programRunning {
		return layout.Dimensions{}
	}
	p := s.th.Palette
	gap := layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout)
	button := func(btn *widget.Clickable, label string, fg color.NRGBA) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, s.th, config.SectionMenu, btn, label, fg, false)
		})
	}
	var children []layout.FlexChild
	switch state {
	case app.DebugStopped:
		children = append(children,
			button(&s.btnStep, keyLabel("Step", app.CmdStepInto), p.Warning), gap,
			button(&s.btnNext, keyLabel("Next", app.CmdStepOver), p.Warning), gap,
			button(&s.btnContinue, keyLabel("Continue", app.CmdDebugContinue), p.Success), gap)
	case app.DebugRunning, app.DebugIdle: // DebugIdle here means a Run executes
		children = append(children, button(&s.btnInterrupt, keyLabel("Interrupt", app.CmdDebugInterrupt), p.Warning), gap)
	}
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnStop, components.IconStop, keyLabel("Stop", app.CmdDebugStop), p.Danger, false)
	}))
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}
