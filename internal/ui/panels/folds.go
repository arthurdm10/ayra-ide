package panels

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"github.com/oligo/gvcode/gutter"
	"github.com/oligo/gvcode/textview"
)

// folding is the state of code folding in the source editor. The editor itself
// holds the closed folds and moves them with the text; folding knows which
// regions there are.
type folding struct {
	cache  lang.FoldCache
	gutter *foldGutter          // holds the regions and shows the folds
	saved  []textview.FoldRange // folds as the controller last got them
	labels []foldLabel          // one per folded line on screen, reused
	shown  int                  // how many of labels are in use

	focusMode bool
	focused   focusedFunc
}

// focusedFunc is the function that focus mode left open.
type focusedFunc struct {
	tabID string
	line  int
}

// foldLabel is the clickable "… 24 lines" after a folded line.
type foldLabel struct {
	click gesture.Click
	line  int // 1-based
	width int // with the space before it
}

// foldRange returns what the editor hides when r is folded: the lines after the
// first one, counted from 0.
func foldRange(r lang.FoldRegion) textview.FoldRange {
	return textview.FoldRange{First: r.Line, Last: r.End - 1}
}

// setFolds closes exactly folds. A caret inside one moves to its first line.
func (s *Shell) setFolds(folds []textview.FoldRange) {
	tv := s.editor.TextView()
	tv.SetFolds(folds)
	tv.LeaveFolds()
	s.folds.gutter.folds = tv.Folds()
}

// refreshFolds finds the regions of the text again after it changed, and fits
// the closed folds to them. A fold whose region is gone opens.
func (s *Shell) refreshFolds() {
	g := s.folds.gutter
	g.regions = s.folds.cache.Update(s.loadedTabID, s.sourceText(), string(s.syntaxAsm))
	tv := s.editor.TextView()
	var fitted []textview.FoldRange
	for _, f := range tv.Folds() {
		if r, ok := g.regionFrom(f.First); ok {
			fitted = append(fitted, foldRange(r))
		}
	}
	tv.SetFolds(fitted)
	g.folds = tv.Folds()
}

// saveFolds hands changed folds to the controller, which keeps them for the tab
// and the next session.
func (s *Shell) saveFolds() {
	folds := s.editor.TextView().Folds()
	s.folds.gutter.folds = folds
	if slices.Equal(folds, s.folds.saved) {
		return
	}
	s.folds.saved = folds
	var out []workspace.Fold
	line, next := 0, 0
	for text := range strings.SplitSeq(s.sourceText(), "\n") {
		if line++; next == len(folds) {
			break
		}
		if folds[next].First == line {
			out = append(out, workspace.Fold{Line: line, Text: strings.TrimSpace(text)})
			next++
		}
	}
	s.ctrl.SetFolds(s.loadedTabID, out)
}

// restoreFolds closes the folds the controller has for the tab that was just
// loaded, except where the text is no longer what was folded.
func (s *Shell) restoreFolds() {
	g := s.folds.gutter
	saved := s.ctrl.Folds(s.loadedTabID)
	var folds []textview.FoldRange
	if len(saved) > 0 {
		lines := strings.Split(s.sourceText(), "\n")
		for _, f := range saved {
			if r, ok := g.regionFrom(f.Line); ok && strings.TrimSpace(lines[f.Line-1]) == f.Text {
				folds = append(folds, foldRange(r))
			}
		}
	}
	// Not setFolds: a caret that a jump put inside a fold must open it.
	s.editor.TextView().SetFolds(folds)
	g.folds = s.editor.TextView().Folds()
	s.folds.saved = g.folds
}

// syncFolds acts on clicked arrows and labels, follows focus mode and saves what
// changed. It runs before the editor is laid out.
func (s *Shell) syncFolds(gtx layout.Context, snap app.StateSnapshot) {
	s.applyFoldClicks(gtx)
	s.syncFocusMode(snap)
	s.saveFolds()
}

// applyFoldClicks folds or unfolds what was clicked in the loaded tab.
func (s *Shell) applyFoldClicks(gtx layout.Context) {
	g := s.folds.gutter
	if g.clicked > 0 {
		s.toggleFold(g.clicked)
		g.clicked = 0
	}
	for i := range s.folds.labels[:s.folds.shown] {
		l := &s.folds.labels[i]
		for {
			e, ok := l.click.Update(gtx.Source)
			if !ok {
				break
			}
			if e.Kind == gesture.KindClick {
				s.toggleFold(l.line)
				s.focusEditor = true
				gtx.Execute(op.InvalidateCmd{})
			}
		}
	}
}

// toggleFold folds or unfolds the region that starts on the 1-based line.
func (s *Shell) toggleFold(line int) {
	g := s.folds.gutter
	folds := slices.Clone(s.editor.TextView().Folds())
	if f, ok := g.foldFrom(line); ok {
		s.setFolds(slices.DeleteFunc(folds, func(o textview.FoldRange) bool { return o == f }))
	} else if r, ok := g.regionFrom(line); ok {
		s.setFolds(append(folds, foldRange(r)))
	}
}

// runFoldCommand runs one of the folding commands at the caret.
func (s *Shell) runFoldCommand(id app.CommandID, snap app.StateSnapshot) {
	g := s.folds.gutter
	caret, _ := s.editor.CaretPos()
	line := caret + 1
	switch id {
	case app.CmdFold:
		// The innermost open region, so that pressing the key again folds outward.
		for _, r := range slices.Backward(g.regions) {
			if _, folded := g.foldFrom(r.Line); r.Contains(line) && !folded {
				s.toggleFold(r.Line)
				return
			}
		}
	case app.CmdUnfold:
		if _, folded := g.foldFrom(line); folded {
			s.toggleFold(line)
		}
	case app.CmdFoldFunctions:
		s.foldFunctions(0)
	case app.CmdFoldOthers:
		s.foldFunctions(s.functionAt(s.focusLine(snap)))
	case app.CmdUnfoldAll:
		s.setFolds(nil)
	case app.CmdToggleFocusMode:
		s.folds.focusMode = !s.folds.focusMode
		s.folds.focused = focusedFunc{}
		if !s.folds.focusMode {
			s.setFolds(nil)
		}
	}
}

// functionAt returns the first line of the function that contains the 1-based
// line, or 0.
func (s *Shell) functionAt(line int) int {
	for _, r := range s.folds.gutter.regions {
		if r.Kind == lang.FoldFunction && r.Contains(line) {
			return r.Line
		}
	}
	return 0
}

// foldFunctions folds every function except the one that starts on the line
// open, and leaves other folds as they are.
func (s *Shell) foldFunctions(open int) {
	g := s.folds.gutter
	var folds []textview.FoldRange
	for _, r := range g.regions {
		_, folded := g.foldFrom(r.Line)
		switch {
		case r.Line == open:
		case r.Kind == lang.FoldFunction, folded:
			folds = append(folds, foldRange(r))
		}
	}
	s.setFolds(folds)
}

// focusLine returns the 1-based line that focus mode keeps in view: where the
// program is paused, or else where the caret is.
func (s *Shell) focusLine(snap app.StateSnapshot) int {
	if snap.ActiveLine > 0 && snap.ActiveTabID == s.loadedTabID {
		return snap.ActiveLine
	}
	caret, _ := s.editor.CaretPos()
	return caret + 1
}

// syncFocusMode keeps only the current function open while focus mode is on. It
// acts when the current function changes, so that another one the user opens
// stays open until then.
func (s *Shell) syncFocusMode(snap app.StateSnapshot) {
	if !s.folds.focusMode || s.editor.SelectionLen() > 0 {
		return
	}
	line := s.functionAt(s.focusLine(snap))
	now := focusedFunc{s.loadedTabID, line}
	if line == 0 || now == s.folds.focused {
		return
	}
	s.folds.focused = now
	s.foldFunctions(line)
	if snap.ActiveLine <= 0 {
		// Lines above may have gone, so scroll back to the caret.
		s.editor.SetCaret(s.editor.Selection())
	}
}

// paintFoldLabels draws how many lines each folded line on screen hides, and a
// mark when there is a breakpoint or a diagnostic among them. It runs right after
// Editor.Layout, in the editor's coordinates, as paintHistoryInlays does.
func (s *Shell) paintFoldLabels(gtx layout.Context, snap app.StateSnapshot, size image.Point) {
	s.folds.shown = 0
	g := s.folds.gutter
	gutterW := s.editor.GutterWidth()
	if len(g.folds) == 0 || size.X <= gutterW || size.Y <= 0 {
		return
	}
	defer clip.Rect(image.Rect(gutterW, 0, size.X, size.Y)).Push(gtx.Ops).Pop()
	for _, para := range s.covGutter.visible {
		if f, ok := g.foldFrom(para.Index + 1); ok {
			s.paintFoldLabel(gtx, snap, size, para, f)
		}
	}
}

func (s *Shell) paintFoldLabel(gtx layout.Context, snap app.StateSnapshot, size image.Point, para gutter.Paragraph, f textview.FoldRange) {
	if s.folds.shown == len(s.folds.labels) {
		s.folds.labels = append(s.folds.labels, foldLabel{})
	}
	l := &s.folds.labels[s.folds.shown]
	s.folds.shown++
	l.line = para.Index + 1

	tv := s.editor.TextView()
	gap := gtx.Dp(unit.Dp(12))
	x := s.editor.GutterWidth() + gap + int(tv.RuneCoords(para.RuneOff+max(para.Runes-1, 0)).X) // before the line break
	y := para.StartY - s.covGutter.viewport.Min.Y - para.Ascent.Ceil()

	p := s.th.Palette
	hidden := f.Last - f.First + 1
	text := fmt.Sprintf("… %d lines", hidden)
	if hidden == 1 {
		text = "… 1 line"
	}
	parts := []layout.FlexChild{s.foldText(text, p.TextMuted)}
	if snap.ActiveTabID == s.loadedTabID {
		if mark := foldedBreakpoints(snap, f.First+1, f.Last+1); mark != app.NoBreakpoint {
			parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(gtx.Dp(18), gtx.Sp(s.th.Section(config.SectionEditor).LineHeight))
				paintBreakpoint(gtx, f32.Pt(float32(size.X-gtx.Dp(6)), float32(size.Y)/2), mark, false, s.th.Palette)
				return layout.Dimensions{Size: size}
			}))
		}
	}
	switch s.diagGutter.worstIn(f.First, f.Last) {
	case toolchain.SeverityError:
		parts = append(parts, s.foldText(" ×", p.Danger))
	case toolchain.SeverityWarning:
		parts = append(parts, s.foldText(" ▲", p.Warning))
	}

	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(max(size.X-x, 0), max(size.Y-y, 0))}
	dims := layout.Flex{}.Layout(gtx, parts...)
	l.width = gap + dims.Size.X
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	pointer.CursorPointer.Add(gtx.Ops)
	l.click.Add(gtx.Ops)
}

// foldedBreakpoints returns the mark for the breakpoints on the 1-based lines first
// to last: disabled when all of them are.
func foldedBreakpoints(snap app.StateSnapshot, first, last int) app.BreakpointMark {
	mark := app.NoBreakpoint
	i, _ := slices.BinarySearch(snap.Breakpoints, first)
	for ; i < len(snap.Breakpoints) && snap.Breakpoints[i] <= last; i++ {
		if !snap.BreakpointOpts[snap.Breakpoints[i]].Disabled {
			return app.PlainBreakpoint
		}
		mark = app.DisabledBreakpoint
	}
	return mark
}

// foldText lays out one part of a fold label.
func (s *Shell) foldText(text string, c color.NRGBA) layout.FlexChild {
	return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		l := s.th.Label(config.SectionEditor, font.Normal, text)
		l.Color = c
		l.MaxLines = 1
		return l.Layout(gtx)
	})
}

// foldLabelWidth returns the room that the label after the 1-based line takes, or
// 0 when it has none.
func (s *Shell) foldLabelWidth(line int) int {
	for _, l := range s.folds.labels[:s.folds.shown] {
		if l.line == line {
			return l.width
		}
	}
	return 0
}
