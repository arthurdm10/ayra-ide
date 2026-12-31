package panels

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"

	"gioui.org/io/key"
	"github.com/oligo/gvcode/textview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newCommentShell opens src as main.s, to be built by asm, with the editor focused.
func newCommentShell(t *testing.T, asm toolchain.Kind, src string) *testShell {
	t.Helper()
	cfg := config.DefaultConfig()
	ts := &testShell{t: t, dbg: newStubDebugEngine(), w: 1280, h: 800}
	ts.ctrl = app.NewController(cfg, "", "", []toolchain.Backend{stubToolchainBackend{kind: asm}}, ts.dbg, func() { ts.redraws.Add(1) })
	t.Cleanup(ts.ctrl.Close)
	ts.ctrl.SetAssembler(asm)
	require.Equal(t, asm, ts.ctrl.Snapshot().Assembler)
	ts.shell = NewShell(ts.ctrl, nil)
	t.Cleanup(ts.shell.Close)
	file := filepath.Join(t.TempDir(), "main.s")
	require.NoError(t, os.WriteFile(file, []byte(src), 0o644))
	ts.ctrl.OpenPath(file)
	waitUntilTrue(t, "file open", func() bool { ts.frame(); return ts.shell.loadedTabID == "main.s" })
	ts.focus(ts.shell.editor)
	return ts
}

// selectLines selects from column fromCol of the 1-based line from to column toCol
// of line to, with the caret at the end, as a drag downwards does.
func (ts *testShell) selectLines(from, fromCol, to, toCol int) {
	start, _ := ts.shell.editor.ConvertPos(from-1, fromCol)
	end, _ := ts.shell.editor.ConvertPos(to-1, toCol)
	ts.shell.editor.SetCaret(end, start)
	ts.frame()
}

// selection returns the 1-based line and the column of the caret and of the other
// end of the selection.
func (ts *testShell) selection() (caret, anchor [2]int) {
	start, end := ts.shell.editor.Selection()
	at := func(off int) [2]int {
		line, col := lineCol(ts.shell.editor.Text(), off)
		return [2]int{line + 1, col}
	}
	return at(start), at(end)
}

func (ts *testShell) toggleCommentKey() {
	ts.press("/", key.ModCtrl)
	ts.frame()
}

var commentMarkers = map[toolchain.Kind]string{toolchain.KindGAS: "# ", toolchain.KindClang: "# ", toolchain.KindNASM: "; "}

func TestToggleCommentKey(t *testing.T) {
	t.Parallel()
	const src = "_start:\n    mov eax, 60\n\n    syscall\nhelper:\n    ret\n"
	for asm, m := range commentMarkers {
		t.Run(string(asm), func(t *testing.T) {
			t.Parallel()
			ts := newCommentShell(t, asm, src)
			text := func() string {
				t.Helper()
				got := ts.shell.editor.Text()
				require.Equal(t, got, ts.ctrl.Snapshot().ActiveContent, "the editor and the tab differ")
				return got
			}
			ts.ctrl.ToggleBreakpoint("main.s", 1)
			ts.ctrl.ToggleBreakpoint("main.s", 5)

			ts.selectLines(2, 6, 5, 0)
			ts.toggleCommentKey()
			want := "_start:\n    " + m + "mov eax, 60\n\n    " + m + "syscall\nhelper:\n    ret\n"
			require.Equal(t, want, text(), "the line whose column 0 ends the selection is not in it")
			caret, anchor := ts.selection()
			assert.Equal(t, [2]int{5, 0}, caret)
			assert.Equal(t, [2]int{2, 8}, anchor)
			assert.Equal(t, []int{2, 6}, ts.ctrl.Snapshot().Breakpoints)

			ts.toggleCommentKey()
			require.Equal(t, src, text())
			caret, anchor = ts.selection()
			assert.Equal(t, [2]int{5, 0}, caret)
			assert.Equal(t, [2]int{2, 6}, anchor)
			assert.Equal(t, []int{2, 6}, ts.ctrl.Snapshot().Breakpoints)
		})
	}
}

func TestToggleCommentIsOneUndoStep(t *testing.T) {
	t.Parallel()
	ts := newCommentShell(t, toolchain.KindGAS, "a:\n    nop\n    ret\n")
	ts.caretAtLine(1)
	ts.router.Queue(key.EditEvent{Text: "x"})
	ts.frame()
	const typed = "xa:\n    nop\n    ret\n"
	require.Equal(t, typed, ts.shell.editor.Text())

	for name, lines := range map[string][4]int{"one line": {1, 1, 1, 1}, "all lines": {1, 0, 3, 7}} {
		ts.selectLines(lines[0], lines[1], lines[2], lines[3])
		ts.toggleCommentKey()
		commented := ts.shell.editor.Text()
		require.NotEqual(t, typed, commented, name)
		ts.press("Z", key.ModShortcut)
		require.Equal(t, typed, ts.shell.editor.Text(), "%s: one undo", name)
		require.Equal(t, typed, ts.ctrl.Snapshot().ActiveContent, "%s: one undo", name)
		ts.press("Z", key.ModShortcut|key.ModShift)
		require.Equal(t, commented, ts.shell.editor.Text(), "%s: redo", name)
		ts.press("Z", key.ModShortcut)
	}
}

// The editor selects what an undo brings back, and the next key would replace it.
func TestUndoOfTogglesSelectsNothing(t *testing.T) {
	t.Parallel()
	const src = "a:\n    nop\n    ret\nb:\n    nop\n"
	ts := newCommentShell(t, toolchain.KindGAS, src)
	ts.caretAtLine(2)
	ts.toggleCommentKey()
	ts.selectLines(3, 0, 5, 7)
	ts.toggleCommentKey()
	ts.toggleCommentKey()
	ts.caretAtLine(4)
	ts.toggleCommentKey()
	for i := range 4 {
		ts.press("Z", key.ModShortcut)
		assert.Zero(t, ts.shell.editor.SelectionLen(), "undo %d", i+1)
	}
	require.Equal(t, src, ts.shell.editor.Text())
	ts.router.Queue(key.EditEvent{Text: "x"})
	ts.frame()
	assert.Len(t, ts.shell.editor.Text(), len(src)+1, "typing replaced text")
}

func TestToggleCommentKeepsCRLF(t *testing.T) {
	t.Parallel()
	const src = "a:\r\n    nop\r\n    ret"
	ts := newCommentShell(t, toolchain.KindNASM, src)
	ts.caretAtLine(3)
	ts.toggleCommentKey()
	require.Equal(t, "a:\r\n    nop\r\n    ; ret", ts.ctrl.Snapshot().ActiveContent)
	ts.toggleCommentKey()
	require.Equal(t, src, ts.ctrl.Snapshot().ActiveContent)
}

func TestToggleCommentKeepsFolds(t *testing.T) {
	t.Parallel()
	for asm, m := range commentMarkers {
		t.Run(string(asm), func(t *testing.T) {
			t.Parallel()
			src := strings.ReplaceAll(foldSource, "# ", m)
			ts := newCommentShell(t, asm, src)
			ts.ctrl.ToggleBreakpoint("main.s", 10) // the nop of first, in the fold
			all := []textview.FoldRange{foldStart, foldFirst, foldSecond}
			ts.command(app.CmdFoldFunctions)
			require.Equal(t, all, ts.folds())

			// A line above the folds, then one inside a fold.
			ts.caretAtLine(1)
			ts.toggleCommentKey()
			assert.Equal(t, all, ts.folds())
			ts.toggleCommentKey()
			require.True(t, ts.ctrl.ToggleComment("main.s", 13, 13))
			ts.frame()
			assert.Equal(t, all, ts.folds())
			require.True(t, ts.ctrl.ToggleComment("main.s", 13, 13))
			ts.frame()
			require.Equal(t, src, ts.shell.editor.Text())

			// From the line of one function, over its fold, to the next line. Its
			// label is a comment now, so that fold opens: nothing hidden stays so.
			ts.selectLines(10, 0, 15, 0)
			ts.toggleCommentKey()
			assert.Equal(t, []textview.FoldRange{foldStart, foldSecond}, ts.folds())
			lines := strings.Split(ts.shell.editor.Text(), "\n")
			assert.Equal(t, []string{m + "first:", "    " + m + "nop", m + "again:", "    " + m + "jnz again", "    " + m + "ret", "", "second:"}, lines[9:16])
			assert.Equal(t, []int{11}, ts.ctrl.Snapshot().Breakpoints)
			caret, anchor := ts.selection()
			assert.Equal(t, [2]int{15, 0}, caret)
			assert.Equal(t, [2]int{10, 0}, anchor)

			ts.toggleCommentKey()
			assert.Equal(t, src, ts.shell.editor.Text())
			assert.Equal(t, []int{11}, ts.ctrl.Snapshot().Breakpoints)
		})
	}
}

// With the caret on a folded line and nothing selected, only that line is a
// comment afterwards.
func TestToggleCommentOnFoldedLine(t *testing.T) {
	t.Parallel()
	ts := newCommentShell(t, toolchain.KindGAS, foldSource)
	ts.command(app.CmdFoldFunctions)
	ts.caretAtLine(16)
	ts.toggleCommentKey()
	assert.Equal(t, strings.Replace(foldSource, "second:\n", "# second:\n", 1), ts.shell.editor.Text())
	assert.NotContains(t, ts.folds(), foldSecond)
}

func TestToggleCommentWithNothingToToggle(t *testing.T) {
	t.Parallel()
	const src = "/* a\nb */\n\nnop\n"
	ts := newCommentShell(t, toolchain.KindGAS, src)
	for _, line := range []int{1, 2, 3} {
		ts.caretAtLine(line)
		ts.toggleCommentKey()
		assert.Equal(t, src, ts.shell.editor.Text())
		assert.Contains(t, ts.lastLog(), "[comment] nothing to toggle")
	}
}

func TestSelectionAfterToggle(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ before, after string }{ // | caret, [ and ] a selection
		"caret in the text":            {"  no|p", "  # no|p"},
		"caret at the text":            {"  |nop", "  # |nop"},
		"caret in the indent":          {" | nop", " | # nop"},
		"caret in a removed marker":    {"  #| nop", "  |nop"},
		"caret after ação":             {"  # ação|", "  ação|"},
		"selection takes the marker":   {"[nop\n]ret", "[# nop\n]ret"},
		"selection from inside a line": {"n[op\nre]t", "# n[op\n# re]t"},
		"end in a removed marker":      {"[# a\n#] b", "[a\nb]"},
		"end at column 0":              {"[# a\n]# b", "[a\n]# b"},
	} {
		t.Run(name, func(t *testing.T) {
			cut := func(marked string) (text string, from, to int) {
				var plain []rune
				for _, r := range strings.ReplaceAll(marked, "|", "[]") {
					switch r {
					case '[':
						from = len(plain)
					case ']':
						to = len(plain)
					default:
						plain = append(plain, r)
					}
				}
				return string(plain), from, to
			}
			before, from, to := cut(tc.before)
			after, wantFrom, wantTo := cut(tc.after)
			gotFrom, gotTo := selectionAfterToggle(before, after, from, to)
			assert.Equal(t, [2]int{wantFrom, wantTo}, [2]int{gotFrom, gotTo})
			gotTo, gotFrom = selectionAfterToggle(before, after, to, from)
			assert.Equal(t, [2]int{wantFrom, wantTo}, [2]int{gotFrom, gotTo}, "the other way around")
		})
	}
}
