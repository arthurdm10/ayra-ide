package panels

import (
	"fmt"
	"image/color"
	"io"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// LearnPanel renders the Explorer's Learn tab: the lesson catalog and the
// active step view with prose/code blocks, objectives, hints, test verdicts,
// sources, and two-press reset confirmation.
type LearnPanel struct {
	list        widget.List
	showCatalog bool
	page        learnPage
	catalogPos  layout.Position // where the lesson list was when a lesson opened

	resetArmed      bool
	resetLessonName string
	resetStep       int
	revealReset     bool // scroll to the confirmation in the next layout
	resetShown      bool // the last layout drew all of the reset button's row

	btnBackToFolder widget.Clickable
	btnGAS          widget.Clickable
	btnNASM         widget.Clickable
	btnLessons      widget.Clickable
	btnRunTests     widget.Clickable
	btnHint         widget.Clickable
	btnSolution     widget.Clickable
	btnReset        widget.Clickable
	btnPrev         widget.Clickable
	btnNext         widget.Clickable
	cardBtns        []widget.Clickable
	copyBtns        []widget.Clickable

	predInput       widget.Editor
	predObjID       string
	predErr         string
	btnPredTaken    widget.Clickable
	btnPredNotTaken widget.Clickable
	btnPredSubmit   widget.Clickable
}

// learnPage names what the panel shows: a step of a lesson, or the lesson list
// when it is zero.
type learnPage struct {
	lesson string
	step   int
}

// showPage starts a page other than the last one at its top. The lesson list
// goes back to where it was.
func (lp *LearnPanel) showPage(page learnPage) {
	if page == lp.page {
		return
	}
	if lp.page == (learnPage{}) {
		lp.catalogPos = lp.list.Position
	}
	lp.page = page
	lp.list.Position = layout.Position{}
	if page == (learnPage{}) {
		lp.list.Position = lp.catalogPos
	}
}

// OpenLearn switches the Explorer sidebar to the Learn tab.
func (e *ExplorerPanel) OpenLearn() {
	e.activeTab = explorerTabLearn
}

func (lp *LearnPanel) requestReset(ctrl *app.Controller, snap app.StateSnapshot) {
	if snap.Tutorial == nil || snap.Tutorial.Active == nil {
		return
	}
	active := snap.Tutorial.Active
	if !lp.resetArmed || lp.resetLessonName != active.Title || lp.resetStep != active.Step {
		lp.resetArmed = true
		lp.resetLessonName = active.Title
		lp.resetStep = active.Step
		return
	}
	lp.resetArmed = false
	ctrl.LessonReset()
}

func (lp *LearnPanel) syncResetGuard(active *app.LessonView) {
	if !lp.resetArmed {
		return
	}
	if active == nil || lp.resetLessonName != active.Title || lp.resetStep != active.Step {
		lp.resetArmed = false
	}
}

func (lp *LearnPanel) layout(gtx layout.Context, ctrl *app.Controller, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	lp.list.Axis = layout.Vertical

	if snap.Tutorial == nil {
		return layout.Inset{Top: unit.Dp(12), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := th.Label(config.SectionWorkspace, font.Normal, "Loading lessons…")
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}
	if snap.Tutorial.LoadError {
		return layout.Inset{Top: unit.Dp(12), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := th.Label(config.SectionWorkspace, font.Normal, "Lessons could not be loaded; see the Console.")
			l.Color = p.Danger
			return l.Layout(gtx)
		})
	}

	lp.syncResetGuard(snap.Tutorial.Active)
	if snap.Tutorial.Active == nil || lp.showCatalog {
		lp.showPage(learnPage{})
		return lp.layoutCatalog(gtx, ctrl, th, snap)
	}
	lp.showPage(learnPage{lesson: snap.Tutorial.Active.Title, step: snap.Tutorial.Active.Step})
	return lp.layoutActive(gtx, ctrl, th, snap)
}

func (lp *LearnPanel) layoutCatalog(gtx layout.Context, ctrl *app.Controller, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	ts := snap.Tutorial

	if lp.btnBackToFolder.Clicked(gtx) {
		ctrl.LessonReturn()
	}
	if lp.btnGAS.Clicked(gtx) {
		ctrl.SetLessonSyntax("gas")
	}
	if lp.btnNASM.Clicked(gtx) {
		ctrl.SetLessonSyntax("nasm")
	}

	for len(lp.cardBtns) < len(ts.Catalog) {
		lp.cardBtns = append(lp.cardBtns, widget.Clickable{})
	}
	for i, card := range ts.Catalog {
		if lp.cardBtns[i].Clicked(gtx) {
			lp.showCatalog = false
			ctrl.StartLesson(card.PackID, card.ID, card.Syntax)
		}
	}

	var rows []layout.Widget
	if ts.ReturnTo != "" {
		retLabel := "Back to " + ts.ReturnTo
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = 0
				return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnBackToFolder, retLabel, p.Accent, false)
			})
		})
	}
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return lp.layoutSyntaxChoice(gtx, th, ts.Syntax)
	})
	for i := range ts.Catalog {
		card := ts.Catalog[i]
		btn := &lp.cardBtns[i]
		if heading := packHeading(ts.Catalog, i); heading != "" {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return layoutPackHeading(gtx, th, heading)
			})
		}
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return lp.layoutCatalogCard(gtx, th, card, btn)
		})
	}

	return lp.layoutRowList(gtx, th, rows)
}

// layoutSyntaxChoice draws the assembler whose version of the lessons the cards
// below it open.
func (lp *LearnPanel) layoutSyntaxChoice(gtx layout.Context, th *uitheme.ResolvedTheme, syntax string) layout.Dimensions {
	p := th.Palette
	return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionWorkspace, font.Normal, "Assembler")
				l.Color = p.TextMuted
				return l.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnGAS, "GAS", p.Accent, syntax == "gas")
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnNASM, "NASM", p.Accent, syntax == "nasm")
			}),
		)
	})
}

// packHeading returns the pack title to draw above catalog[i], or "" when the
// lesson before it is in the same pack.
func packHeading(catalog []app.LessonSummary, i int) string {
	if i > 0 && catalog[i-1].PackID == catalog[i].PackID {
		return ""
	}
	return catalog[i].PackTitle
}

func layoutPackHeading(gtx layout.Context, th *uitheme.ResolvedTheme, title string) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := th.Label(config.SectionWorkspace, font.Bold, title)
		l.Color = th.Palette.TextMuted
		return l.Layout(gtx)
	})
}

func (lp *LearnPanel) layoutCatalogCard(gtx layout.Context, th *uitheme.ResolvedTheme, card app.LessonSummary, btn *widget.Clickable) layout.Dimensions {
	p := th.Palette
	actionLabel := "Start"
	if card.Started {
		actionLabel = "Continue"
	}
	statusBadge := ""
	statusColor := p.TextMuted
	switch {
	case card.Completed:
		statusBadge = "Completed"
		statusColor = p.Success
	case card.Started:
		statusBadge = "In progress"
		statusColor = p.Accent
	}
	meta := card.Difficulty + " · " + strings.ToUpper(card.Syntax)

	return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				dims := fillMinRect(gtx, p.Bg)
				strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(1), 1), p.Border)
				return dims
			},
			func(gtx layout.Context) layout.Dimensions {
				gtx = fullWidth(gtx)
				return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Bold, card.Title)
							l.Color = p.Text
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Normal, meta)
							l.Color = p.TextMuted
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Normal, card.Summary)
							l.Color = p.Text
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, th, config.SectionWorkspace, btn, actionLabel, p.Accent, card.Started)
								}),
								layout.Flexed(1, flexSpacer),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if statusBadge == "" {
										return layout.Dimensions{}
									}
									if card.Completed {
										return components.IconLabel(gtx, th, config.SectionWorkspace, font.Normal, components.IconCheck, statusBadge, statusColor)
									}
									l := th.Label(config.SectionWorkspace, font.Normal, statusBadge)
									l.Color = statusColor
									return l.Layout(gtx)
								}),
							)
						}),
					)
				})
			},
		)
	})
}

func (lp *LearnPanel) layoutActive(gtx layout.Context, ctrl *app.Controller, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	active := snap.Tutorial.Active

	if lp.btnLessons.Clicked(gtx) {
		lp.resetArmed = false
		lp.showCatalog = true
		return lp.layoutCatalog(gtx, ctrl, th, snap)
	}
	if lp.btnRunTests.Clicked(gtx) {
		ctrl.RunTestcases("")
	}
	if lp.btnHint.Clicked(gtx) {
		ctrl.LessonRevealHint()
	}
	if lp.btnSolution.Clicked(gtx) {
		ctrl.LessonShowSolution()
	}
	if lp.btnReset.Clicked(gtx) {
		lp.requestReset(ctrl, snap)
	}
	if lp.btnPrev.Clicked(gtx) {
		lp.resetArmed = false
		ctrl.LessonGoto(active.Step - 1)
	}
	if lp.btnNext.Clicked(gtx) {
		lp.resetArmed = false
		ctrl.LessonGoto(active.Step + 1)
	}

	for len(lp.copyBtns) < len(active.Sources) {
		lp.copyBtns = append(lp.copyBtns, widget.Clickable{})
	}
	for i, src := range active.Sources {
		if lp.copyBtns[i].Clicked(gtx) {
			gtx.Execute(clipboard.WriteCmd{
				Type: "text/plain",
				Data: io.NopCloser(strings.NewReader(src.URL)),
			})
		}
	}

	var rows []layout.Widget

	// Header row
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnLessons, "Lessons", p.TextMuted, false)
						}),
						layout.Flexed(1, flexSpacer),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Normal, fmt.Sprintf("Step %d / %d", active.Step+1, active.Steps))
							l.Color = p.TextMuted
							return l.Layout(gtx)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := th.Label(config.SectionWorkspace, font.Bold, active.Title)
					l.Color = p.Text
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := th.Label(config.SectionWorkspace, font.SemiBold, active.StepTitle)
					l.Color = p.Accent
					return l.Layout(gtx)
				}),
			)
		})
	})

	// Body blocks
	for _, blk := range active.Body {
		b := blk
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layoutBodyBlock(gtx, th, b)
		})
	}

	// Prediction prompt (when active on this step)
	if pr := active.Prediction; pr != nil {
		if lp.predObjID != pr.ObjectiveID {
			lp.predObjID = pr.ObjectiveID
			lp.predErr = ""
			lp.predInput.SingleLine = true
			lp.predInput.Submit = true
			lp.predInput.SetText("")
		}
		if pr.State == app.PredictionAsk {
			if pr.Branch {
				if lp.btnPredTaken.Clicked(gtx) {
					if err := ctrl.LessonAnswer(pr.ObjectiveID, "taken"); err != nil {
						lp.predErr = err.Error()
					} else {
						lp.predErr = ""
					}
				}
				if lp.btnPredNotTaken.Clicked(gtx) {
					if err := ctrl.LessonAnswer(pr.ObjectiveID, "not taken"); err != nil {
						lp.predErr = err.Error()
					} else {
						lp.predErr = ""
					}
				}
			} else {
				submit := false
				for {
					ev, ok := lp.predInput.Update(gtx)
					if !ok {
						break
					}
					if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
						submit = true
					}
				}
				if lp.btnPredSubmit.Clicked(gtx) {
					submit = true
				}
				if submit {
					if err := ctrl.LessonAnswer(pr.ObjectiveID, lp.predInput.Text()); err != nil {
						lp.predErr = err.Error()
					} else {
						lp.predErr = ""
						lp.predInput.SetText("")
					}
				}
			}
		}
		pred := *pr
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return lp.layoutPredictionPrompt(gtx, th, pred)
		})
	} else {
		lp.predObjID = ""
		lp.predErr = ""
	}

	// Objectives checklist
	if len(active.Objectives) > 0 {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionWorkspace, font.Bold, "Objectives")
				l.Color = p.Text
				return l.Layout(gtx)
			})
		})
		for _, obj := range active.Objectives {
			o := obj
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return layoutObjectiveRow(gtx, th, o)
			})
		}
	}

	// Action buttons (Run Tests, Hint, Show Solution)
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnRunTests, "Run Tests", p.Success, false)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
			}
			if active.HintTotal > 0 {
				hintLabel := fmt.Sprintf("Hint (%d/%d)", len(active.Hints), active.HintTotal)
				children = append(children,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnHint, hintLabel, p.Warning, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				)
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnSolution, "Show Solution", p.TextMuted, false)
			}))
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		})
	})

	// Revealed hints
	for i, h := range active.Hints {
		idx := i + 1
		text := h
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layoutBorderedBox(gtx, th, config.SectionWorkspace, fmt.Sprintf("Hint %d: %s", idx, text), p.Warning)
			})
		})
	}

	// Latest test run verdicts
	if snap.Tests != nil {
		tr := snap.Tests
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			color := p.Danger
			if tr.Total > 0 && tr.Passed == tr.Total {
				color = p.Success
			}
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionWorkspace, font.SemiBold, fmt.Sprintf("Tests: %d/%d passed", tr.Passed, tr.Total))
				l.Color = color
				return l.Layout(gtx)
			})
		})
		for _, res := range tr.Results {
			r := res
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				prefix := "PASS "
				fg := p.Success
				msg := prefix + r.Name
				if !r.Pass {
					prefix = "FAIL "
					fg = p.Danger
					detail := r.Diff
					if r.Err != "" {
						detail = r.Err
					}
					msg = prefix + r.Name
					if detail != "" {
						msg += ": " + detail
					}
				}
				l := th.Label(config.SectionWorkspace, font.Normal, msg)
				l.Color = fg
				return l.Layout(gtx)
			})
		}
	}

	// Prediction tally on final step
	if active.Step == active.Steps-1 && active.Predicted > 0 {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionWorkspace, font.SemiBold, fmt.Sprintf("Predictions right: %d / %d", active.PredictedRight, active.Predicted))
				l.Color = p.Text
				return l.Layout(gtx)
			})
		})
	}

	// Sources on the last step
	if len(active.Sources) > 0 {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionWorkspace, font.Bold, "Sources and further reading")
				l.Color = p.Text
				return l.Layout(gtx)
			})
		})
		for i := range active.Sources {
			src := active.Sources[i]
			copyBtn := &lp.copyBtns[i]
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.SemiBold, src.Title)
							l.Color = p.Text
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Normal, src.Author+" · "+src.License)
							l.Color = p.TextMuted
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionEditor, font.Normal, src.URL)
							l.Color = p.Accent
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = 0
							return components.CompactButton(gtx, th, config.SectionWorkspace, copyBtn, "Copy link", p.Accent, false)
						}),
					)
				})
			})
		}
	}

	// Footer navigation
	resetLabel := "Reset Lesson"
	if lp.resetArmed {
		resetLabel = "Press again to delete your changes"
	}
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnReset, resetLabel, p.Danger, lp.resetArmed)
				}),
				layout.Flexed(1, flexSpacer),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnPrev, "← Prev", p.TextMuted, false)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnNext, "Next →", p.Accent, active.Ready)
				}),
			)
		})
	})
	if lp.revealReset {
		lp.revealReset = false
		lp.list.ScrollTo(len(rows) - 1)
	}

	dims := lp.layoutRowList(gtx, th, rows)
	pos := lp.list.Position
	lp.resetShown = pos.First+pos.Count == len(rows) && pos.OffsetLast >= 0
	return dims
}

func (lp *LearnPanel) layoutRowList(gtx layout.Context, th *uitheme.ResolvedTheme, rows []layout.Widget) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(th.Material, &lp.list).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
			return rows[i](gtx)
		})
	})
}

func layoutBodyBlock(gtx layout.Context, th *uitheme.ResolvedTheme, blk tutorial.Block) layout.Dimensions {
	p := th.Palette
	if !blk.Code {
		return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := th.Label(config.SectionWorkspace, font.Normal, blk.Text)
			l.Color = p.Text
			return l.Layout(gtx)
		})
	}
	return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layoutBorderedBox(gtx, th, config.SectionEditor, blk.Text, p.Text)
	})
}

func layoutBorderedBox(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, text string, fg color.NRGBA) layout.Dimensions {
	p := th.Palette
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			dims := fillMinRect(gtx, p.PanelBg)
			strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(1), 1), p.Border)
			return dims
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(sec, font.Normal, text)
				l.Color = fg
				return l.Layout(gtx)
			})
		},
	)
}

func layoutObjectiveRow(gtx layout.Context, th *uitheme.ResolvedTheme, o app.ObjectiveView) layout.Dimensions {
	p := th.Palette
	fg := p.Text
	if o.Passed {
		fg = p.Success
	}
	label := o.Label
	if o.Optional {
		label += " (optional)"
	}
	return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						// One width for both signs, so the text stays put on passing.
						size := th.Section(config.SectionWorkspace).LineHeight
						if o.Passed {
							return components.Mark(gtx, components.IconCheck, size, fg, "Passed")
						}
						gtx.Constraints.Min.X = min(gtx.Sp(size), gtx.Constraints.Max.X)
						l := th.Label(config.SectionWorkspace, font.Bold, "○")
						l.Color = fg
						l.Alignment = text.Middle
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionWorkspace, font.Normal, label)
						l.Color = fg
						return l.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if o.Result == nil {
					return layout.Dimensions{}
				}
				summary := fmt.Sprintf("You predicted %s. Actual: %s",
					formatPrediction(o.Result.Answer, false), formatPrediction(o.Result.Actual, true))
				return layout.Inset{Left: unit.Dp(18), Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.SemiBold, summary)
							l.Color = p.Text
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if o.Explain == "" {
								return layout.Dimensions{}
							}
							l := th.Label(config.SectionWorkspace, font.Normal, o.Explain)
							l.Color = p.TextMuted
							return l.Layout(gtx)
						}),
					)
				})
			}),
		)
	})
}

// formatPrediction shows a stored prediction value as a signed number, so a
// typed -9 is not read back as 18446744073709551607. Text such as "taken" is
// returned as it is.
func formatPrediction(value string, withHex bool) string {
	v, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return value
	}
	if withHex {
		return fmt.Sprintf("%d (0x%x)", int64(v), v)
	}
	return strconv.FormatInt(int64(v), 10)
}

func (lp *LearnPanel) layoutPredictionPrompt(gtx layout.Context, th *uitheme.ResolvedTheme, pr app.PredictionView) layout.Dimensions {
	p := th.Palette
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				dims := fillMinRect(gtx, p.PanelBg)
				strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(1), 1), p.Accent)
				return dims
			},
			func(gtx layout.Context) layout.Dimensions {
				gtx = fullWidth(gtx)
				return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Bold, "Prediction")
							l.Color = p.Accent
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Normal, pr.Prompt)
							l.Color = p.Text
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							switch pr.State {
							case app.PredictionWaiting:
								l := th.Label(config.SectionWorkspace, font.Normal, "Predicted "+pr.Answer+" — waiting for reveal stop.")
								l.Color = p.TextMuted
								return l.Layout(gtx)
							case app.PredictionMissed:
								l := th.Label(config.SectionWorkspace, font.Normal, "Restart or reverse-step to answer first")
								l.Color = p.Warning
								return l.Layout(gtx)
							default:
								if pr.Branch {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnPredTaken, "Taken", p.Accent, false)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnPredNotTaken, "Not taken", p.Accent, false)
										}),
									)
								}
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										return components.TextField(gtx, th, config.SectionEditor, &lp.predInput, "decimal or 0x hex")
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnPredSubmit, "Submit", p.Accent, false)
									}),
								)
							}
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if lp.predErr == "" || pr.State != app.PredictionAsk {
								return layout.Dimensions{}
							}
							l := th.Label(config.SectionWorkspace, font.Normal, lp.predErr)
							l.Color = p.Danger
							return l.Layout(gtx)
						}),
					)
				})
			},
		)
	})
}
