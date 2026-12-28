package panels

import (
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tokens a caret move reuses must be those of the text as it is shown.
func TestRegisterUsesFollowTheText(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	load := func(text string) {
		t.Helper()
		s.editor.SetText(text)
		ts.ctrl.UpdateTabContent(s.loadedTabID, text)
		s.rehighlight()
		ts.settle()
	}
	uses := func(at string, want int) {
		t.Helper()
		ts.moveCaretInto(at)
		require.Equal(t, want, s.regHighlightCount, "uses of the register in %q", s.editor.Text())
	}

	load("mov rax, 1\nmov eax, 2\n")
	uses("rax", 2)
	load("; é\nmov rbx, rax\nmov al, 2\nmov ah, 3\n")
	uses("rax", 3)

	// Changed under the shell, which has not rehighlighted it.
	s.editor.SetText("nop\nmov rcx, ecx\n")
	uses("rcx", 2)

	first := s.loadedTabID
	ts.ctrl.NewScratchTab("")
	ts.settle()
	load("mov rdx, 1\n")
	uses("rdx", 1)
	require.True(t, ts.ctrl.SelectTab(first))
	ts.settle()
	uses("rax", 3)
}

// Every use in the file counts, and those on screen are outlined: also the ones
// that follow a fold or that scrolling or unfolding brings into view.
func TestUsesOnScreenAreOutlined(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	text := "call f\ncall g\nmov rax, 1\nf:\n" + strings.Repeat("    mov rax, 2\n", 500) + "    ret\ng:\n    mov rax, 3\n" + strings.Repeat("    nop\n", 500) + "    mov rax, 4\n"
	s.editor.SetText(text)
	ts.ctrl.UpdateTabContent(s.loadedTabID, text)
	s.rehighlight()
	ts.settle()
	ts.moveCaretInto("rax")
	const all = 503
	require.Equal(t, all, s.regHighlightCount, "uses in the file")

	// lines returns the 1-based lines of the outlined uses.
	lines := func() (out []int) {
		for at := range s.visibleUses() {
			out = append(out, 1+strings.Count(text[:at[0]], "\n"))
		}
		return out
	}
	first := lines()
	require.NotEmpty(t, first, "nothing is outlined")
	assert.Less(t, len(first), 100, "uses far below the screen are outlined")
	assert.True(t, slices.IsSorted(first), "outlined twice or out of order: %v", first)

	s.toggleFold(4) // f, the 500 lines of it
	ts.settle()
	assert.Contains(t, lines(), 507, "the use past the fold")
	assert.NotContains(t, lines(), 12, "a use inside the fold")

	s.setFolds(nil)
	ts.settle()
	assert.Contains(t, lines(), 12, "a use that unfolding showed")
	assert.NotContains(t, lines(), 507)

	s.editor.TextView().ScrollRel(0, 1<<30)
	ts.frame()
	assert.Contains(t, lines(), 1008, "the use that scrolling showed")
	assert.NotContains(t, lines(), 3)
	assert.Equal(t, all, s.regHighlightCount, "scrolling changed the count")

	// A selected text is outlined everywhere but where it is selected.
	ts.press(key.NameHome, key.ModShortcut)
	ts.moveCaretInto("mov")
	ts.press(key.NameRightArrow, key.ModShift)
	selected, _ := s.editor.Selection()
	for at := range s.visibleUses() {
		assert.NotContains(t, []int{selected - 1, selected}, at[0], "the selection is outlined")
	}
}

// A line cut off by the top or the bottom of the editor is on screen too.
func TestUsesInCutOffLinesAreOutlined(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	text := "call f\n" + strings.Repeat("f:\n    mov rax, 1\n    mov rax, 2\n    mov rax, 3\n    ret\n", 30)
	s.editor.SetText(text)
	ts.ctrl.UpdateTabContent(s.loadedTabID, text)
	s.rehighlight()
	ts.settle()
	ts.moveCaretInto("rax")
	tv := s.editor.TextView()
	// scroll checks, at every pixel of two lines, that no use on screen is missed.
	scroll := func(what string) {
		t.Helper()
		for range 2 * tv.GetLineHeight().Ceil() {
			tv.ScrollRel(0, 1)
			ts.frame()
			outlined := slices.Collect(s.visibleUses())
			for _, at := range s.occurrences.uses {
				if len(tv.Regions(at[0], at[1], nil)) > 0 {
					require.Contains(t, outlined, at, "%s, scrolled to %d: line %d", what, tv.ScrollOff().Y, 1+strings.Count(text[:at[0]], "\n"))
				}
			}
		}
	}
	scroll("unfolded")
	for line := 2; line < len(s.folds.gutter.regions)*5; line += 10 {
		s.toggleFold(line) // every other function
	}
	ts.settle()
	require.NotEmpty(t, tv.Folds(), "nothing is folded")
	scroll("folded")
}
