package panels

import (
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/layout"
	"gioui.org/unit"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
)

const tutorialDecorationSource = "asm-tutorial"

// tutorialDecorations resolves tutorial highlight anchors targeting docID inside
// text and returns gvcode background + border decorations for each matched line.
func tutorialDecorations(text, docID, assembler string, anchors []tutorial.Anchor, p config.Palette) []decoration.Decoration {
	if docID == "" || len(anchors) == 0 || text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	starts := lineStarts(lines)
	bg := gvcolor.MakeColor(p.TutorialHighlight())
	border := gvcolor.MakeColor(p.Accent)
	var out []decoration.Decoration
	for _, a := range anchors {
		if a.File != docID {
			continue
		}
		line, ok := tutorial.Resolve(a, docID, text, assembler)
		if !ok || line < 1 || line > len(lines) {
			continue
		}
		idx := line - 1
		start, end := lineColInLine(lines[idx], starts[idx], 0)
		if start >= end {
			continue
		}
		out = append(out, decoration.Decoration{
			Source:     tutorialDecorationSource,
			Start:      start,
			End:        end,
			Background: &decoration.Background{Color: bg},
			Border:     &decoration.Border{Color: border},
		})
	}
	return out
}

// shownTutorial returns the tutorial state while the Learn tab shows a lesson, and
// nil otherwise. A lesson is active whenever its folder is open, also when the IDE
// reopened that folder at startup, so everything that guides the user through a
// step outside the Learn tab must ask here.
func (s *Shell) shownTutorial(snap app.StateSnapshot) *app.TutorialState {
	if s.explorer.activeTab != explorerTabLearn || s.explorer.learn.showCatalog {
		return nil
	}
	return snap.Tutorial
}

// openLearn shows the Learn tab, wide enough to read a lesson in.
func (s *Shell) openLearn() {
	s.explorer.OpenLearn()
	s.explorerSplit.Ratio = max(s.explorerSplit.Ratio, 0.30)
}

// runLessonCommand runs a command on the active lesson and brings the lesson on
// display, where the result of the command shows.
func (s *Shell) runLessonCommand(id app.CommandID, snap app.StateSnapshot) {
	if snap.Tutorial == nil || snap.Tutorial.Active == nil {
		return
	}
	learn, step := &s.explorer.learn, snap.Tutorial.Active.Step
	if s.shownTutorial(snap) == nil || !learn.resetShown {
		learn.armed = actionNone // its confirmation was off screen
	}
	s.openLearn()
	learn.showCatalog = false
	switch id {
	case app.CmdTutorialNext:
		learn.armed = actionNone
		s.ctrl.LessonGoto(step + 1)
	case app.CmdTutorialPrev:
		learn.armed = actionNone
		s.ctrl.LessonGoto(step - 1)
	case app.CmdTutorialHint:
		s.ctrl.LessonRevealHint()
	case app.CmdTutorialReset:
		learn.requestReset(s.ctrl, snap)
		learn.revealReset = learn.armed == actionReset
	}
}

func (s *Shell) applyTutorialHighlights(snap app.StateSnapshot) {
	s.tutorialPtr = s.shownTutorial(snap)
	s.tutorialDocID = s.loadedTabID
	s.applyTutorialHighlightsFromPtr()
}

func (s *Shell) applyTutorialHighlightsFromPtr() {
	s.editor.ClearDecorations(tutorialDecorationSource)
	if s.tutorialPtr == nil || s.tutorialPtr.Active == nil {
		return
	}
	if decs := tutorialDecorations(s.editor.Text(), s.loadedTabID, string(s.syntaxAsm), s.tutorialPtr.Active.Highlights, s.th.Palette); len(decs) > 0 {
		_ = s.editor.AddDecorations(decs...)
	}
}

func tutorialCalloutTarget(tut *app.TutorialState) (panelID, string, bool) {
	if tut == nil || tut.Active == nil {
		return 0, "", false
	}
	switch tut.Active.FocusTarget {
	case "editor":
		return panelEditor, "Step target", true
	case "registers":
		return panelRegisters, "Step target", true
	case "stack":
		return panelInspector, "Step target: Stack", true
	case "memory":
		return panelInspector, "Step target: Memory", true
	case "simd":
		return panelInspector, "Step target: SIMD", true
	case "watch":
		return panelInspector, "Step target: Watch", true
	case "trace":
		return panelInspector, "Step target: Trace", true
	case "disasm":
		return panelEditor, "Step target: Disassembly", true
	case "console":
		return panelConsole, "Step target", true
	default:
		return 0, "", false
	}
}

// calloutStrip puts a row with the badge text above panel w, where it covers none
// of the panel's buttons. The caller keeps the row while the panel holds the
// focus: if it went away, a click would move the button from under the pointer.
func (s *Shell) calloutStrip(text string, w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions {
						return fillMinRect(gtx, s.th.Palette.HeaderBg)
					},
					func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						return layout.Inset{Top: unit.Dp(4), Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.Pill(gtx, s.th, config.SectionMenu, text, s.th.Palette.Accent, s.th.Palette.Bg)
							})
						})
					},
				)
			}),
			layout.Flexed(1, w),
		)
	}
}
