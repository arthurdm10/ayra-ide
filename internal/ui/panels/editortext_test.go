package panels

import (
	"math/rand/v2"
	"strings"
	"testing"

	"gioui.org/io/key"
	"github.com/oligo/gvcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertSourceText requires that the cached text is what the editor holds.
func assertSourceText(tb testing.TB, ts *testShell, step string) {
	tb.Helper()
	want := ts.shell.editor.Text()
	// Not Equal: a diff of a long source says nothing.
	require.True(tb, ts.shell.sourceText() == want, "stale text after %s", step)
}

func TestSourceTextFollowsEveryEdit(t *testing.T) {
	ts := newTestShell(t, nil)
	ed := ts.shell.editor
	// A chunk far smaller than the text, so that changes fall on both sides of
	// borders, which also split runes.
	const chunk = 64
	ts.shell.textBuf = make([]byte, chunk)
	text := strings.Repeat("    mov rax, 1 # ação 😀\r\n", 40)
	ed.SetText(text)
	assertSourceText(t, ts, "SetText")

	rng := rand.New(rand.NewPCG(1, 2))
	pick := []string{"a", "b", "é", "€", "😀", "\n", "\"", "/*", "*/", "", "mov rax", "aa"}
	for i := range 2_000 {
		n := ed.Len()
		start := rng.IntN(n + 1)
		if i%5 == 0 && n > 0 { // the last rune, and around a chunk border
			start = []int{n - 1, chunk - 2, chunk, 0}[rng.IntN(4)]
		}
		switch rng.IntN(8) {
		case 0:
			ed.SetCaret(start, min(start+rng.IntN(4), n))
			ed.Insert(pick[rng.IntN(len(pick))])
		case 1:
			ed.SetCaret(start, start)
			ed.Delete(rng.IntN(5) - 2)
		case 2: // same length, which Len does not tell apart
			ed.ReplaceAll([]gvcode.TextRange{{Start: start, End: min(start+1, n)}}, "z")
		case 3: // same runes, other bytes
			ed.ReplaceAll([]gvcode.TextRange{{Start: start, End: min(start+1, n)}}, "é")
		case 4:
			ed.TextView().Source().Undo()
		case 5:
			ed.TextView().Source().Redo()
		default:
			ed.SetCaret(start, min(start+1, n))
			ed.Insert(pick[rng.IntN(len(pick))])
		}
		assertSourceText(t, ts, "a random edit")
	}
}

func TestSourceTextFollowsOtherEditors(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.shell.editor.SetText("one")
	assertSourceText(t, ts, "SetText")
	other := &gvcode.Editor{}
	other.SetText("two") // as long as the first
	ts.shell.editor = other
	assertSourceText(t, ts, "another editor")
	other.SetText("")
	assertSourceText(t, ts, "emptying")
}

func TestSourceTextFollowsEditsDrainedByLayout(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.shell.editor.SetText("abc")
	ts.focus(ts.shell.editor)
	assertSourceText(t, ts, "SetText")
	ts.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 1}, Text: "x"})
	ts.frame()
	assert.True(t, strings.HasPrefix(ts.shell.sourceText(), "x"), "typing does not reach the editor")
	assertSourceText(t, ts, "typing")
}

func TestSourceTextAllocs(t *testing.T) {
	ts := largeEditor(t)
	ts.shell.sourceText()
	assert.Zero(t, testing.AllocsPerRun(10, func() { ts.shell.sourceText() }), "an unchanged text was copied")
}
