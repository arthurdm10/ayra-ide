package panels

import (
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/app"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/addons/completion"
	gvwidget "github.com/oligo/gvcode/widget"
)

// tabEditor is the source editor of one tab. It outlives the switch to another
// tab, since only the editor knows the undo history of its text.
type tabEditor struct {
	editor     *gvcode.Editor
	completion *completion.DefaultCompletion
	popup      *asmCompletionPopup
	rewrites   []rewrite // all since the text was loaded, the newest last
}

// hiddenEditor is the editor of a tab that is not shown.
type hiddenEditor struct {
	tabEditor
	tabID string
}

// Editors of hidden tabs hold the laid-out text besides the history, about 280
// bytes per rune, so only the last ones shown are kept, and of large texts
// fewer. A tab whose editor was dropped is loaded again and starts a new history.
const (
	maxHiddenEditors = 16
	maxHiddenRunes   = 1_000_000
)

// newTabEditor returns an empty editor wired to s. The gutters are shared: they
// show the tab that is loaded.
func (s *Shell) newTabEditor() tabEditor {
	ed := gvwidget.NewEditor(s.th.Material)
	numbers := newLineNumberGutter(s.bpGutter)
	numbers.lines = ed.Lines
	ed.WithOptions(
		gvcode.WithGutter(numbers),
		gvcode.WithGutter(s.bpGutter),
		gvcode.WithGutter(s.diagGutter),
		gvcode.WithGutter(s.covGutter),
		gvcode.WithGutter(s.lstGutter),
		gvcode.WithGutter(s.folds.gutter),
		gvcode.WithGutterGap(unit.Dp(6)),
		gvcode.WithOccurrenceHighlights(false), // markOccurrences outlines them
	)
	s.bindPaste(ed)
	dc := &completion.DefaultCompletion{Editor: ed}
	ed.WithOptions(gvcode.WithAutoCompletion(dc))
	popup := newAsmCompletionPopup(s, dc)
	_ = dc.AddCompletor(&asmCompletor{shell: s, policy: &asmTriggerPolicy{shell: s}}, popup)
	return tabEditor{editor: ed, completion: dc, popup: popup}
}

// showTab brings the active tab of snap to the editor. A tab shown before comes
// back with its undo history, and what replaced its text since is one more undo
// step.
func (s *Shell) showTab(snap app.StateSnapshot) {
	from, to := s.loadedTabID, snap.ActiveTabID
	s.loadedTabID = to
	if snap.WorkspaceSeq != s.workspaceSeq { // the IDs name other documents now
		s.workspaceSeq = snap.WorkspaceSeq
		s.hidden = nil
		s.editor.SetText(snap.ActiveContent)
		s.rewrites = nil
		return
	}
	if from == to {
		s.rewriteText(snap.ActiveContent)
		return
	}
	open := func(id string) bool {
		return slices.ContainsFunc(snap.Tabs, func(t app.TabSummary) bool { return t.ID == id })
	}
	s.hidden = slices.DeleteFunc(s.hidden, func(h hiddenEditor) bool { return !open(h.tabID) })

	shown := s.editor
	i := slices.IndexFunc(s.hidden, func(h hiddenEditor) bool { return h.tabID == to })
	keep := from != "" && open(from)
	if keep || i >= 0 {
		s.completion.Cancel()
		s.popup.reset()
	}
	if keep {
		s.hidden = append(s.hidden, hiddenEditor{s.tabEditor, from})
	}
	switch {
	case i >= 0:
		s.tabEditor = s.hidden[i].tabEditor
		s.hidden = slices.Delete(s.hidden, i, i+1)
		s.rewriteText(snap.ActiveContent)
	case keep:
		s.tabEditor = s.newTabEditor()
		s.editor.SetText(snap.ActiveContent)
	default:
		s.editor.SetText(snap.ActiveContent)
		s.rewrites = nil
	}
	if s.editor != shown && s.focusFrom == nil {
		s.focusFrom = shown
	}

	runes := 0
	for i := len(s.hidden) - 1; i >= 0; i-- {
		runes += s.hidden[i].editor.Len()
		if len(s.hidden)-i > maxHiddenEditors || runes > maxHiddenRunes {
			s.hidden = slices.Delete(s.hidden, 0, i+1)
			break
		}
	}
}

// moveEditorFocus gives the shown editor the focus that the one it replaced has.
// Call it in the frame that paints it, or Gio takes the focus away.
func (s *Shell) moveEditorFocus(gtx layout.Context) {
	if s.focusFrom == nil {
		return
	}
	if gtx.Focused(s.focusFrom) {
		gtx.Execute(key.FocusCmd{Tag: s.editor})
	}
	s.focusFrom = nil
}

// dropLatePaste has the hidden editor that asked for the clipboard read it: the
// hook of bindPaste refuses the text and says so.
func (s *Shell) dropLatePaste(gtx layout.Context) {
	if s.pasteTab == "" || s.pasteTab == s.loadedTabID {
		return
	}
	for _, h := range s.hidden {
		if h.tabID == s.pasteTab {
			h.editor.Update(gtx)
			return
		}
	}
	s.pasteTab = "" // its editor is gone
}
