package panels

import (
	"fmt"
	"image"
	"math"
	"strings"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/lang"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/ui/components"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/gutter/providers"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"
	gvwidget "github.com/oligo/gvcode/widget"
)

var (
	placeholderFlagEntries = []debug.FlagEntry{
		{Name: "CF"}, {Name: "PF"}, {Name: "AF"}, {Name: "ZF"},
		{Name: "SF"}, {Name: "DF"}, {Name: "OF"},
	}
	placeholderRegEntries = []debug.RegisterEntry{
		{Name: "RAX"}, {Name: "RBX"}, {Name: "RCX"}, {Name: "RDX"},
		{Name: "RSI"}, {Name: "RDI"}, {Name: "RBP"}, {Name: "RSP"},
		{Name: "R8"}, {Name: "R9"}, {Name: "R10"}, {Name: "R11"},
		{Name: "R12"}, {Name: "R13"}, {Name: "R14"}, {Name: "R15"},
		{Name: "RIP"},
	}
)

// Shell is the top-level Gio UI view for ASM-IDE. It renders the toolbar,
// assembly editor with breakpoint gutter, register/RFLAGS/stack inspector,
// console diagnostics panel, status bar, and settings modal overlay, delegating
// all stateful operations and background tasks to app.Controller.
type Shell struct {
	ctrl       *app.Controller
	fonts      *uitheme.FontRegistry
	th         *uitheme.ResolvedTheme
	cfgVersion uint64
	knownFonts int

	editor   *gvcode.Editor
	bpGutter *BreakpointGutter
	settings *SettingsModal

	// Toolbar & console controls
	btnRun       widget.Clickable
	btnDebug     widget.Clickable
	btnStep      widget.Clickable
	btnNext      widget.Clickable
	btnContinue  widget.Clickable
	btnStop      widget.Clickable
	btnAsm       widget.Clickable
	btnFormat    widget.Clickable
	btnSettings  widget.Clickable
	btnClearLogs widget.Clickable

	// Scrollable panel lists
	regList     widget.List
	stackList   widget.List
	consoleList widget.List
}

// NewShell constructs a Shell connected to ctrl and fonts, initializing the
// syntax-highlighted editor with the starter program for the active assembler.
// If fonts is nil, a default FontRegistry backed by bundled Go fonts is created.
func NewShell(ctrl *app.Controller, fonts *uitheme.FontRegistry) *Shell {
	if fonts == nil {
		fonts = uitheme.NewFontRegistry()
	}

	snap := ctrl.Snapshot()
	th := uitheme.Resolve(snap.Config, ctrl.ThemesDir(), fonts)
	bpGutter := NewBreakpointGutter(ctrl, th)

	ed := gvwidget.NewEditor(th.Material)
	ed.WithOptions(
		gvcode.WithGutter(providers.NewLineNumberProviderWithMinDigits(3)),
		gvcode.WithGutter(bpGutter),
		gvcode.WithGutterGap(unit.Dp(8)),
	)

	s := &Shell{
		ctrl:       ctrl,
		fonts:      fonts,
		th:         th,
		cfgVersion: snap.ConfigVersion,
		knownFonts: len(fonts.Families()),
		editor:     ed,
		bpGutter:   bpGutter,
		settings:   NewSettingsModal(),
	}
	s.regList.Axis = layout.Vertical
	s.stackList.Axis = layout.Vertical
	s.consoleList.Axis = layout.Vertical

	s.applyEditorStyle(snap.Config)
	s.editor.SetText(toolchain.DefaultSource(snap.Assembler))
	s.rehighlight()
	return s
}

// SetSettingsOpen explicitly opens or closes the Settings modal overlay.
func (s *Shell) SetSettingsOpen(v bool) {
	s.settings.SetOpen(v)
}

// Layout draws the complete IDE window for the current frame, re-resolving
// theme/font snapshots whenever configuration or discovered system fonts change.
func (s *Shell) Layout(gtx layout.Context) layout.Dimensions {
	snap, _ := s.refreshState()
	s.bpGutter.SetActiveLine(snap.ActiveLine)

	s.handleShortcuts(gtx)

	// Process active modal actions before rendering the workspace so theme,
	// scale, and close transitions reflect across the entire window on the
	// same frame.
	if s.settings.Open() && s.settings.handleActions(gtx, s.ctrl, s.fonts, snap) {
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
	}

	bgGtx := gtx
	if s.settings.Open() {
		bgGtx = gtx.Disabled()
	}

	if s.handleClicks(bgGtx) {
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
	}
	if s.settings.Open() {
		bgGtx = gtx.Disabled()
	}

	// Re-tokenize the editor buffer whenever text changes.
	for {
		evt, ok := s.editor.Update(bgGtx)
		if !ok {
			break
		}
		if _, changed := evt.(gvcode.ChangeEvent); changed {
			s.rehighlight()
		}
	}

	modalOpen := s.settings.Open()
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if modalOpen {
				gtx = gtx.Disabled()
			}
			if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < math.MaxInt/2 {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
			}
			if gtx.Constraints.Max.Y > 0 && gtx.Constraints.Max.Y < math.MaxInt/2 {
				gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
			}
			p := s.th.Palette
			components.FillRect(gtx, p.Bg)

			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutToolbar(gtx, snap)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(0.74, func(gtx layout.Context) layout.Dimensions {
					return s.layoutWorkspace(gtx, snap)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(0.26, func(gtx layout.Context) layout.Dimensions {
					return s.layoutConsole(gtx, snap)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutStatusBar(gtx, snap)
				}),
			)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if !s.settings.Open() {
				return layout.Dimensions{}
			}
			return s.settings.Layout(gtx, s.ctrl, s.th, s.fonts, snap, s.refreshState)
		}),
	)
}

func (s *Shell) refreshState() (app.StateSnapshot, *uitheme.ResolvedTheme) {
	snap := s.ctrl.Snapshot()
	s.syncTheme(snap)
	return snap, s.th
}

func (s *Shell) syncTheme(snap app.StateSnapshot) {
	fontCount := len(s.fonts.Families())
	if snap.ConfigVersion == s.cfgVersion && fontCount == s.knownFonts {
		return
	}
	s.th = uitheme.Resolve(snap.Config, s.ctrl.ThemesDir(), s.fonts)
	s.cfgVersion = snap.ConfigVersion
	s.knownFonts = fontCount
	s.bpGutter.SetTheme(s.th)
	s.applyEditorStyle(snap.Config)
	s.rehighlight()
}

func (s *Shell) applyEditorStyle(cfg config.Config) {
	edStyle := s.th.Section(config.SectionEditor)
	s.editor.WithOptions(
		gvcode.WithFont(edStyle.Font),
		gvcode.WithTextSize(edStyle.Size),
		gvcode.WithLineHeight(edStyle.LineHeight, 1.0),
		gvcode.WithTabWidth(cfg.Editor.TabWidth),
		gvcode.WithSoftTab(cfg.Editor.SoftTabs),
		gvcode.WithColorScheme(s.th.EditorColorScheme()),
	)
}

func (s *Shell) rehighlight() {
	raw := lang.TokenizeX86(s.editor.Text())
	tokens := make([]gvsyntax.Token, 0, len(raw))
	for _, t := range raw {
		scope := uitheme.ScopeForToken(t.Kind)
		if scope == "" {
			continue
		}
		tokens = append(tokens, gvsyntax.Token{
			Start: t.Start,
			End:   t.End,
			Scope: scope,
		})
	}
	s.editor.SetSyntaxTokens(tokens...)
}

func (s *Shell) handleShortcuts(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: ",", Required: key.ModCtrl},
			key.Filter{Name: key.NameEscape},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case ",":
			s.settings.Toggle()
		case key.NameEscape:
			if s.settings.Open() {
				s.settings.SetOpen(false)
			}
		}
	}
}

func (s *Shell) handleClicks(gtx layout.Context) bool {
	changed := false

	if s.btnRun.Clicked(gtx) {
		s.ctrl.RunBuildAndExec(s.editor.Text())
		changed = true
	}
	if s.btnDebug.Clicked(gtx) {
		s.ctrl.StartDebug(s.editor.Text())
		changed = true
	}
	if s.btnStep.Clicked(gtx) {
		s.ctrl.StepDebug("si")
		changed = true
	}
	if s.btnNext.Clicked(gtx) {
		s.ctrl.StepDebug("ni")
		changed = true
	}
	if s.btnContinue.Clicked(gtx) {
		s.ctrl.StepDebug("continue")
		changed = true
	}
	if s.btnStop.Clicked(gtx) {
		s.ctrl.StopDebug()
		changed = true
	}
	if s.btnAsm.Clicked(gtx) {
		if next, ok := s.ctrl.CycleAssembler(); ok {
			s.editor.SetText(toolchain.DefaultSource(next))
			s.rehighlight()
			changed = true
		}
	}
	if s.btnFormat.Clicked(gtx) {
		s.ctrl.ToggleRegisterDecimal()
		changed = true
	}
	if s.btnSettings.Clicked(gtx) {
		s.settings.Toggle()
	}
	if s.btnClearLogs.Clicked(gtx) {
		s.ctrl.ClearLogs()
		changed = true
	}

	return changed
}

func (s *Shell) layoutToolbar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	debugging := snap.Debugging && snap.Debug.Running

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.HeaderBg)
			return layout.Dimensions{Size: gtx.Constraints.Min}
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
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnRun, "▶ Run", p.Success, true)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnDebug, "● Debug", p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !debugging {
							return layout.Dimensions{}
						}
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnStep, "Step (si)", p.Warning, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnNext, "Next (ni)", p.Warning, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnContinue, "Continue", p.Success, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnStop, "■ Stop", p.Danger, false)
							}),
						)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := "ASM: " + strings.ToUpper(string(snap.Assembler))
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnAsm, label, p.Directive, false)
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

func (s *Shell) layoutWorkspace(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Flexed(0.64, func(gtx layout.Context) layout.Dimensions {
			return s.layoutEditorPane(gtx, snap)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.VDivider(gtx, p.Border)
		}),
		layout.Flexed(0.36, func(gtx layout.Context) layout.Dimensions {
			return s.layoutInspectorPane(gtx, snap)
		}),
	)
}

func (s *Shell) layoutEditorPane(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	fileName := "main.s"
	if snap.Assembler == toolchain.KindNASM {
		fileName = "main.asm"
	}
	bpLabel := fmt.Sprintf("%d breakpoints", len(snap.Breakpoints))

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.PanelHeader(gtx, s.th, config.SectionWorkspace, fileName, bpLabel)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Background{}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					components.FillRect(gtx, p.EditorBg)
					return layout.Dimensions{Size: gtx.Constraints.Max}
				},
				func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(4), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.editor.Layout(gtx, s.th.Shaper)
					})
				},
			)
		}),
	)
}

func (s *Shell) layoutInspectorPane(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	dbg := snap.Debug

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				// RFLAGS section
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.PanelHeader(gtx, s.th, config.SectionRegisters, "RFLAGS", "Decoded CPU Flags")
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutFlagsStrip(gtx, dbg.Flags)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),

				// Registers section
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					sub := "Idle — click Debug"
					if dbg.Running {
						sub = fmt.Sprintf("RIP 0x%x", dbg.RIP)
					}
					return components.PanelHeader(gtx, s.th, config.SectionRegisters, "REGISTERS", sub)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(0.62, func(gtx layout.Context) layout.Dimensions {
					return s.layoutRegisters(gtx, dbg.Registers, snap.ShowDecimal)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),

				// Stack section
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					sub := "RSP"
					if dbg.RSP != 0 {
						sub = fmt.Sprintf("RSP 0x%x", dbg.RSP)
					}
					return components.PanelHeader(gtx, s.th, config.SectionStack, "STACK", sub)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(0.38, func(gtx layout.Context) layout.Dimensions {
					return s.layoutStack(gtx, dbg.Stack)
				}),
			)
		},
	)
}

func (s *Shell) layoutFlagsStrip(gtx layout.Context, flags []debug.FlagEntry) layout.Dimensions {
	p := s.th.Palette
	if len(flags) == 0 {
		flags = placeholderFlagEntries
	}

	return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(flags)*2)
		for i, f := range flags {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				bg, fg := p.FlagOffBg, p.FlagOffFg
				if f.Set {
					bg, fg = p.FlagOnBg, p.FlagOnFg
				}
				if f.Changed {
					fg = p.RegChanged
				}
				return components.Pill(gtx, s.th, config.SectionRegisters, f.Name, bg, fg)
			}))
			if i < len(flags)-1 {
				children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout))
			}
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

func (s *Shell) layoutRegisters(gtx layout.Context, regs []debug.RegisterEntry, showDecimal bool) layout.Dimensions {
	p := s.th.Palette
	if len(regs) == 0 {
		regs = placeholderRegEntries
	}

	regNameMinW := gtx.Dp(unit.Dp(float32(s.th.Section(config.SectionRegisters).Size) * 3.8))

	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(s.th.Material, &s.regList).Layout(gtx, len(regs), func(gtx layout.Context, i int) layout.Dimensions {
			r := regs[i]
			valStr := fmt.Sprintf("0x%016X", r.Value)
			if showDecimal {
				valStr = fmt.Sprintf("%d", int64(r.Value))
			}
			valColor := p.Text
			if r.Changed {
				valColor = p.RegChanged
			}

			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = min(regNameMinW, gtx.Constraints.Max.X)
						l := s.th.Label(config.SectionRegisters, font.Bold, r.Name)
						l.Color = p.Register
						return l.Layout(gtx)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, valStr)
						l.Color = valColor
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !r.Changed {
							return layout.Dimensions{}
						}
						return components.Pill(gtx, s.th, config.SectionRegisters, "Δ", p.HeaderBg, p.RegChanged)
					}),
				)
			})
		})
	})
}

func (s *Shell) layoutStack(gtx layout.Context, slots []debug.StackSlot) layout.Dimensions {
	p := s.th.Palette
	if len(slots) == 0 {
		return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionStack, font.Normal, "Start Debug to inspect live stack frames.")
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}

	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(s.th.Material, &s.stackList).Layout(gtx, len(slots), func(gtx layout.Context, i int) layout.Dimensions {
			slot := slots[i]
			row := fmt.Sprintf("[rsp+0x%02x]  0x%016X", slot.Offset, slot.Value)
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionStack, font.Normal, row)
				if i == 0 {
					l.Color = p.Accent
				} else {
					l.Color = p.Text
				}
				return l.Layout(gtx)
			})
		})
	})
}

func (s *Shell) layoutConsole(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	badgeFg := p.TextMuted
	switch snap.StatusKind {
	case "ok":
		badgeFg = p.Success
	case "warn":
		badgeFg = p.Warning
	case "err":
		badgeFg = p.Danger
	}

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Background{}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							components.FillRect(gtx, p.HeaderBg)
							return layout.Dimensions{Size: gtx.Constraints.Min}
						},
						func(gtx layout.Context) layout.Dimensions {
							gtx = fullWidth(gtx)
							return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										l := s.th.Label(config.SectionConsole, font.Bold, "CONSOLE & DIAGNOSTICS")
										l.Color = p.TextMuted
										return l.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.Pill(gtx, s.th, config.SectionConsole, snap.StatusText, p.PanelBg, badgeFg)
									}),
									layout.Flexed(1, flexSpacer),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.CompactButton(gtx, s.th, config.SectionConsole, &s.btnClearLogs, "Clear", p.TextMuted, false)
									}),
								)
							})
						},
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return material.List(s.th.Material, &s.consoleList).Layout(gtx, len(snap.Logs), func(gtx layout.Context, i int) layout.Dimensions {
							line := snap.Logs[i]
							l := s.th.Label(config.SectionConsole, font.Normal, line)
							switch {
							case strings.HasPrefix(line, "stdout │"):
								l.Color = p.Success
							case strings.HasPrefix(line, "stderr │"), strings.Contains(line, "ERROR"):
								l.Color = p.Danger
							case strings.HasPrefix(line, "[debug]"), strings.HasPrefix(line, "[config]"):
								l.Color = p.Warning
							default:
								l.Color = p.Text
							}
							return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
						})
					})
				}),
			)
		},
	)
}

func (s *Shell) layoutStatusBar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	line, col := s.editor.CaretPos()

	binInfo := "ELF64: —"
	if snap.BinarySize > 0 {
		binInfo = fmt.Sprintf("ELF64: %d B", snap.BinarySize)
	}

	left := fmt.Sprintf("Ln %d, Col %d  │  %s  │  %s", line+1, col+1, strings.ToUpper(string(snap.Assembler)), binInfo)
	right := fmt.Sprintf("Scale %.0f%%  │  %s", s.th.UIScale*100, p.Name)

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.HeaderBg)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Normal, left)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Normal, right)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
				)
			})
		},
	)
}

// fullWidth sets Min.X to Max.X when bounded so horizontal flex rows inside
// layout.Background span the full available width instead of collapsing.
func fullWidth(gtx layout.Context) layout.Context {
	if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < math.MaxInt/2 {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
	}
	return gtx
}

// flexSpacer is a horizontal spacer for layout.Flexed(1, ...) that preserves
// its allocated minimum width so layout.Background never centers the row.
func flexSpacer(gtx layout.Context) layout.Dimensions {
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
}
