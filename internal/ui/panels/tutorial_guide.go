package panels

import (
	"image"
	"strings"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/tutorial"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
)

const tutorialDecorationSource = "asm-tutorial"

// tutorialDecorations resolves tutorial highlight anchors targeting docID inside
// text and returns gvcode background + border decorations for each matched line.
func tutorialDecorations(text, docID string, anchors []tutorial.Anchor, p config.Palette) []decoration.Decoration {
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
		line, ok := tutorial.Resolve(a, docID, text)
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

func (s *Shell) applyTutorialHighlights(snap app.StateSnapshot) {
	s.tutorialPtr = snap.Tutorial
	s.tutorialDocID = s.loadedTabID
	s.applyTutorialHighlightsFromPtr()
}

func (s *Shell) applyTutorialHighlightsFromPtr() {
	s.editor.ClearDecorations(tutorialDecorationSource)
	if s.tutorialPtr == nil || s.tutorialPtr.Active == nil {
		return
	}
	if decs := tutorialDecorations(s.editor.Text(), s.loadedTabID, s.tutorialPtr.Active.Highlights, s.th.Palette); len(decs) > 0 {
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

func paintCalloutBadge(gtx layout.Context, th *uitheme.ResolvedTheme, size image.Point, text string) {
	if size.X <= 0 || size.Y <= 0 || text == "" {
		return
	}
	p := th.Palette
	rec := op.Record(gtx.Ops)
	dims := layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.Accent)
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(5), Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionMenu, font.Bold, text)
				l.Color = p.Bg
				l.MaxLines = 1
				return l.Layout(gtx)
			})
		},
	)
	call := rec.Stop()
	x := max(size.X-dims.Size.X-gtx.Dp(4), 0)
	y := gtx.Dp(2)
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: dims.Size}).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}
