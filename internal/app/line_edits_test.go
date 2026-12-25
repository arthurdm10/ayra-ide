package app

import (
	"maps"
	"slices"
	"testing"

	"asm-ide/internal/config"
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
			if got != tt.want || kept == tt.lost {
				t.Errorf("line %d -> %d, kept %t; want %d, kept %t", tt.line, got, kept, tt.want, !tt.lost)
			}
		})
	}
}

func TestBreakpointsFollowEdits(t *testing.T) {
	t.Parallel()
	c := newTestController(t, config.DefaultConfig(), nil, nil)
	id := c.NewScratchTab("").ID
	c.UpdateTabContent(id, "a\nb\nc\nd\n")
	c.ToggleBreakpoint(id, 1)
	if err := c.SetBreakpointOptions(id, 3, BreakpointOptions{Condition: "$rax == 1"}); err != nil {
		t.Fatal(err)
	}

	check := func(step string, want ...int) {
		t.Helper()
		if got := c.Snapshot().Breakpoints; !slices.Equal(got, want) {
			t.Fatalf("%s: breakpoints = %v, want %v", step, got, want)
		}
	}
	c.UpdateTabContent(id, "a\nX\nb\nc\nd\n")
	check("insert a line", 3, 5)
	if opts, _ := c.BreakpointAt(id, 4); opts.Condition != "$rax == 1" {
		t.Errorf("the condition did not move with its breakpoint: %+v", opts)
	}
	c.mu.Lock()
	c.diags = []Diagnostic{{DocID: id, Line: 5}, {DocID: "other", Line: 5}}
	c.mu.Unlock()
	c.UpdateTabContent(id, "a\nX\nc\nd\n")
	if d := c.Snapshot().Diagnostics; d[0].Line != 4 || d[1].Line != 5 {
		t.Errorf("error marks at %d and %d, want 4 and 5", d[0].Line, d[1].Line)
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
		if got := c.builtLineLocked("m", line); got != built[line] {
			t.Errorf("built line of %d = %d, want %d", line, got, built[line])
		}
	}
	for line, want := range map[int]int{0: 0, 1: 0, 2: 2, 3: 3, 4: 6} {
		if got := c.editorLineLocked("m", line); got != want {
			t.Errorf("editor line of %d = %d, want %d", line, got, want)
		}
	}
	if c.activeLine != 3 {
		t.Errorf("paused line = %d, want 3", c.activeLine)
	}
	if got := c.builtLineLocked("other", 9); got != 9 {
		t.Errorf("unedited document: %d, want 9", got)
	}
}
