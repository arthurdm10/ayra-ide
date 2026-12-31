package panels

import (
	"image"
	"strings"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/lang"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/oligo/gvcode/gutter"
)

// gutterTipDelay is how long the pointer rests before the card opens, as long
// as over the text.
const gutterTipDelay = 200 * time.Millisecond

// gutterTip is the card that explains the markers of the line under the pointer.
// gvcode asks no gutter for its hover text, so the Shell tracks the pointer with
// an area around the editor.
type gutterTip struct {
	inside    bool      // the pointer is over the editor
	pos       f32.Point // in the editor, gutter included
	line      int       // 0-based, or -1
	text      string
	since     time.Time // when the pointer reached line, or its text changed
	shown     bool      // the hover card on screen is this one
	dismissed bool      // closed by the user; stays so on this line
}

// drain reads the pointer events and reports whether one was a press.
func (t *gutterTip) drain(gtx layout.Context) (pressed bool) {
	if !gtx.Enabled() { // under a dialog, where no event says that the pointer left
		t.inside = false
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: t,
			Kinds:  pointer.Enter | pointer.Move | pointer.Leave | pointer.Cancel | pointer.Press,
		})
		if !ok {
			return pressed
		}
		if e, ok := ev.(pointer.Event); ok {
			t.inside = e.Kind != pointer.Leave && e.Kind != pointer.Cancel
			t.pos = e.Position
			pressed = pressed || e.Kind == pointer.Press
		}
	}
}

// gutterTipText joins what the gutters say about a 0-based line, or returns "".
func (s *Shell) gutterTipText(line int) string {
	var parts []string
	for _, g := range [...]gutter.InteractiveGutter{s.diagGutter, s.bpGutter, s.covGutter} {
		if hi := g.HandleHover(line); hi != nil {
			parts = append(parts, hi.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// updateGutterTip opens and closes the card for the pointer's place over the
// gutter. Call it after the editor is laid out: scrolling and folding move
// another line under a pointer that rests.
func (s *Shell) updateGutterTip(gtx layout.Context) {
	t := &s.gutterTip
	pressed := t.drain(gtx)
	line, text := -1, ""
	if t.inside && int(t.pos.X) < s.editor.GutterWidth() {
		line = lineAt(gutter.GutterContext{
			Paragraphs: s.covGutter.visible, Viewport: s.covGutter.viewport, LineHeight: s.editor.TextView().GetLineHeight(),
		}, t.pos.Y)
		text = s.gutterTipText(line)
		if s.hoverActive && !t.shown {
			s.clearHover() // the card of the text the pointer came from
		}
	}

	closed := t.shown && !s.hoverActive // by Escape, an edit or a new selection
	if t.shown && (pressed || line != t.line || text != t.text) {
		s.clearHover()
	}
	t.shown = t.shown && s.hoverActive
	if line != t.line {
		t.dismissed = false
	}
	t.dismissed = t.dismissed || closed || pressed
	if line != t.line || text != t.text {
		t.line, t.text, t.since = line, text, gtx.Now
	}
	if text == "" || t.shown || t.dismissed {
		return
	}
	if due := t.since.Add(gutterTipDelay); gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	// Beside the pointer and right below the line, where the marker stays visible.
	pos := image.Pt(int(t.pos.X)-s.editor.GutterWidth(), int(t.pos.Y))
	for _, para := range s.covGutter.visible {
		if para.Index == line {
			pos.Y = para.EndY + para.Descent.Ceil() - s.covGutter.viewport.Min.Y
		}
	}
	s.hoverActive, s.hoverDoc, s.hoverPos = true, lang.HoverDoc{Summary: text}, pos
	t.shown = true
}
