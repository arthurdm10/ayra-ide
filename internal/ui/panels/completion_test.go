package panels

import (
	"testing"

	"asm-ide/internal/lang"

	"gioui.org/io/key"
)

func TestInCommentSkipsEveryLiteral(t *testing.T) {
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"db `;` ", false},
		{".ascii \"\\\";\" ", false},
		{"db 0 ; c", true},
	} {
		if got := lang.InComment(tc.line, ""); got != tc.want {
			t.Errorf("InComment(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

// The workspace index is one keystroke behind the editor while a suggestion is
// made. With text below the caret, that must not hide that rc is an operand
// and put a mnemonic such as rcl first.
func TestOperandSuggestsRegisterAboveOtherLines(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)
	ts.frame()
	const before, after = ".intel_syntax noprefix\n", "\nret\n"
	ts.shell.editor.SetText(before + after)
	ts.shell.editor.SetCaret(len(before), len(before))
	ts.shell.ctrl.UpdateTabContent(ts.shell.loadedTabID, before+after)
	ts.frame()
	for i, r := range "div rc" {
		at := len(before) + i
		ts.router.Queue(key.EditEvent{Range: key.Range{Start: at, End: at}, Text: string(r)})
		ts.frame()
	}
	ts.press(key.NameReturn, 0)
	if got, want := ts.shell.editor.Text(), before+"div rcx"+after; got != want {
		t.Errorf("accepting the first suggestion gives %q, want %q", got, want)
	}
}

func TestEnterAfterCompleteWordStartsNewLine(t *testing.T) {
	const intel = ".intel_syntax noprefix\n"
	for _, tc := range []struct {
		name, before, typed string
		manual              bool // press Ctrl+Space before Enter
		want                string
	}{
		{"register", intel, "push rbx", false, "push rbx\n"},
		{"register in capitals", intel, "push RBX", false, "push RBX\n"},
		{"instruction", intel, "ret", false, "ret\n"},
		{"longer word after a complete one", intel, "movz", false, "movzx"},
		{"incomplete word", intel, "push rb", false, "push rbp"},
		{"AT&T register without its sigil", "", "push rbx", false, "push %rbx"},
		{"list opened by hand", intel, "push rbx", true, "push rbx"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestShell(t, nil)
			ts.focus(ts.shell.editor)
			ts.frame()
			ts.shell.editor.SetText(tc.before)
			ts.shell.editor.SetCaret(len(tc.before), len(tc.before))
			ts.shell.ctrl.UpdateTabContent(ts.shell.loadedTabID, tc.before)
			ts.shell.refreshSyntaxFlavor(ts.shell.syntaxAsm)
			ts.frame()
			for i, r := range tc.typed {
				at := len(tc.before) + i
				ts.router.Queue(key.EditEvent{Range: key.Range{Start: at, End: at}, Text: string(r)})
				ts.frame()
			}
			if tc.manual {
				ts.press(key.NameSpace, key.ModCtrl)
				ts.frame()
			}
			ts.press(key.NameReturn, 0)
			if got := ts.shell.editor.Text(); got != tc.before+tc.want {
				t.Errorf("editor holds %q, want %q", got, tc.before+tc.want)
			}
		})
	}
}
