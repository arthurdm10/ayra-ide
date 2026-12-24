package panels

import (
	"image"
	"strings"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/tutorial"
	"asm-ide/internal/ui/components"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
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
		learn.resetArmed = false // its confirmation was off screen
	}
	s.openLearn()
	learn.showCatalog = false
	switch id {
	case app.CmdTutorialNext:
		learn.resetArmed = false
		s.ctrl.LessonGoto(step + 1)
	case app.CmdTutorialPrev:
		learn.resetArmed = false
		s.ctrl.LessonGoto(step - 1)
	case app.CmdTutorialHint:
		s.ctrl.LessonRevealHint()
	case app.CmdTutorialReset:
		learn.requestReset(s.ctrl, snap)
		learn.revealReset = learn.resetArmed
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
	case "console":
		return panelConsole, "Step target", true
	default:
		return 0, "", false
	}
}

func paintCalloutBadge(gtx layout.Context, th *uitheme.ResolvedTheme, size image.Point, text string) layout.Dimensions {
	if size.X <= 0 || size.Y <= 0 || text == "" {
		return layout.Dimensions{}
	}
	badgeGtx := gtx
	badgeGtx.Constraints.Min = image.Point{}
	badgeGtx.Constraints.Max = size
	rec := op.Record(gtx.Ops)
	dims := components.Pill(badgeGtx, th, config.SectionMenu, text, th.Palette.Accent, th.Palette.Bg)
	call := rec.Stop()
	x := max(size.X-dims.Size.X-gtx.Dp(6), 0)
	y := gtx.Dp(4)
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: dims.Size}).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return dims
}
