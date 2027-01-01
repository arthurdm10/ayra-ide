package panels

import (
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/image/math/fixed"
)

// LearnPanel renders the Explorer's Learn tab: the lesson catalog and the
// active step view with prose/code blocks, objectives, hints, test verdicts,
// sources, and two-press confirmation of Reset Lesson and Show Solution.
type LearnPanel struct {
	list        widget.List
	showCatalog bool
	page        learnPage
	catalogPos  layout.Position // where the lesson list was when a lesson opened
	catalogPack string          // the pack open by default in that list
	revealPack  bool            // scroll to the pack open by default in the next layout

	armed       learnAction // pressed once, runs on the next press
	armedPage   learnPage   // where it was pressed
	revealReset bool        // scroll to the confirmation in the next layout
	resetShown  bool        // the last layout drew all of the reset button's row

	expanded     map[string]bool // packs the user opened or closed, by ID
	testsPage    learnPage       // the last step on display
	oldTests     *app.TestRun    // the test run from before that step
	openedSource bool            // Show Solution opened a tab; the main panel must show it
	sourceHidden bool            // the disassembly is in front of the active tab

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
	btnContinue     widget.Clickable
	btnOpenFile     widget.Clickable
	btnNextLesson   widget.Clickable // All Lessons after the last lesson
	packBtns        []widget.Clickable
	cardBtns        []widget.Clickable
	stepBtns        []widget.Clickable
	copyBtns        []widget.Clickable

	predInput       widget.Editor
	predObjID       string
	predErr         string
	btnPredTaken    widget.Clickable
	btnPredNotTaken widget.Clickable
	btnPredSubmit   widget.Clickable

	crumbPack       string
	crumbLesson     string
	crumbCatalogLen int
	crumbText       string
}

func (lp *LearnPanel) lessonCounterText(ts *app.TutorialState) string {
	if ts == nil || ts.Active == nil {
		return "Lesson"
	}
	if lp.crumbPack == ts.Active.PackID && lp.crumbLesson == ts.Active.ID && lp.crumbCatalogLen == len(ts.Catalog) && lp.crumbText != "" {
		return lp.crumbText
	}
	lp.crumbPack, lp.crumbLesson, lp.crumbCatalogLen = ts.Active.PackID, ts.Active.ID, len(ts.Catalog)
	idx := activeCard(ts)
	if idx < 0 {
		lp.crumbText = "Lesson"
	} else {
		lp.crumbText = fmt.Sprintf("Lesson %d/%d", idx+1, len(ts.Catalog))
	}
	return lp.crumbText
}

// learnPage names what the panel shows: a step of a lesson, or the lesson list
// when it is zero.
type learnPage struct {
	pack   string
	lesson string
	syntax string
	step   int
}

// learnAction is a button of the lesson that asks for a second press.
type learnAction uint8

const (
	actionNone learnAction = iota
	actionReset
	actionSolution
)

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

// confirm reports whether this press of action a is the second one on the same
// step. The first press only arms it.
func (lp *LearnPanel) confirm(a learnAction, active *app.LessonView) bool {
	page := pageOf(active)
	if lp.armed == a && lp.armedPage == page {
		lp.armed = actionNone
		return true
	}
	lp.armed, lp.armedPage = a, page
	return false
}

func (lp *LearnPanel) requestReset(ctrl *app.Controller, snap app.StateSnapshot) {
	if snap.Tutorial == nil || snap.Tutorial.Active == nil {
		return
	}
	if lp.confirm(actionReset, snap.Tutorial.Active) {
		ctrl.LessonReset()
	}
}

// pageOf returns the page that shows active, the lesson list without a lesson.
func pageOf(active *app.LessonView) learnPage {
	if active == nil {
		return learnPage{}
	}
	return learnPage{pack: active.PackID, lesson: active.ID, syntax: active.Syntax, step: active.Step}
}

// openLesson leaves the lesson list for a lesson.
func (lp *LearnPanel) openLesson(ctrl *app.Controller, l app.LessonLink) {
	lp.armed = actionNone
	lp.showCatalog = false
	ctrl.StartLesson(l.PackID, l.ID, l.Syntax)
}

func (lp *LearnPanel) gotoStep(ctrl *app.Controller, step int) {
	lp.armed = actionNone
	ctrl.LessonGoto(step)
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

	page := pageOf(snap.Tutorial.Active)
	if page != lp.armedPage {
		lp.armed = actionNone
	}
	if snap.Tutorial.Active == nil || lp.showCatalog {
		if lp.page != (learnPage{}) {
			// Other rows are there when another pack is open, so the old place is wrong.
			lp.revealPack = defaultPack(snap.Tutorial) != lp.catalogPack
		}
		lp.showPage(learnPage{})
		return lp.layoutCatalog(gtx, ctrl, th, snap)
	}
	if page != lp.testsPage {
		lp.testsPage, lp.oldTests = page, snap.Tests
	}
	lp.showPage(page)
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
			lp.openLesson(ctrl, app.LessonLink{PackID: card.PackID, ID: card.ID, Title: card.Title, Syntax: card.Syntax})
		}
	}
	current, inProgress := lessonInProgress(ts)
	if lp.btnContinue.Clicked(gtx) && inProgress {
		lp.openLesson(ctrl, current)
	}

	var rows []layout.Widget
	// One row for both: the way back can appear while a lesson is open, and must
	// not move the rows below it to other places in the list.
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if ts.ReturnTo == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = 0
					return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnBackToFolder, "Back to "+ts.ReturnTo, p.Accent, false)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return lp.layoutSyntaxChoice(gtx, th, ts.Syntax)
			}),
		)
	})
	for len(lp.packBtns) < len(ts.Catalog) { // at most one pack per lesson
		lp.packBtns = append(lp.packBtns, widget.Clickable{})
	}
	openPack := defaultPack(ts)
	lp.catalogPack = openPack
	for start, n := 0, 0; start < len(ts.Catalog); n++ {
		id, title := ts.Catalog[start].PackID, ts.Catalog[start].PackTitle
		end, completed := packEnd(ts.Catalog, start)
		btn := &lp.packBtns[n]
		expanded, chosen := lp.expanded[id]
		if !chosen {
			expanded = id == openPack
		}
		if btn.Clicked(gtx) {
			expanded = !expanded
			if lp.expanded == nil {
				lp.expanded = make(map[string]bool)
			}
			lp.expanded[id] = expanded
		}
		if lp.revealPack && id == openPack {
			lp.list.ScrollTo(len(rows))
		}
		total := end - start
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			count := fmt.Sprintf("%d / %d completed", completed, total)
			return layoutPackHeading(gtx, th, btn, title, count, expanded)
		})
		if expanded {
			for i := start; i < end; i++ {
				rows = append(rows, func(gtx layout.Context) layout.Dimensions {
					return lp.layoutCatalogCard(gtx, th, ts.Catalog[i], &lp.cardBtns[i])
				})
			}
		}
		start = end
	}
	lp.revealPack = false

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !inProgress {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = 0
				return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnContinue, "Continue: "+current.Title, p.Accent, true)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return lp.layoutRowList(gtx, th, rows)
		}),
	)
}

// activeCard returns the index of the open lesson in the catalog, or -1.
func activeCard(ts *app.TutorialState) int {
	if ts.Active == nil {
		return -1
	}
	return slices.IndexFunc(ts.Catalog, func(c app.LessonSummary) bool { return c.PackID == ts.Active.PackID && c.ID == ts.Active.ID })
}

// lessonHeading returns the title of the open lesson after its place in its
// pack, because lesson pages refer to other lessons by number and order.
func lessonHeading(ts *app.TutorialState) string {
	i := activeCard(ts)
	if i < 0 {
		return ts.Active.Title
	}
	first := slices.IndexFunc(ts.Catalog, func(c app.LessonSummary) bool { return c.PackID == ts.Active.PackID })
	return fmt.Sprintf("Lesson %d · %s", i-first+1, ts.Active.Title)
}

// lessonInProgress returns the lesson to continue: the open one, else the first
// one in the catalog that was started and not completed.
func lessonInProgress(ts *app.TutorialState) (app.LessonLink, bool) {
	if i := activeCard(ts); i >= 0 && !ts.Active.Completed {
		c := ts.Catalog[i] // which may be about the other version of the lesson
		return app.LessonLink{PackID: c.PackID, ID: c.ID, Title: c.Title, Syntax: ts.Active.Syntax}, true
	}
	for _, c := range ts.Catalog {
		if c.Started && !c.Completed {
			return app.LessonLink{PackID: c.PackID, ID: c.ID, Title: c.Title, Syntax: c.Syntax}, true
		}
	}
	return app.LessonLink{}, false
}

// defaultPack returns the ID of the pack that is open until the user says
// otherwise: that of the open lesson, else of the first one not completed.
func defaultPack(ts *app.TutorialState) string {
	i := activeCard(ts)
	if i < 0 {
		i = slices.IndexFunc(ts.Catalog, func(c app.LessonSummary) bool { return !c.Completed })
	}
	if i < 0 {
		return ""
	}
	return ts.Catalog[i].PackID
}

// packEnd returns the index after the last lesson of the pack that begins at
// start, and how many lessons of the pack are completed.
func packEnd(catalog []app.LessonSummary, start int) (end, completed int) {
	for end = start; end < len(catalog) && catalog[end].PackID == catalog[start].PackID; end++ {
		if catalog[end].Completed {
			completed++
		}
	}
	return end, completed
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

func layoutPackHeading(gtx layout.Context, th *uitheme.ResolvedTheme, btn *widget.Clickable, title, count string, expanded bool) layout.Dimensions {
	icon := components.IconTreeCollapsed
	if expanded {
		icon = components.IconTreeExpanded
	}
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return wrapRow(gtx, gtx.Dp(6), []layout.Widget{
			func(gtx layout.Context) layout.Dimensions {
				return components.CompactButtonWithIcon(gtx, th, config.SectionWorkspace, btn, icon, title, th.Palette.Text, false)
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := th.Label(config.SectionWorkspace, font.Normal, count)
					l.Color = th.Palette.TextMuted
					return l.Layout(gtx)
				})
			},
		})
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
	last := active.Step == active.Steps-1

	toList := lp.btnLessons.Clicked(gtx)
	if lp.btnNextLesson.Clicked(gtx) && last {
		if active.NextLesson != nil {
			lp.openLesson(ctrl, *active.NextLesson)
		} else {
			toList = true
		}
	}
	if toList {
		lp.armed = actionNone
		lp.showCatalog = true
		return lp.layout(gtx, ctrl, th, snap)
	}
	if lp.btnRunTests.Clicked(gtx) {
		ctrl.RunTestcases("", "") // the active lesson's own program, whatever tab is shown
	}
	if lp.btnHint.Clicked(gtx) {
		ctrl.LessonRevealHint()
	}
	if lp.btnSolution.Clicked(gtx) && lp.confirm(actionSolution, active) {
		ctrl.LessonShowSolution()
		lp.openedSource = true
	}
	if lp.btnOpenFile.Clicked(gtx) && active.OpenFile != "" {
		ctrl.LessonOpenFile(active.OpenFile)
	}
	if lp.btnReset.Clicked(gtx) {
		lp.requestReset(ctrl, snap)
	}
	if lp.btnPrev.Clicked(gtx) {
		lp.gotoStep(ctrl, active.Step-1)
	}
	if lp.btnNext.Clicked(gtx) {
		lp.gotoStep(ctrl, active.Step+1)
	}
	for len(lp.stepBtns) < active.Steps {
		lp.stepBtns = append(lp.stepBtns, widget.Clickable{})
	}
	for i := range active.Steps {
		// Going to the step on display would hide its hints again.
		if lp.stepBtns[i].Clicked(gtx) && i != active.Step {
			lp.gotoStep(ctrl, i)
		}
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
					return wrapRow(gtx, gtx.Dp(6), []layout.Widget{
						func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Bold, lessonHeading(snap.Tutorial))
							l.Color = p.Text
							return l.Layout(gtx)
						},
						func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Normal, fmt.Sprintf("Step %d / %d", active.Step+1, active.Steps))
							l.Color = p.TextMuted
							return l.Layout(gtx)
						},
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := th.Label(config.SectionWorkspace, font.SemiBold, active.StepTitle)
					l.Color = p.Accent
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return lp.layoutStepBar(gtx, th, active)
				}),
			)
		})
	})
	if active.OpenFile != "" && (active.OpenFile != snap.ActiveTabID || lp.sourceHidden) {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = 0
				return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnOpenFile, "Open "+active.OpenFile, p.Accent, false)
			})
		})
	}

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
	runTests := active.HasTestObjective || (snap.Tests != nil && snap.Tests != lp.oldTests)
	if runTests || active.HintTotal > 0 {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				btns := make([]layout.Widget, 0, 2)
				if runTests {
					btns = append(btns, func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnRunTests, "Run Tests", p.Success, false)
					})
				}
				if active.HintTotal > 0 {
					hintLabel := fmt.Sprintf("Hint (%d/%d)", len(active.Hints), active.HintTotal)
					btns = append(btns, func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnHint, hintLabel, p.Warning, false)
					})
				}
				return wrapRow(gtx, gtx.Dp(4), btns)
			})
		})
	}
	// On a line of its own, so that its longer second label moves no button.
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			label, armed := "Show Solution", lp.armed == actionSolution
			if armed {
				label = "Press again to open solution"
			}
			gtx.Constraints.Min.X = 0
			return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnSolution, label, p.TextMuted, armed)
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
	if last && active.Predicted > 0 {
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

	// What comes after the last step
	if last {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return lp.layoutLessonEnd(gtx, th, active)
		})
	}

	// Footer navigation
	if active.Step > 0 || !last {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if active.Step == 0 {
							return layout.Dimensions{}
						}
						return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnPrev, "← Prev", p.TextMuted, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if last {
							return layout.Dimensions{}
						}
						return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnNext, "Next →", p.Accent, active.Ready)
					}),
				)
			})
		})
	}
	// Reset has a row of its own, so that its longer second label neither moves
	// Prev and Next nor covers the place where they were.
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			label, armed := "Reset Lesson", lp.armed == actionReset
			if armed {
				label = "Press again to delete your changes"
			}
			gtx.Constraints.Min.X = 0
			return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnReset, label, p.Danger, armed)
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

// layoutStepBar draws a button for each step, on more lines when they do not fit.
func (lp *LearnPanel) layoutStepBar(gtx layout.Context, th *uitheme.ResolvedTheme, active *app.LessonView) layout.Dimensions {
	if active.Steps < 2 {
		return layout.Dimensions{}
	}
	btns := make([]layout.Widget, active.Steps)
	for i := range btns {
		btns[i] = func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.stepBtns[i], strconv.Itoa(i+1), th.Palette.Accent, i == active.Step)
			})
		}
	}
	return wrapRow(gtx, gtx.Dp(4), btns)
}

// layoutLessonEnd draws what the last step has in place of a Next button: whether
// the lesson is completed, and the way to the next one.
func (lp *LearnPanel) layoutLessonEnd(gtx layout.Context, th *uitheme.ResolvedTheme, active *app.LessonView) layout.Dimensions {
	p := th.Palette
	label := "All Lessons"
	if active.NextLesson != nil {
		label = "Next Lesson: " + active.NextLesson.Title + " →"
	}
	widgets := make([]layout.Widget, 0, 2)
	if active.Completed {
		widgets = append(widgets, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.IconLabel(gtx, th, config.SectionWorkspace, font.SemiBold, components.IconCheck, "Lesson completed", p.Success)
			})
		})
	}
	widgets = append(widgets, func(gtx layout.Context) layout.Dimensions {
		return components.CompactButton(gtx, th, config.SectionWorkspace, &lp.btnNextLesson, label, p.Accent, active.Ready)
	})
	return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return wrapRow(gtx, gtx.Dp(8), widgets)
	})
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
	if blk.Spans != nil {
		return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layoutProse(gtx, th, blk)
		})
	}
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

// proseWord is a run of one style, recorded until its line is known.
type proseWord struct {
	call                     op.CallOp
	x, width, height, ascent int
	code                     bool
	joined                   bool // follows a space inside its code span
	broken                   bool // over several lines: nothing can follow it
}

// layoutProse wraps a paragraph whose runs differ in font, which one Gio label
// cannot do: each word is shaped by itself and set on a shared baseline. Words
// without a space between them, such as `rax` and a comma, stay together. A
// code span wraps at its spaces and stays tinted across them. Assistive tools
// get the whole paragraph as one label.
func layoutProse(gtx layout.Context, th *uitheme.ResolvedTheme, blk tutorial.Block) layout.Dimensions {
	spans := blk.Spans
	width := gtx.Constraints.Max.X
	// The distance between baselines in a label of the section.
	pitch := func(sec config.FontSection) int {
		return int(math.Round(float64(gtx.Sp(th.Section(sec).LineHeight)) * 1.2))
	}
	indent := 0

	draw := func(s string, span tutorial.InlineSpan) proseWord {
		sec, weight, pad := config.SectionWorkspace, font.Normal, 0
		if span.Code {
			sec, pad = config.SectionEditor, gtx.Dp(2)
		}
		if span.Bold {
			weight = font.Bold
		}
		wgtx := gtx
		wgtx.Constraints = layout.Constraints{Max: image.Pt(max(width-indent-2*pad, 0), gtx.Constraints.Max.Y)}
		m := op.Record(gtx.Ops)
		off := op.Offset(image.Pt(pad, 0)).Push(gtx.Ops)
		d := paintWord(wgtx, th.Label(sec, weight, s))
		off.Pop()
		return proseWord{
			call: m.Stop(), width: d.Size.X + 2*pad, height: d.Size.Y, ascent: d.Size.Y - d.Baseline,
			code: span.Code, broken: d.Size.Y > pitch(sec),
		}
	}

	var lineBuf [32]proseWord
	var atomBuf [8]proseWord
	line, atom := lineBuf[:0], atomBuf[:0]
	x, baseline, descent, firstAscent := 0, 0, 0, 0
	flush := func() {
		ascent, below := 0, 0
		for _, w := range line {
			ascent, below = max(ascent, w.ascent), max(below, w.height-w.ascent)
		}
		if baseline == 0 {
			baseline, firstAscent = ascent, ascent
		} else {
			baseline += max(pitch(config.SectionWorkspace), descent+ascent)
		}
		for i, w := range line {
			off := op.Offset(image.Pt(w.x, baseline-w.ascent)).Push(gtx.Ops)
			if w.code {
				tint := image.Rect(0, 0, w.width, w.height)
				if w.joined && i > 0 {
					tint.Min.X = line[i-1].x + line[i-1].width - w.x
				}
				paint.FillShape(gtx.Ops, th.Palette.HeaderBg, clip.Rect(tint).Op())
			}
			w.call.Add(gtx.Ops)
			off.Pop()
		}
		line, descent, x = line[:0], below, indent
	}

	space := draw(" ", tutorial.InlineSpan{})
	// The padding of the two words beside a gap counts towards it.
	codeSpace := max(draw(" ", tutorial.InlineSpan{Code: true}).width-4*gtx.Dp(2), 0)
	if spans[0].Bullet {
		bullet := draw("•", spans[0])
		line = append(line, bullet)
		indent = bullet.width + space.width
		x = indent
		spans = spans[1:]
	}

	spaced, atomSpaced := false, false
	// place puts the pending words on the current line, or on the next.
	place := func() {
		total, gap := 0, 0
		for _, w := range atom {
			total += w.width
		}
		switch {
		case len(atom) == 0 || !atomSpaced || x == indent:
		case atom[0].joined:
			gap = codeSpace
		default:
			gap = space.width
		}
		if x > indent && x+gap+total > width {
			flush()
			gap = 0
		}
		x += gap
		for _, w := range atom {
			if x > indent && x+w.width > width {
				flush()
			}
			w.x = x
			line = append(line, w)
			x += w.width
			if w.broken {
				x = width
			}
		}
		atom = atom[:0]
	}
	add := func(s string, span tutorial.InlineSpan, joined bool) {
		if spaced {
			place()
			atomSpaced, spaced = true, false
		}
		w := draw(s, span)
		w.joined = joined
		atom = append(atom, w)
	}
	for _, span := range spans {
		first, started := true, false
		for word := range strings.SplitSeq(span.Text, " ") {
			spaced = spaced || !first
			first = false
			if word != "" {
				add(word, span, span.Code && started)
				started = true
			}
		}
	}
	place()
	flush()

	height := baseline + descent
	area := clip.Rect{Max: image.Pt(width, height)}.Push(gtx.Ops)
	semantic.LabelOp(blk.Text).Add(gtx.Ops)
	area.Pop()
	return layout.Dimensions{Size: image.Pt(width, height), Baseline: height - firstAscent}
}

// paintWord draws l as its Layout does, but without the semantic label that
// Layout adds. Only the fields that ResolvedTheme.Label sets count.
func paintWord(gtx layout.Context, l material.LabelStyle) layout.Dimensions {
	l.Shaper.LayoutString(text.Parameters{
		Font:       l.Font,
		PxPerEm:    fixed.I(gtx.Sp(l.TextSize)),
		MaxWidth:   gtx.Constraints.Max.X,
		Locale:     gtx.Locale,
		LineHeight: fixed.I(gtx.Sp(l.LineHeight)),
	}, l.Text)

	var buf [32]text.Glyph
	line := buf[:0]
	var bounds image.Rectangle
	baseline, first := 0, true
	for g, ok := l.Shaper.NextGlyph(); ok; g, ok = l.Shaper.NextGlyph() {
		box := image.Rect(g.X.Floor(), int(g.Y)-g.Ascent.Ceil(), (g.X + g.Advance).Ceil(), int(g.Y)+g.Descent.Ceil())
		if first {
			bounds, baseline, first = box, int(g.Y), false
		}
		// Not Union, which skips the empty box of a glyph without an advance.
		bounds.Min.X, bounds.Min.Y = min(bounds.Min.X, box.Min.X), min(bounds.Min.Y, box.Min.Y)
		bounds.Max.X, bounds.Max.Y = max(bounds.Max.X, box.Max.X), max(bounds.Max.Y, box.Max.Y)

		line = append(line, g)
		if g.Flags&text.FlagLineBreak == 0 && len(line) < cap(line) {
			continue
		}
		off := op.Affine(f32.AffineId().Offset(f32.Pt(float32(line[0].X)/64, float32(line[0].Y)))).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, l.Color, clip.Outline{Path: l.Shaper.Shape(line)}.Op())
		if bitmaps := l.Shaper.Bitmaps(line); bitmaps != (op.CallOp{}) {
			bitmaps.Add(gtx.Ops)
		}
		off.Pop()
		line = line[:0]
	}
	size := gtx.Constraints.Constrain(bounds.Size())
	return layout.Dimensions{Size: size, Baseline: size.Y - baseline}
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
					formatPrediction(o.Result.Answer, false, o.Unsigned), formatPrediction(o.Result.Actual, true, o.Unsigned))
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
func formatPrediction(value string, withHex, unsigned bool) string {
	v, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return value
	}
	text := strconv.FormatInt(int64(v), 10)
	if unsigned {
		text = value
	}
	if withHex {
		text += fmt.Sprintf(" (0x%x)", v)
	}
	return text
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
								hint := "decimal or 0x hex"
								if pr.Float {
									hint = "decimal, such as 0.1 or 1e3"
								}
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										return components.TextField(gtx, th, config.SectionEditor, &lp.predInput, hint)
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
