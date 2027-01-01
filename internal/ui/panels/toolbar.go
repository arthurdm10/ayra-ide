package panels

import (
	"image"
	"image/color"
	"slices"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
)

var assemblers = [...]struct {
	kind  toolchain.Kind
	label string
}{{toolchain.KindGAS, "GAS"}, {toolchain.KindNASM, "NASM"}, {toolchain.KindClang, "Clang"}}

// assemblerOption returns the choice that stands for kind.
func assemblerOption(kind toolchain.Kind) components.Option {
	for _, a := range assemblers {
		if a.kind == kind {
			return components.Option{Value: string(a.kind), Label: a.label}
		}
	}
	return components.Option{Value: string(kind), Label: string(kind)}
}

// assemblerOptions lists the assemblers to choose from: those found, or all of
// them while none is known.
func assemblerOptions(found []toolchain.Kind) []components.Option {
	var out []components.Option
	for _, a := range assemblers {
		if len(found) == 0 || slices.Contains(found, a.kind) {
			out = append(out, assemblerOption(a.kind))
		}
	}
	return out
}

func (s *Shell) layoutToolbar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette

	controlsPlaced := false
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Background{}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					return fillMinRect(gtx, p.HeaderBg)
				},
				func(gtx layout.Context) layout.Dimensions {
					gtx = fullWidth(gtx)
					return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						var dims layout.Dimensions
						dims, controlsPlaced = s.layoutTopRow(gtx, snap)
						return dims
					})
				},
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if controlsPlaced || !hasDebugControls(snap) {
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
								return s.layoutDebugControls(gtx, snap, false)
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

// toolTipDelay is how long the pointer rests on a button before its tip shows.
const toolTipDelay = 400 * time.Millisecond

// layoutTopRow puts the brand, assembler menu, and run controls
// on the left, and the execution status capsule, syntax toggle, and inspector
// toggle at the right end of one line. When both do not fit, they wrap as
// components.Flow does, in the same order. The debug controls go between the two
// when they fit there, if need be as icons; placed is false when they need a row
// of their own.
func (s *Shell) layoutTopRow(gtx layout.Context, snap app.StateSnapshot) (dims layout.Dimensions, placed bool) {
	p := s.th.Palette
	const gap = unit.Dp(6)
	button := func(btn *widget.Clickable, label string, fg color.NRGBA, filled bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, s.th, config.SectionMenu, btn, label, fg, filled)
		}
	}
	vsep := func(gtx layout.Context) layout.Dimensions {
		h := gtx.Sp(s.th.Section(config.SectionMenu).LineHeight)
		return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = h
			gtx.Constraints.Max.Y = h
			return components.VDivider(gtx, p.Border)
		})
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
	narrow := gtx.Constraints.Max.X < gtx.Dp(unit.Dp(620))
	left, leftSize := group(
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if narrow || hasDebugControls(snap) {
							return layout.Dimensions{}
						}
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.Pill(gtx, s.th, config.SectionMenu, "x86-64", p.PanelBg, p.TextMuted)
						})
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			if s.modalOpen(snap) {
				s.asmMenu.Close() // its list would cover the dialog
			}
			// The longest name, a check mark and the padding, at any font size.
			s.asmMenu.Width = unit.Dp(6.8 * s.th.Section(config.SectionMenu).Size)
			room := components.Room{Below: gtx.Constraints.Max.Y - gtx.Dp(40)}
			return s.asmMenu.Layout(gtx, s.th, config.SectionMenu, assemblerOption(snap.Assembler), room)
		},
		func(gtx layout.Context) layout.Dimensions {
			if snap.DebugState != app.DebugIdle {
				return layout.Dimensions{} // drawn with the debug controls
			}
			return vsep(gtx)
		},
		func(gtx layout.Context) layout.Dimensions {
			if snap.DebugState != app.DebugIdle {
				return layout.Dimensions{} // Continue takes its place
			}
			return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnRun, components.IconPlay, s.keyLabel("Run", app.CmdRun), p.Success, true)
		},
		func(gtx layout.Context) layout.Dimensions {
			// In a session F5 continues and Restart has its own key;
			// a Debug button there would start over from the active tab.
			if snap.DebugState != app.DebugIdle {
				return layout.Dimensions{}
			}
			return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnDebug, components.IconDebug, s.keyLabel("Debug", app.CmdDebugContinue), p.Accent, false)
		},
	)
	flavor, intel := flavorLabel(s.syntaxFlavor, snap.DisasmFlavor)
	syntaxFg := p.Warning
	if intel {
		syntaxFg = p.Accent
	}
	inspFg := p.TextMuted
	if !s.inspectorHidden {
		inspFg = p.Accent
	}
	right, rightSize := group(
		func(gtx layout.Context) layout.Dimensions {
			if snap.StatusText == "" {
				return layout.Dimensions{}
			}
			if maxW := gtx.Dp(unit.Dp(320)); gtx.Constraints.Max.X > maxW {
				gtx.Constraints.Max.X = maxW
			}
			dotCol := statusBadgeColor(p, snap.StatusKind)
			return components.PillWithDot(gtx, s.th, config.SectionMenu, snap.StatusText, p.PanelBg, p.Border, p.Text, dotCol)
		},
		button(&s.btnSyntax, "Syntax: "+flavor, syntaxFg, false),
		func(gtx layout.Context) layout.Dimensions {
			return components.CompactIconButton(gtx, s.th, config.SectionMenu, &s.btnToggleInspector, components.IconInspector, "Toggle Inspector", inspFg, !s.inspectorHidden)
		},
	)

	size := image.Pt(gtx.Constraints.Max.X, max(leftSize.Y, rightSize.Y))
	place := func(call op.CallOp, x, y int) {
		defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
	}
	gapPx := gtx.Dp(gap)
	rightX := size.X - rightSize.X
	if leftSize.X+gapPx > rightX {
		place(left, 0, 0)
		place(right, 0, leftSize.Y+gapPx)
		size.Y = leftSize.Y + gapPx + rightSize.Y
		return layout.Dimensions{Size: size}, false
	}
	place(left, 0, (size.Y-leftSize.Y)/2)
	if hasDebugControls(snap) {
		x := leftSize.X + gapPx
		var sep op.CallOp
		var sepSize image.Point
		if snap.DebugState != app.DebugIdle {
			sep, sepSize = group(vsep)
			x += sepSize.X + gapPx
		}
		for _, icons := range []bool{false, true} {
			free := gtx.Disabled() // measuring must not take events
			free.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
			m := op.Record(gtx.Ops)
			need := s.layoutDebugControls(free, snap, icons).Size
			m.Stop()
			if x+need.X+gapPx > rightX {
				continue
			}
			m = op.Record(gtx.Ops)
			inner := gtx
			inner.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
			s.layoutDebugControls(inner, snap, icons)
			place(m.Stop(), x, (size.Y-need.Y)/2)
			if sepSize.X > 0 {
				place(sep, leftSize.X+gapPx, (size.Y-sepSize.Y)/2)
			}
			placed = true
			break
		}
	}
	place(right, rightX, (size.Y-rightSize.Y)/2)
	return layout.Dimensions{Size: size}, placed
}

// hasDebugControls reports whether there is something to control: a session or a
// running program.
func hasDebugControls(snap app.StateSnapshot) bool {
	return snap.DebugState != app.DebugIdle || snap.ProgramRunning || snap.TestsRunning
}

// toolTip shows the name and key of a toolbar button that the pointer rests on.
type toolTip struct {
	btn    *widget.Clickable // the hovered one
	since  time.Time
	closed bool // pressed, so the tip stays away until the pointer leaves
}

// withTip lays out w, the button btn, and text below it while it is hovered.
func (s *Shell) withTip(gtx layout.Context, btn *widget.Clickable, text string, w layout.Widget) layout.Dimensions {
	dims := w(gtx)
	t := &s.toolTip
	if !gtx.Enabled() {
		return dims
	}
	if !btn.Hovered() {
		if t.btn == btn {
			*t = toolTip{}
		}
		return dims
	}
	if t.btn != btn {
		*t = toolTip{btn: btn, since: gtx.Now}
	}
	t.closed = t.closed || btn.Pressed()
	if t.closed {
		return dims
	}
	if due := t.since.Add(toolTipDelay); gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return dims
	}
	p := s.th.Palette
	m := op.Record(gtx.Ops)
	off := op.Offset(image.Pt(0, dims.Size.Y+gtx.Dp(6))).Push(gtx.Ops)
	tip := gtx
	tip.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	components.Pill(tip, s.th, config.SectionMenu, text, p.Text, p.Bg)
	off.Pop()
	op.Defer(gtx.Ops, m.Stop())
	return dims
}

// layoutDebugControls shows only the debug actions valid in state: stepping
// while stopped, Interrupt while running, and Stop in any active state. A
// Run's executing program, or one being recorded (programRunning), gets
// Interrupt (^C) and Stop too, since with run_timeout_sec 0 nothing else ends
// it. Run Testcases (testsRunning) gets only Stop: its programs have no
// terminal.
//
// With icons, the buttons that have a well-known one show only that. A tip names
// each button and its key.
func (s *Shell) layoutDebugControls(gtx layout.Context, snap app.StateSnapshot, icons bool) layout.Dimensions {
	if !hasDebugControls(snap) {
		return layout.Dimensions{}
	}
	state, rec := snap.DebugState, snap.RecordStatus
	p := s.th.Palette
	button := func(btn *widget.Clickable, label string, cmd app.CommandID, fg color.NRGBA) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			name := s.keyLabel(label, cmd)
			if name == label {
				return components.CompactButton(gtx, s.th, config.SectionMenu, btn, label, fg, false)
			}
			return s.withTip(gtx, btn, name, func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, s.th, config.SectionMenu, btn, label, fg, false)
			})
		}
	}
	compact := gtx.Constraints.Max.X < gtx.Dp(unit.Dp(620))
	iconBtn := func(btn *widget.Clickable, id components.IconID, label string, cmd app.CommandID, fg color.NRGBA, filled bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			name := s.keyLabel(label, cmd)
			return s.withTip(gtx, btn, name, func(gtx layout.Context) layout.Dimensions {
				switch {
				case icons:
					return components.CompactIconButton(gtx, s.th, config.SectionMenu, btn, id, name, fg, filled)
				case compact:
					return components.CompactButton(gtx, s.th, config.SectionMenu, btn, label, fg, filled)
				}
				return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, btn, id, label, fg, filled)
			})
		}
	}
	stop := iconBtn(&s.btnStop, components.IconStop, "Stop", app.CmdDebugStop, p.Danger, false)
	if state != app.DebugStopped {
		if state != app.DebugRunning && !snap.ProgramRunning {
			return components.Flow(gtx, 6, stop)
		}
		return components.Flow(gtx, 6, button(&s.btnInterrupt, "Interrupt", app.CmdDebugInterrupt, p.Warning), stop)
	}
	clusterDivider := func(gtx layout.Context) layout.Dimensions {
		if compact {
			return layout.Dimensions{}
		}
		h := gtx.Sp(s.th.Section(config.SectionMenu).LineHeight)
		return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = h
			gtx.Constraints.Max.Y = h
			return components.VDivider(gtx, p.Border)
		})
	}
	outColor := p.Warning
	if snap.Debug.StepOut.Method == debug.StepOutDisabled {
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
		iconBtn(&s.btnContinue, components.IconPlay, "Continue", app.CmdDebugContinue, p.Success, true),
		stop,
		clusterDivider,
		iconBtn(&s.btnStep, components.IconStepInto, "Step", app.CmdStepInto, p.Warning, false),
		iconBtn(&s.btnNext, components.IconStepOver, "Next", app.CmdStepOver, p.Warning, false),
		iconBtn(&s.btnStepOut, components.IconStepOut, "Out", app.CmdStepOut, outColor, false),
		button(&s.btnRunToCursor, "To Cursor", app.CmdRunToCursor, p.Accent),
		clusterDivider,
		button(&s.btnToSyscall, "To Syscall", app.CmdContinueToSyscall, p.Accent),
		button(&s.btnToCall, "To Call", app.CmdContinueToCall, p.Accent),
		clusterDivider,
		s.recordButton(rec),
	)
	if recActive {
		items = append(items,
			button(&s.btnRevStep, "←Step", app.CmdReverseStepInto, revFg),
			button(&s.btnRevNext, "←Next", app.CmdReverseStepOver, revFg),
			button(&s.btnRevCont, "←Cont", app.CmdReverseContinue, revFg),
		)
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
	tip := label
	if rec.Mode == debug.RecordOff {
		tip = "Record, to step back"
	}
	return func(gtx layout.Context) layout.Dimensions {
		return s.withTip(gtx, &s.btnRecord, s.keyLabel(tip, app.CmdToggleRecord), func(gtx layout.Context) layout.Dimensions {
			return components.CompactButtonWithIcon(gtx, s.th, config.SectionMenu, &s.btnRecord, components.IconRecord, label, s.th.Palette.Danger, rec.Mode == debug.RecordFull || rec.Mode == debug.RecordReplay)
		})
	}
}
