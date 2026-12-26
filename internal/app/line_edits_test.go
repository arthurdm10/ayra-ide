package app

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
)

func TestLineEditShift(t *testing.T) {
	t.Parallel()
	const src = "a\nb\nc\nd\ne\n"
	tests := []struct {
		name, old, new string
		line, want     int
		lost           bool
	}{
		{"same line count", src, "a\nX\nc\nd\ne\n", 3, 3, false},
		{"insert above", src, "a\nX\nY\nb\nc\nd\ne\n", 3, 5, false},
		{"insert below", src, "a\nb\nc\nd\nX\ne\n", 3, 3, false},
		{"insert first", src, "X\n" + src, 1, 2, false},
		{"Enter at the start of the line", src, "a\nb\n\nc\nd\ne\n", 3, 4, false},
		{"Enter at the end of the line", src, "a\nb\nc\n\nd\ne\n", 3, 3, false},
		{"split the line", "a\nmov rax\nc", "a\nmov \nrax\nc", 2, 2, false},
		{"delete above", src, "a\nc\nd\ne\n", 3, 2, false},
		{"delete the line", src, "a\nb\nd\ne\n", 3, 0, true},
		{"delete around the line", src, "a\ne\n", 3, 0, true},
		{"join with the line above", src, "a\nbc\nd\ne\n", 3, 2, true},
		{"join with the line below", src, "a\nb\ncd\ne\n", 3, 3, false},
		{"empty the file", src, "", 3, 0, true},
		{"last line without newline", "a\nb", "X\na\nb", 2, 3, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, kept := tt.line, true
			if e, ok := diffLines(tt.old, tt.new); ok {
				got, kept = e.shift(tt.line)
			}
			assert.Equal(t, tt.want, got, "line %d -> %d, kept %t; want %d, kept %t", tt.line, got, kept, tt.want, !tt.lost)
			assert.NotEqual(t, tt.lost, kept, "line %d -> %d, kept %t; want %d, kept %t", tt.line, got, kept, tt.want, !tt.lost)
		})
	}
}

func TestBreakpointsFollowEdits(t *testing.T) {
	t.Parallel()
	c := newTestController(t, config.DefaultConfig(), nil, nil)
	id := c.NewScratchTab("").ID
	c.UpdateTabContent(id, "a\nb\nc\nd\n")
	c.ToggleBreakpoint(id, 1)
	require.NoError(t, c.SetBreakpointOptions(id, 3, BreakpointOptions{Condition: "$rax == 1"}))

	check := func(step string, want ...int) {
		t.Helper()
		got := c.Snapshot().Breakpoints
		require.True(t, slices.Equal(got, want), "%s: breakpoints = %v, want %v", step, got, want)
	}
	c.UpdateTabContent(id, "a\nX\nb\nc\nd\n")
	check("insert a line", 3, 5)
	opts, _ := c.BreakpointAt(id, 4)
	assert.Equal(t, "$rax == 1", opts.Condition, "the condition did not move with its breakpoint: %+v", opts)
	c.mu.Lock()
	c.diags = []Diagnostic{{DocID: id, Line: 5}, {DocID: "other", Line: 5}}
	c.mu.Unlock()
	c.UpdateTabContent(id, "a\nX\nc\nd\n")
	d := c.Snapshot().Diagnostics
	if assert.Equal(t, 4, d[0].Line, "error marks") {
		assert.Equal(t, 5, d[1].Line, "error marks")
	}
	check("delete a line with a breakpoint", 4)
	c.UpdateTabContent(id, "")
	check("empty the file")
}

// The lines a debug session knows are those of the text that was built.
func TestBuiltLinesFollowEdits(t *testing.T) {
	t.Parallel()
	c := newTestController(t, config.DefaultConfig(), nil, nil)
	c.builtLines = map[string][]int{}
	c.stopDocID, c.activeLine = "m", 3
	texts := []string{"a\nb\nc\nd", "a\nX\nb\nc\nd", "X\nb\nc\nd", "X\nb\nc\nY\nZ\nd"}
	for i := range len(texts) - 1 {
		c.linesEditedLocked("m", texts[i], texts[i+1])
	}
	built := map[int]int{0: 0, 1: 0, 2: 2, 3: 3, 4: 0, 5: 0, 6: 4, 7: 0}
	for _, line := range slices.Sorted(maps.Keys(built)) {
		assert.Equal(t, built[line], c.builtLineLocked("m", line), "built line of %d", line)
	}
	for line, want := range map[int]int{0: 0, 1: 0, 2: 2, 3: 3, 4: 6} {
		assert.Equal(t, want, c.editorLineLocked("m", line), "editor line of %d", line)
	}
	assert.Equal(t, 3, c.activeLine, "paused line")
	assert.Equal(t, 9, c.builtLineLocked("other", 9), "unedited document")
}
