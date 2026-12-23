package panels

import (
	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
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

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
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
								return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnRun, components.IconPlay, s.keyLabel("Run", app.CmdRun), p.Success, true)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								// In a session F5 continues and Restart has its own key;
								// a Debug button there would start over from the active tab.
								if snap.DebugState != app.DebugIdle {
									return layout.Dimensions{}
								}
								return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnDebug, components.IconDebug, s.keyLabel("Debug", app.CmdDebugContinue), p.Accent, false)
							}),
							layout.Flexed(1, flexSpacer),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								label := "ASM: " + strings.ToUpper(string(snap.Assembler))
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnAsm, label, p.Directive, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								flavor := string(cmp.Or(s.syntaxFlavor, lang.SyntaxATT))
								if snap.DisasmFlavor != "" {
									flavor = snap.DisasmFlavor
								}
								fg := p.Warning
								if flavor == string(lang.SyntaxIntel) {
									fg = p.Accent
								}
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnSyntax, "Syntax: "+flavor, fg, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								fmtLabel := "View: " + snap.RegisterFormat.String()
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnFormat, fmtLabel, p.Text, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnLearn, "Learn", p.Accent, s.explorer.activeTab == explorerTabLearn)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnSettings, "Settings", p.Accent, s.settings.Open())
							}),
						)
					})
				},
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if snap.DebugState == app.DebugIdle && !snap.ProgramRunning && !snap.TestsRunning {
				return layout.Dimensions{}
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Background{}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							return fillMinRect(gtx, p.PanelBg)
						},
						func(gtx layout.Context) layout.Dimensions {
							gtx = fullWidth(gtx)
							return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return s.layoutDebugControls(gtx, snap.DebugState, snap.ProgramRunning, snap.TestsRunning, snap.SyscallCatch, snap.Debug.StepOut, snap.RecordStatus)
							})
						},
					)
				}),
			)
		}),
	)
}

// layoutDebugControls shows only the debug actions valid in state: stepping
// while stopped, Interrupt while running, and Stop in any active state. A
// Run's executing program, or one being recorded (programRunning), gets
// Interrupt (^C) and Stop too, since with run_timeout_sec 0 nothing else ends
// it. Run Testcases (testsRunning) gets only Stop: its programs have no
// terminal.
func (s *Shell) layoutDebugControls(gtx layout.Context, state app.DebugState, programRunning, testsRunning, syscallCatch bool, stepOut debug.StepOutState, rec debug.RecordStatus) layout.Dimensions {
	if state == app.DebugIdle && !programRunning && !testsRunning {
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
		outColor := p.Warning
		if stepOut.Method == debug.StepOutDisabled {
			outColor = p.TextMuted
		}
		revFg := p.TextMuted
		if rec.Mode == debug.RecordFull || rec.Mode == debug.RecordReplay {
			revFg = p.Accent
		}
		children = append(children,
			button(&s.btnStep, s.keyLabel("Step", app.CmdStepInto), p.Warning), gap,
			button(&s.btnNext, s.keyLabel("Next", app.CmdStepOver), p.Warning), gap,
			button(&s.btnStepOut, s.keyLabel("Out", app.CmdStepOut), outColor), gap,
			button(&s.btnRunToCursor, s.keyLabel("To Cursor", app.CmdRunToCursor), p.Accent), gap,
			button(&s.btnContinue, s.keyLabel("Continue", app.CmdDebugContinue), p.Success), gap,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnSyscallCatch, "Syscall", p.Accent, syscallCatch)
			}), gap,
			button(&s.btnToSyscall, "→Sys", p.Accent), gap,
			button(&s.btnToCall, "→Call", p.Accent), gap,
			s.recordButton(rec), gap,
			button(&s.btnRevStep, "←Step", revFg), gap,
			button(&s.btnRevNext, "←Next", revFg), gap,
			button(&s.btnRevCont, "←Cont", revFg), gap)
	case app.DebugRunning, app.DebugIdle, app.DebugStarting:
		if state == app.DebugRunning || programRunning {
			children = append(children, button(&s.btnInterrupt, s.keyLabel("Interrupt", app.CmdDebugInterrupt), p.Warning), gap)
		}
	}
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnStop, components.IconStop, s.keyLabel("Stop", app.CmdDebugStop), p.Danger, false)
	}))
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}

// recordButton toggles execution recording. The label spells out the state so
// the filled style is not the only cue: "Rec ON" while recording, "Rec RO" once
// the log cap or an unrecordable instruction made history read-only, and
// "Replay" for an rr recording.
func (s *Shell) recordButton(rec debug.RecordStatus) layout.FlexChild {
	label := "Rec"
	switch rec.Mode {
	case debug.RecordFull:
		label = "Rec ON"
	case debug.RecordReadOnly:
		label = "Rec RO"
	case debug.RecordReplay:
		label = "Replay"
	}
	return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnRecord, label, s.th.Palette.Danger, rec.Mode == debug.RecordFull || rec.Mode == debug.RecordReplay)
	})
}
