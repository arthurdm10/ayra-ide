package panels

import (
	"strings"
	"unicode"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
)

// binaryPrompt is the question asked before an opened binary is first run. It is
// the only gate before the file executes, so Cancel is the default.
type binaryPrompt struct {
	btnRun    widget.Clickable
	btnCancel widget.Clickable

	dialog messageDialog
	path   string // the question that already put focus on Cancel
}

// choice drains this frame's button clicks. Cancel wins over Run.
func (b *binaryPrompt) choice(gtx layout.Context) (run, ok bool) {
	if b.btnCancel.Clicked(gtx) {
		return false, true
	}
	if b.btnRun.Clicked(gtx) {
		return true, true
	}
	return false, false
}

// message is the question about path. Characters that do not print, such as line
// breaks and direction overrides, cannot rewrite it.
func (b *binaryPrompt) message(path string) string {
	path = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, path)
	return "Debugging runs this program with your permissions. Ayra IDE does not sandbox it. Run " + path + "?"
}

// Layout paints the scrim and dialog over the whole window. The first frame of
// each question moves keyboard focus to Cancel.
func (b *binaryPrompt) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, path string) layout.Dimensions {
	if b.path != path {
		b.path = path
		gtx.Execute(key.FocusCmd{Tag: &b.btnCancel})
	}
	pal := th.Palette
	return b.dialog.layout(gtx, th, "Debug Binary", b.message(path), nil,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, th, config.SectionMenu, &b.btnRun, "Run", pal.Danger, false)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, th, config.SectionMenu, &b.btnCancel, "Cancel", pal.Accent, true)
		}),
	)
}
