package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"

	"github.com/oligo/gvcode"
	"github.com/stretchr/testify/assert"
)

// The part of a line that a completion replaces is found from the caret alone,
// so what stands above must only move it.
func TestCompletionPrefixRange(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, before, after string
		line, column, start int
	}{
		{"first line", "mo", "\nret", 0, 0, 0},
		{"after other lines", "# é😀\n/* a\nb */\n    mov %ra", "x, 1\n", 3, 8, 23},
		{"in a line that a comment joins", "mov /* a\né */ %ra", "", 1, 5, 14},
		{"at the end after a line end", "nop\n", "", 1, 0, 4},
		{"include", "nop\n.include \"é/in", "\"\n", 1, 10, 14},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts := newTestShell(t, nil)
			ts.shell.editor.SetText(tc.before + tc.after)
			ts.shell.refreshSyntaxFlavor(toolchain.KindGAS)
			policy := &asmTriggerPolicy{shell: ts.shell}
			caret := len([]rune(tc.before))
			got := policy.PrefixRange(gvcode.Trigger{}, gvcode.AutoTrigger, gvcode.CompletionContext{Position: gvcode.Position{Runes: caret}})
			assert.Equal(t, gvcode.EditRange{
				Start: gvcode.Position{Line: tc.line, Column: tc.column, Runes: tc.start},
				End:   gvcode.Position{Line: tc.line, Column: tc.column + caret - tc.start, Runes: caret},
			}, got)
		})
	}
}
