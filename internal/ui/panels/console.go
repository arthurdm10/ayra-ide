package panels

import (
	"errors"
	"fmt"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type consoleTab uint8

const (
	consoleTabLogs consoleTab = iota
	consoleTabRefs
)

type consoleFilter uint8

const (
	consoleFilterAll consoleFilter = iota
	consoleFilterIO
	consoleFilterDebug
	consoleFilterErrors
)

type consoleFilterCache struct {
	filter   consoleFilter
	logLen   int
	firstLog string
	lastLog  string
	diagVer  uint64
	diagIdx  map[int]int
	indices  []int
	valid    bool
}

func consoleLineMatches(line string, isDiag bool, filter consoleFilter) bool {
	switch filter {
	case consoleFilterIO:
		return strings.HasPrefix(line, "│ ")
	case consoleFilterDebug:
		return strings.HasPrefix(line, "[step]") ||
			strings.HasPrefix(line, "(gdb) ") ||
			strings.HasPrefix(line, "[debug]") ||
			strings.HasPrefix(line, "[gdb]") ||
			strings.HasPrefix(line, "[rr]") ||
			strings.HasPrefix(line, "[trace]") ||
			strings.HasPrefix(line, "[watch]") ||
			strings.HasPrefix(line, "[guard]")
	case consoleFilterErrors:
		return isDiag || strings.Contains(line, "ERROR") || strings.Contains(line, "error:") || strings.HasPrefix(line, "[error]")
	default:
		return true
	}
}

func (c *consoleFilterCache) sync(snap app.StateSnapshot, filter consoleFilter) {
	n := len(snap.Logs)
	var first, last string
	if n > 0 {
		first, last = snap.Logs[0], snap.Logs[n-1]
	}
	if c.valid && c.filter == filter && c.logLen == n && c.firstLog == first && c.lastLog == last && c.diagVer == snap.DiagVersion {
		return
	}
	c.valid = true
	c.filter, c.logLen, c.firstLog, c.lastLog, c.diagVer = filter, n, first, last, snap.DiagVersion
	c.diagIdx = diagRowIndex(snap)
	c.indices = c.indices[:0]
	if filter == consoleFilterAll {
		return
	}
	for i, line := range snap.Logs {
		_, isDiag := c.diagIdx[i]
		if consoleLineMatches(line, isDiag, filter) {
			c.indices = append(c.indices, i)
		}
	}
}

func (s *Shell) consoleInputShown(gtx layout.Context, snap app.StateSnapshot) bool {
	return consoleInputEnabled(snap) || s.consoleInputPinned || s.gdbConsoleMode || gtx.Focused(&s.consoleInput)
}

func (s *Shell) layoutConsole(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette

	if s.btnConsoleTabLogs.Clicked(gtx) {
		s.activeConsoleTab = consoleTabLogs
	}
	if s.btnConsoleTabRefs.Clicked(gtx) {
		s.activeConsoleTab = consoleTabRefs
	}
	if s.btnFilterAll.Clicked(gtx) {
		s.consoleFilter = consoleFilterAll
		s.activeConsoleTab = consoleTabLogs
	}
	if s.btnFilterIO.Clicked(gtx) {
		s.consoleFilter = consoleFilterIO
		s.activeConsoleTab = consoleTabLogs
	}
	if s.btnFilterDebug.Clicked(gtx) {
		s.consoleFilter = consoleFilterDebug
		s.activeConsoleTab = consoleTabLogs
	}
	if s.btnFilterErrors.Clicked(gtx) {
		s.consoleFilter = consoleFilterErrors
		s.activeConsoleTab = consoleTabLogs
	}
	if s.btnConsoleInputToggle.Clicked(gtx) {
		if consoleInputEnabled(snap) {
			gtx.Execute(key.FocusCmd{Tag: &s.consoleInput})
		} else {
			s.consoleInputPinned = !s.consoleInputPinned
			if !s.consoleInputPinned {
				s.gdbConsoleMode = false
			}
		}
	}
	showInput := s.consoleInputShown(gtx, snap)
	refsLabel := fmt.Sprintf("References (%d)", len(snap.References))

	filterChip := func(btn *widget.Clickable, label string, f consoleFilter) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			active := s.consoleFilter == f
			accent := p.TextMuted
			if active {
				accent = p.Accent
			}
			return components.CompactButton(gtx, s.th, config.SectionConsole, btn, label, accent, active)
		})
	}

	var children []layout.FlexChild
	children = append(children,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Background{}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					return fillMinRect(gtx, p.HeaderBg)
				},
				func(gtx layout.Context) layout.Dimensions {
					gtx = fullWidth(gtx)
					return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						var hdrBuf [20]layout.FlexChild
						hdr := hdrBuf[:0]
						hdr = append(hdr,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionConsole, &s.btnConsoleTabLogs, "Console", p.Accent, s.activeConsoleTab == consoleTabLogs)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionConsole, &s.btnConsoleTabRefs, refsLabel, p.Accent, s.activeConsoleTab == consoleTabRefs)
							}),
						)
						if s.activeConsoleTab == consoleTabLogs {
							hdr = append(hdr,
								layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Max.Y = gtx.Dp(unit.Dp(18))
									return components.VDivider(gtx, p.Border)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
								filterChip(&s.btnFilterAll, "All logs", consoleFilterAll),
								layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
								filterChip(&s.btnFilterIO, "Program I/O", consoleFilterIO),
								layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
								filterChip(&s.btnFilterDebug, "Debugger", consoleFilterDebug),
								layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
								filterChip(&s.btnFilterErrors, "Errors", consoleFilterErrors),
							)
						}
						inputAccent := p.TextMuted
						if showInput {
							inputAccent = p.Accent
						}
						hdr = append(hdr,
							layout.Flexed(1, flexSpacer),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionConsole, &s.btnConsoleInputToggle, "Input", inputAccent, showInput)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionConsole, &s.btnClearLogs, "Clear", p.TextMuted, false)
							}),
						)
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, hdr...)
					})
				},
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if s.activeConsoleTab == consoleTabRefs {
				return s.layoutReferencesList(gtx, snap)
			}
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				s.consoleCache.sync(snap, s.consoleFilter)
				filtered := s.consoleFilter != consoleFilterAll
				count := len(snap.Logs)
				if filtered {
					count = len(s.consoleCache.indices)
				}
				if filtered && count == 0 && len(snap.Logs) > 0 {
					l := s.th.Label(config.SectionConsole, font.Normal, "No matching console entries.")
					l.Color = p.TextMuted
					return l.Layout(gtx)
				}
				// Follow new output while the last frame ended at the bottom;
				// a reader scrolled up keeps their place. Not ScrollToEnd:
				// it bottom-aligns a log shorter than the pane.
				if count > 0 && !s.consoleList.Position.BeforeEnd {
					s.consoleList.ScrollTo(count - 1)
				}
				for len(s.diagRows) < len(snap.Diagnostics) {
					s.diagRows = append(s.diagRows, widget.Clickable{})
				}
				diagIdxByLog := s.consoleCache.diagIdx
				return material.List(s.th.Material, &s.consoleList).Layout(gtx, count, func(gtx layout.Context, i int) layout.Dimensions {
					logIdx := i
					if filtered {
						logIdx = s.consoleCache.indices[i]
					}
					line := snap.Logs[logIdx]
					if di, ok := diagIdxByLog[logIdx]; ok {
						d := snap.Diagnostics[di]
						fg := p.Danger
						if d.Severity == toolchain.SeverityWarning {
							fg = p.Warning
						}
						l := s.th.Label(config.SectionConsole, font.Normal, line)
						l.Color = fg
						if d.DocID == "" {
							return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
						}
						btn := &s.diagRows[di]
						return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Background{}.Layout(gtx,
									func(gtx layout.Context) layout.Dimensions {
										sz := gtx.Constraints.Min
										if gtx.Focused(btn) {
											strokeInsetRect(gtx.Ops, sz, max(gtx.Dp(s.th.FocusRingWidth), 1), p.FocusRing)
										}
										defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
										pointer.CursorPointer.Add(gtx.Ops)
										return layout.Dimensions{Size: sz}
									},
									l.Layout,
								)
							})
						})
					}
					l := s.th.Label(config.SectionConsole, font.Normal, line)
					switch {
					case strings.HasPrefix(line, "│ "):
						l.Color = p.Success
					case strings.HasPrefix(line, "[step]"):
						l.Color = p.Accent
					case strings.HasPrefix(line, "(gdb) "):
						l.Color = p.Directive
					case strings.Contains(line, "ERROR"):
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
	if showInput {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.HDivider(gtx, p.Border)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.layoutConsoleInput(gtx, snap)
			}),
		)
	}

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		},
	)
}

// consoleInputEnabled reports whether a program's terminal exists to type
// into: a Run executing, a run being recorded, or a launched debug session.
// DebugStarting has none otherwise, so a typed line would be lost.
func consoleInputEnabled(snap app.StateSnapshot) bool {
	return snap.ProgramRunning || snap.DebugState == app.DebugStopped || snap.DebugState == app.DebugRunning
}

// layoutConsoleInput draws the stdin row of the running program. Enter sends
// the line, Ctrl+D sends EOF, and Escape (see handleShortcuts) returns focus
// to the code editor. The pty echoes typed input, so nothing is echoed here.
func (s *Shell) layoutConsoleInput(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	gdbActive := snap.DebugState == app.DebugStopped || snap.DebugState == app.DebugRunning
	enabled := consoleInputEnabled(snap)
	hint := "stdin — Enter sends, Ctrl+D sends EOF"
	if s.gdbConsoleMode {
		enabled = gdbActive
		hint = "(gdb) command — Enter sends"
		if !enabled {
			hint = "Start Debug to run GDB commands"
		}
	} else if !enabled {
		hint = "Run or Debug a program to type input"
	}

	inputGtx := gtx
	if !enabled {
		inputGtx = gtx.Disabled()
	}
	for {
		ev, ok := s.consoleInput.Update(inputGtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			text := s.consoleInput.Text()
			if s.gdbConsoleMode {
				if err := s.ctrl.SendGDBCommand(text); err != nil {
					s.ctrl.AppendLog("[gdb] " + err.Error())
				}
			} else {
				s.sendConsole(s.ctrl.SendConsoleInput(text))
			}
			s.consoleInput.SetText("")
		}
	}
	if !s.gdbConsoleMode {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: &s.consoleInput, Name: "D", Required: key.ModCtrl})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				s.sendConsole(s.ctrl.SendConsoleEOF())
			}
		}
	}

	modeLabel := "stdin"
	modeColor := p.TextMuted
	if s.gdbConsoleMode {
		modeLabel = "(gdb)"
		modeColor = p.Accent
	}
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, s.th, config.SectionConsole, &s.btnConsoleMode, modeLabel, modeColor, s.gdbConsoleMode)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				dims := components.TextField(inputGtx, s.th, config.SectionConsole, &s.consoleInput, hint)
				if s.focusConsoleInput {
					s.focusConsoleInput = false
					gtx.Execute(key.FocusCmd{Tag: &s.consoleInput})
				}
				return dims
			}),
		)
	})
}

// sendConsole logs a failed console write; a program that ended in the
// meantime is not an error worth reporting.
func (s *Shell) sendConsole(err error) {
	if err != nil && !errors.Is(err, app.ErrNoProgram) {
		s.ctrl.AppendLog("[console] " + err.Error())
	}
}

func (s *Shell) layoutReferencesList(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if len(snap.References) == 0 {
			msg := "No references. Place caret on a symbol and run " + s.keyLabel("Find References", app.CmdFindReferences) + "."
			if snap.RefSymbol != "" {
				msg = fmt.Sprintf("No references found for %s.", snap.RefSymbol)
			}
			l := s.th.Label(config.SectionConsole, font.Normal, msg)
			l.Color = p.TextMuted
			return l.Layout(gtx)
		}
		for len(s.refRows) < len(snap.References) {
			s.refRows = append(s.refRows, widget.Clickable{})
		}
		for i, ref := range snap.References {
			if s.refRows[i].Clicked(gtx) {
				s.ctrl.RevealLocation(ref.DocID, ref.Line, ref.Col)
			}
		}
		s.refList.Axis = layout.Vertical
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				hdr := s.th.Label(config.SectionConsole, font.Bold, fmt.Sprintf("References to %s (%d)", snap.RefSymbol, len(snap.References)))
				hdr.Color = p.Text
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, hdr.Layout)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return material.List(s.th.Material, &s.refList).Layout(gtx, len(snap.References), func(gtx layout.Context, i int) layout.Dimensions {
					ref := snap.References[i]
					btn := &s.refRows[i]
					loc := fmt.Sprintf("%s:%d:%d", ref.DocID, ref.Line, ref.Col)
					return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							children := []layout.FlexChild{
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(config.SectionConsole, font.SemiBold, loc)
									l.Color = p.Accent
									return l.Layout(gtx)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							}
							if ref.IsDef {
								children = append(children,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										l := s.th.Label(config.SectionConsole, font.SemiBold, "[def]")
										l.Color = p.Label
										return l.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								)
							}
							children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								l := s.th.Label(config.SectionConsole, font.Normal, ref.LineText)
								l.Color = p.Text
								l.MaxLines = 1
								return l.Layout(gtx)
							}))
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
						})
					})
				})
			}),
		)
	})
}
