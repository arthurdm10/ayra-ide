package panels

import (
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	"image"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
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
						return s.layoutTopRow(gtx, snap)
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

// statusBadgeColor picks the foreground accent for the execution state pill.
func statusBadgeColor(p config.Palette, kind string) color.NRGBA {
	switch kind {
	case "ok":
		return p.Success
	case "warn":
		return p.Warning
	case "err":
		return p.Danger
	default:
		return p.TextMuted
	}
}

// layoutTopRow puts the run buttons and execution state on the left and the
// settings buttons at the right end of one line. When both do not fit, they
// wrap as components.Flow does, in the same order.
func (s *Shell) layoutTopRow(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	const gap = unit.Dp(6)
	button := func(btn *widget.Clickable, label string, fg color.NRGBA, filled bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, s.th, config.SectionMenu, btn, label, fg, filled)
		}
	}

	// Each group is laid out once and then placed: laying a button out twice to
	// measure it would register it twice.
	group := func(children ...layout.Widget) (op.CallOp, image.Point) {
		m := op.Record(gtx.Ops)
		gtx := gtx
		gtx.Constraints.Min = image.Point{} // Flow would report at least this
		size := components.Flow(gtx, gap, children...).Size
		return m.Stop(), size
	}
	left, leftSize := group(
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						px := max(gtx.Sp(s.th.Section(config.SectionMenu).LineHeight)+gtx.Dp(4), 1)
						if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.Y > 0 {
							px = max(min(px, min(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)), 1)
						}
						gtx.Constraints.Min = image.Pt(px, px)
						gtx.Constraints.Max = image.Pt(px, px)
						return widget.Image{Src: s.brandIcon, Fit: widget.Contain, Position: layout.Center}.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Bold, "Ayra IDE")
						l.Color = p.Text
						return l.Layout(gtx)
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnRun, components.IconPlay, s.keyLabel("Run", app.CmdRun), p.Success, snap.DebugState == app.DebugIdle)
		},
		func(gtx layout.Context) layout.Dimensions {
			// In a session F5 continues and Restart has its own key;
			// a Debug button there would start over from the active tab.
			if snap.DebugState != app.DebugIdle {
				return layout.Dimensions{}
			}
			return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnDebug, components.IconDebug, s.keyLabel("Debug", app.CmdDebugContinue), p.Accent, false)
		},
		func(gtx layout.Context) layout.Dimensions {
			if snap.StatusText == "" {
				return layout.Dimensions{}
			}
			if maxW := gtx.Dp(unit.Dp(360)); gtx.Constraints.Max.X > maxW {
				gtx.Constraints.Max.X = maxW
			}
			return components.Pill(gtx, s.th, config.SectionMenu, snap.StatusText, p.PanelBg, statusBadgeColor(p, snap.StatusKind))
		},
	)
	flavor, intel := flavorLabel(s.syntaxFlavor, snap.DisasmFlavor)
	syntaxFg := p.Warning
	if intel {
		syntaxFg = p.Accent
	}
	right, rightSize := group(
		button(&s.btnAsm, "ASM: "+strings.ToUpper(string(snap.Assembler)), p.Directive, false),
		button(&s.btnSyntax, "Syntax: "+flavor, syntaxFg, false),
		button(&s.btnSettings, "Settings", p.Accent, s.settings.Open()),
	)

	size := image.Pt(gtx.Constraints.Max.X, max(leftSize.Y, rightSize.Y))
	at := image.Pt(size.X-rightSize.X, (size.Y-rightSize.Y)/2)
	leftY := (size.Y - leftSize.Y) / 2
	if leftSize.X+gtx.Dp(gap)+rightSize.X > size.X {
		at, leftY = image.Pt(0, leftSize.Y+gtx.Dp(gap)), 0
		size.Y = at.Y + rightSize.Y
	}
	off := op.Offset(image.Pt(0, leftY)).Push(gtx.Ops)
	left.Add(gtx.Ops)
	off.Pop()
	off = op.Offset(at).Push(gtx.Ops)
	right.Add(gtx.Ops)
	off.Pop()
	return layout.Dimensions{Size: size}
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
	button := func(btn *widget.Clickable, label string, fg color.NRGBA, filled bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, s.th, config.SectionMenu, btn, label, fg, filled)
		}
	}
	stop := func(gtx layout.Context) layout.Dimensions {
		return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnStop, components.IconStop, s.keyLabel("Stop", app.CmdDebugStop), p.Danger, false)
	}
	if state != app.DebugStopped {
		if state != app.DebugRunning && !programRunning {
			return components.Flow(gtx, 6, stop)
		}
		return components.Flow(gtx, 6,
			button(&s.btnInterrupt, s.keyLabel("Interrupt", app.CmdDebugInterrupt), p.Warning, false),
			stop)
	}
	clusterDivider := func(gtx layout.Context) layout.Dimensions {
		h := gtx.Sp(s.th.Section(config.SectionMenu).LineHeight)
		return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = h
			gtx.Constraints.Max.Y = h
			return components.VDivider(gtx, p.Border)
		})
	}
	outColor := p.Warning
	if stepOut.Method == debug.StepOutDisabled {
		outColor = p.TextMuted
	}
	revFg := p.TextMuted
	if rec.Mode == debug.RecordFull || rec.Mode == debug.RecordReplay {
		revFg = p.Accent
	}
	recActive := rec.Mode == debug.RecordFull || rec.Mode == debug.RecordReplay || rec.Mode == debug.RecordReadOnly
	// Stop sits in the first cluster so it stays on the first line when the row wraps.
	var buf [18]layout.Widget
	items := buf[:0]
	items = append(items,
		button(&s.btnContinue, s.keyLabel("Continue", app.CmdDebugContinue), p.Success, true),
		stop,
		clusterDivider,
		button(&s.btnStep, s.keyLabel("Step", app.CmdStepInto), p.Warning, false),
		button(&s.btnNext, s.keyLabel("Next", app.CmdStepOver), p.Warning, false),
		button(&s.btnStepOut, s.keyLabel("Out", app.CmdStepOut), outColor, false),
		button(&s.btnRunToCursor, s.keyLabel("To Cursor", app.CmdRunToCursor), p.Accent, false),
		clusterDivider,
		button(&s.btnToSyscall, "To Syscall", p.Accent, false),
		button(&s.btnToCall, "To Call", p.Accent, false),
		button(&s.btnSyscallCatch, "Catch Syscalls", p.Accent, syscallCatch),
		clusterDivider,
		s.recordButton(rec),
	)
	if recActive {
		items = append(items,
			button(&s.btnRevStep, "←Step", revFg, false),
			button(&s.btnRevNext, "←Next", revFg, false),
			button(&s.btnRevCont, "←Cont", revFg, false),
		)
	} else {
		items = append(items, func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionMenu, font.Normal, "Start Rec to step back")
			l.Color = p.TextMuted
			l.MaxLines = 1
			return l.Layout(gtx)
		})
	}
	return components.Flow(gtx, 6, items...)
}

// flavorLabel names the syntax in effect: the disassembly's, "intel" or "att",
// when there is one, else the source's.
func flavorLabel(source lang.SyntaxFlavor, disasm string) (label string, intel bool) {
	if disasm == "intel" || disasm == "" && source == lang.SyntaxIntel {
		return "Intel", true
	}
	return "AT&T", false
}

// recordButton toggles execution recording. The label spells out the state so
// the filled style is not the only cue: "Rec ON" while recording, "Rec RO" once
// the log cap or an unrecordable instruction made history read-only, and
// "Replay" for an rr recording.
func (s *Shell) recordButton(rec debug.RecordStatus) layout.Widget {
	label := "Rec"
	switch rec.Mode {
	case debug.RecordFull:
		label = "Rec ON"
	case debug.RecordReadOnly:
		label = "Rec RO"
	case debug.RecordReplay:
		label = "Replay"
	}
	return func(gtx layout.Context) layout.Dimensions {
		return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnRecord, label, s.th.Palette.Danger, rec.Mode == debug.RecordFull || rec.Mode == debug.RecordReplay)
	}
}
