package panels

import (
	"testing"

	"gioui.org/io/key"
)

func TestInAsmCommentSkipsEveryLiteral(t *testing.T) {
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"db `;` ", false},
		{".ascii \"\\\";\" ", false},
		{"db 0 ; c", true},
	} {
		if got := inAsmComment(tc.line, len([]rune(tc.line))); got != tc.want {
			t.Errorf("inAsmComment(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

// The workspace index is one keystroke behind the editor while a suggestion is
// made. With text below the caret, that must not hide that rcx is an operand
// and put the mnemonic jrcxz first.
func TestOperandSuggestsRegisterAboveOtherLines(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)
	ts.frame()
	const before, after = ".intel_syntax noprefix\n", "\nret\n"
	ts.shell.editor.SetText(before + after)
	ts.shell.editor.SetCaret(len(before), len(before))
	ts.shell.ctrl.UpdateTabContent(ts.shell.loadedTabID, before+after)
	ts.frame()
	for i, r := range "div rcx" {
		at := len(before) + i
		ts.router.Queue(key.EditEvent{Range: key.Range{Start: at, End: at}, Text: string(r)})
		ts.frame()
	}
	ts.press(key.NameReturn, 0)
	if got, want := ts.shell.editor.Text(), before+"div rcx"+after; got != want {
		t.Errorf("accepting the first suggestion gives %q, want %q", got, want)
	}
}
