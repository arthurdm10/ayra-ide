package panels

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/layout"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignatureHelpStaysOffTheCaretLine(t *testing.T) {
	t.Parallel()
	const line = "    add rax, \n"
	for _, scale := range []float32{1, 2} {
		for _, row := range []int{0, 8} {
			t.Run(fmt.Sprintf("scale %v line %d", scale, row+1), func(t *testing.T) {
				t.Parallel()
				ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = scale })
				ts.shell.editor.SetText(strings.Repeat(line, 200))
				ts.focus(ts.shell.editor)
				caret := row*len(line) + len(line) - 1
				ts.shell.editor.SetCaret(caret, caret)
				ts.frame()
				ts.frame()
				require.True(t, ts.shell.sigHelpActive)

				tv := ts.shell.editor.TextView()
				size := tv.Viewport().Size()
				size.X += ts.shell.editor.GutterWidth()
				var ops op.Ops
				gtx := layout.Context{Ops: &ops, Constraints: layout.Exact(size)}
				gtx.Metric = uitheme.ScaleMetric(newTestLayoutContext(&ops, &ts.router, 1, 1).Metric, scale)
				hint := ts.shell.layoutSigHelpOverlay(gtx)
				require.False(t, hint.Empty())

				// The line of the caret, from the box of the space before it.
				regions := tv.Regions(caret-1, caret, nil)
				require.Len(t, regions, 1)
				box := regions[0].Bounds
				leading := max(tv.GetLineHeight().Ceil()-box.Dy(), 0)
				top, bottom := box.Min.Y-(leading+1)/2, box.Max.Y+leading/2
				caretLine := image.Rect(0, top, size.X, bottom)

				assert.False(t, hint.Overlaps(caretLine), "hint %v covers the caret's line %v", hint, caretLine)
				assert.True(t, hint.In(image.Rectangle{Max: size}), "hint %v leaves the editor %v", hint, size)
				slack := gtx.Dp(4)
				if row == 0 {
					assert.InDelta(t, bottom, hint.Min.Y, float64(slack), "want just below the line")
				} else {
					assert.InDelta(t, top, hint.Max.Y, float64(slack), "want just above the line")
				}

				tv.ScrollRel(0, 2*size.Y) // the caret's line leaves the view
				assert.Empty(t, ts.shell.layoutSigHelpOverlay(gtx), "hint without its line")
			})
		}
	}
}
