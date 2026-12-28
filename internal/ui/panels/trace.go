package panels

import (
	"fmt"
	"image/color"
	"strconv"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// openTrace shows the Trace tab for the caret's line, ready to type columns. On
// the line already traced, the fields show that trace; otherwise they keep what
// they held, since the same columns often suit the next line too.
func (s *Shell) openTrace(gtx layout.Context, snap app.StateSnapshot) {
	line0, _ := s.editor.CaretPos()
	s.traceDoc, s.traceLine, s.traceErr = s.loadedTabID, line0+1, ""
	if spec := snap.Trace.Spec; snap.Trace.ID != 0 && spec.DocID == s.traceDoc && spec.Line == s.traceLine {
		s.traceCols.SetText(spec.Columns)
		s.traceCond.SetText(spec.Condition)
		s.traceSkip.SetText("")
		if spec.Skip > 0 {
			s.traceSkip.SetText(strconv.Itoa(spec.Skip))
		}
	}
	s.activeInspectorTab = inspectorTabTrace
	s.lastPanel = panelInspector
	gtx.Execute(key.FocusCmd{Tag: &s.traceCols})
}

// traceTarget is the line the fields apply to: the one chosen since the trace
// was last set, else the trace's own.
func (s *Shell) traceTarget(snap app.StateSnapshot) (docID string, line int) {
	if s.traceDoc != "" {
		return s.traceDoc, s.traceLine
	}
	return snap.Trace.Spec.DocID, snap.Trace.Spec.Line
}

// traceWhere describes traceTarget, or is "" when no line was chosen.
func (s *Shell) traceWhere(snap app.StateSnapshot) string {
	docID, line := s.traceTarget(snap)
	if docID == "" {
		return ""
	}
	return fmt.Sprintf("%s:%d · values just before the line runs", tabTitleByID(snap, docID), line)
}

func (s *Shell) setTrace(snap app.StateSnapshot) {
	docID, line := s.traceTarget(snap)
	// The field takes digits only. A number too large for an int becomes the
	// largest one, which TraceLine refuses.
	skip, _ := strconv.Atoi(s.traceSkip.Text())
	err := s.ctrl.TraceLine(s.editor.Text(), s.loadedTabID, app.TraceSpec{
		DocID: docID, Line: line, Columns: s.traceCols.Text(), Condition: s.traceCond.Text(), Skip: skip,
	})
	if err != nil {
		s.traceErr = err.Error()
		return
	}
	s.traceDoc, s.traceErr = "", ""
}

func (s *Shell) clearTrace() {
	s.ctrl.ClearTrace()
	s.traceDoc, s.traceErr = "", ""
}

// traceStatus says how many rows the table has, and why there may be no more. It
// names the traced line while the fields are set to another one.
func (s *Shell) traceStatus(snap app.StateSnapshot) string {
	t := snap.Trace
	where := ""
	if docID, line := s.traceTarget(snap); docID != t.Spec.DocID || line != t.Spec.Line {
		where = fmt.Sprintf("%s:%d · ", tabTitleByID(snap, t.Spec.DocID), t.Spec.Line)
	}
	switch n := len(t.Rows); {
	case t.Full:
		return fmt.Sprintf("%sFirst %d rows. Raise Skip or set a condition to see later ones.", where, n)
	case n == 0 && t.Spec.Condition != "":
		return where + "No rows yet. A row is added each time the line is reached and the condition is true."
	case n == 0:
		return where + "No rows yet. A row is added each time the line is reached."
	case n == 1:
		return where + "1 row"
	default:
		return fmt.Sprintf("%s%d rows", where, n)
	}
}

// layoutTrace renders the Trace tab: the traced line, the column, skip and
// condition fields, and one table row per pass over the line, oldest first.
func (s *Shell) layoutTrace(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	submit := s.btnTraceSet.Clicked(gtx)
	for _, ed := range [...]*widget.Editor{&s.traceCols, &s.traceSkip, &s.traceCond} {
		for {
			ev, ok := ed.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				submit = true
			}
		}
	}
	if s.btnTraceClear.Clicked(gtx) {
		s.clearTrace()
		snap = s.ctrl.Snapshot()
	} else if submit {
		s.setTrace(snap)
		// With the old snapshot the fields would vanish for this frame, and the
		// focused one would lose the keyboard.
		snap = s.ctrl.Snapshot()
	}

	muted := func(gtx layout.Context, text string) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionStack, font.Normal, text)
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}
	where := s.traceWhere(snap)
	if where == "" {
		return muted(gtx, "Put the caret on a line and choose Trace This Line… to see registers and memory each time it runs.")
	}
	t := snap.Trace
	problem := s.traceErr
	if problem == "" {
		problem = t.Err
	}
	gap := layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout)
	list := material.List(s.th.Material, &s.traceList)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return muted(gtx, where) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.TextField(gtx, s.th, config.SectionStack, &s.traceCols, "rcx, rax, [rsi], ZF")
					}),
					gap,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionStack, font.Normal, "Skip")
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					gap,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(56)))
						return components.TextField(gtx, s.th, config.SectionStack, &s.traceSkip, "0")
					}),
					gap,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionStack, &s.btnTraceSet, "Trace", p.Accent, false)
					}),
					gap,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionStack, &s.btnTraceClear, "Clear", p.Text, false)
					}),
					gap,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionStack, &s.btnTraceFormat, snap.RegisterFormat.String(), p.Accent, false)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionStack, font.Normal, "Only if")
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					gap,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.TextField(gtx, s.th, config.SectionStack, &s.traceCond, "every pass, or a condition such as $rcx < 10")
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if problem == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.IconLabel(gtx, s.th, config.SectionStack, font.Normal, components.IconClose, problem, p.Danger)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if t.ID == 0 {
				return layout.Dimensions{}
			}
			return muted(gtx, s.traceStatus(snap))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if len(t.Rows) == 0 {
				return layout.Dimensions{}
			}
			// The list keeps this width free for its scrollbar.
			return layout.Inset{Right: list.Width()}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return s.layoutTraceRow(gtx, len(t.Columns), p.HeaderBg, font.Bold, "Hit", func(i int) string { return t.Columns[i].Text })
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return list.Layout(gtx, len(t.Rows), func(gtx layout.Context, i int) layout.Dimensions {
				bg := p.PanelBg
				if snap.ZebraRows && i%2 == 1 {
					bg = p.HeaderBg
				}
				row := t.Rows[i]
				return s.layoutTraceRow(gtx, len(t.Columns), bg, font.Normal, strconv.Itoa(row.Hit), func(c int) string {
					return t.Cell(row, c, snap.RegisterFormat)
				})
			})
		}),
	)
}

// layoutTraceRow draws one line of the table: hit, then n cells of equal width.
// A cell too long for its column ends in an ellipsis.
func (s *Shell) layoutTraceRow(gtx layout.Context, n int, bg color.NRGBA, weight font.Weight, hit string, cell func(i int) string) layout.Dimensions {
	text := func(gtx layout.Context, v string) layout.Dimensions {
		l := s.th.Label(config.SectionStack, weight, v)
		l.Color = s.th.Palette.Text
		l.MaxLines = 1
		return l.Layout(gtx)
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, bg) },
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				var cells [debug.MaxTraceValues + 1]layout.FlexChild
				cells[0] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					// Wide enough for the largest hit of a trace that skips none.
					gtx.Constraints.Min.X = gtx.Dp(unit.Dp(48))
					return text(gtx, hit)
				})
				for i := range n {
					cells[i+1] = layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return text(gtx, cell(i))
						})
					})
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, cells[:n+1]...)
			})
		},
	)
}
