package panels

import (
	"github.com/arthurdm10/ayra-ide/internal/app"

	"gioui.org/layout"
	"gioui.org/op"
)

// pausedLine identifies one arrival of the debugger at a line in a tab.
type pausedLine struct {
	tabID string
	stop  uint64
	line1 int
}

// followPausedLine scrolls the paused line to the middle of the editor when it
// is out of view. It acts once per arrival, so scrolling away while paused is
// not undone, and it leaves the caret and the focus alone because the user may
// be typing program input.
func (s *Shell) followPausedLine(gtx layout.Context, snap app.StateSnapshot) {
	at := pausedLine{snap.ActiveTabID, snap.StopSeq, snap.ActiveLine}
	if at == s.followed || at.tabID != s.loadedTabID {
		return
	}
	s.followed = at
	if at.line1 <= 0 {
		return
	}
	tv := s.editor.TextView()
	if tv.RevealLine(at.line1 - 1) {
		gtx.Execute(op.InvalidateCmd{})
	}
	_, pos := s.editor.ConvertPos(at.line1-1, 0) // on the baseline
	y, height, lineH := int(pos.Y), tv.Viewport().Dy(), tv.GetLineHeight().Ceil()
	if y >= lineH && y+lineH/2 <= height {
		return
	}
	tv.ScrollRel(0, y-height/2)
	gtx.Execute(op.InvalidateCmd{})
}
