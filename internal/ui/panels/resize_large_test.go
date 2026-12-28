package panels

import (
	"testing"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The first key after the editor's width changed must not lay out 50,000 lines
// again, which takes over half a second.
func TestTypingAfterResizeKeepsLargeLayout(t *testing.T) {
	ts := largeEditor(t)
	ts.focus(ts.shell.editor)
	layout := ts.shell.editor.TextView().TextLayout()
	require.Greater(t, len(layout.Lines), 40_000)
	require.NotEmpty(t, layout.Lines[40_000].Glyphs)
	glyph := layout.Lines[40_000].Glyphs[0]
	width := ts.shell.editor.TextView().Viewport().Dx()

	ts.w -= 180
	ts.router.Queue(key.EditEvent{Range: key.Range{Start: len(typingLine), End: len(typingLine)}, Text: "x"})
	ts.frame()
	ts.frame() // the edit came before the new width was known
	ts.router.Queue(key.EditEvent{Range: key.Range{Start: len(typingLine), End: len(typingLine)}, Text: "y"})
	ts.frame()
	require.Less(t, ts.shell.editor.TextView().Viewport().Dx(), width, "the editor did not get narrower")
	require.Contains(t, ts.shell.editor.Text()[:2*len(typingLine)], "yx", "typing does not reach the editor")
	assert.Same(t, glyph, ts.shell.editor.TextView().TextLayout().Lines[40_000].Glyphs[0], "a new width laid the text out again")
}
