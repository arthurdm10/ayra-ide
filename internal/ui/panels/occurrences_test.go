package panels

import (
	"testing"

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
