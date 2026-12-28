package app

import (
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
			got, kept := typedEdits(tt.old, tt.new).shift(tt.line)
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
// TestUndoBringsBreakpointsBack: each step gives the text an edit or an undo
// leaves, and the breakpoints wanted then.
func TestUndoBringsBreakpointsBack(t *testing.T) {
	t.Parallel()
	const src = "a\nb\nc\nd\n"
	type step struct {
		text   string
		toggle int // 1-based line to toggle afterwards, or 0
		want   []int
	}
	for name, steps := range map[string][]step{
		"deleted line":              {{"a\nc\nd\n", 0, []int{2}}, {src, 0, []int{2, 3}}, {"a\nc\nd\n", 0, []int{2}}, {src, 0, []int{2, 3}}},
		"deleted lines":             {{"a\nd\n", 0, nil}, {src, 0, []int{2, 3}}},
		"one after the other":       {{"a\nc\nd\n", 0, []int{2}}, {"a\nd\n", 0, nil}, {"a\nc\nd\n", 0, []int{2}}, {src, 0, []int{2, 3}}},
		"another edit between":      {{"a\nc\nd\n", 0, []int{2}}, {"x\na\nc\nd\n", 0, []int{3}}, {"a\nc\nd\n", 0, []int{2}}, {src, 0, []int{2, 3}}},
		"last step keeps the lines": {{"a\nc\nd\n", 0, []int{2}}, {"a\n\nc\nd\n", 0, []int{3}}, {src, 0, []int{2, 3}}},
		"never the same text":       {{"a\nc\nd\n", 0, []int{2}}, {"a\nB\nc\nd\n", 0, []int{3}}},
		"joined with the line above": {
			{"ab\nc\nd\n", 0, []int{1, 2}}, {src, 0, []int{2, 3}},
		},
		"joined, then removed by the user": {
			{"ab\nc\nd\n", 1, []int{2}}, {src, 0, []int{3}},
		},
		"another one set meanwhile": {{"a\nc\nd\n", 3, []int{2, 3}}, {src, 0, []int{2, 3, 4}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newTestController(t, config.DefaultConfig(), nil, nil)
			id := c.NewScratchTab("").ID
			c.UpdateTabContent(id, src)
			opts := BreakpointOptions{Condition: "$rax == 1"}
			require.NoError(t, c.SetBreakpointOptions(id, 1, opts))
			c.ToggleBreakpoint(id, 2)
			for i, s := range steps {
				c.UpdateTabContent(id, s.text)
				if s.toggle > 0 {
					c.ToggleBreakpoint(id, s.toggle-1)
				}
				assert.Equal(t, s.want, c.Snapshot().Breakpoints, "step %d", i+1)
			}
			if got, set := c.BreakpointAt(id, 1); set && steps[len(steps)-1].text == src {
				assert.Equal(t, opts, got)
			}
		})
	}
}

func TestRemovedBreakpointsAreBounded(t *testing.T) {
	t.Parallel()
	c := newTestController(t, config.DefaultConfig(), nil, nil)
	id := c.NewScratchTab("").ID
	for i := range maxRemovedEdits + 5 {
		c.UpdateTabContent(id, strings.Repeat("x", i)+"\nb")
		c.ToggleBreakpoint(id, 1)
		c.UpdateTabContent(id, strings.Repeat("x", i))
		c.mu.Lock()
		delete(c.breakpoints, id)
		c.mu.Unlock()
	}
	assert.Len(t, c.removedBPs[id], maxRemovedEdits)
}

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

// Another program can change a file in several places. Everything that is on a
// line between them has to stay on that line's text.
func TestReloadWithLinesAddedInTwoPlaces(t *testing.T) {
	t.Parallel()
	const (
		id  = "src/main.s"
		old = "_start:\n    nop\n    mov eax, 1\n    nop\n    mov eax, 60\n    syscall\n"
		// Two lines above "mov eax, 1", one below it, and one line less at the end.
		changed = "# new\n_start:\n    push 1\n    nop\n    mov eax, 1\n    pop rax\n    nop\n    mov eax, 60\n"
	)
	for _, discard := range []bool{false, true} {
		ctrl, root := openEntryWorkspace(t, "{}")
		file := filepath.Join(root, id)
		ctrl.UpdateTabContent(id, old)
		require.NoError(t, ctrl.SaveTab(id))
		ctrl.ToggleBreakpoint(id, 2) // 0-based: mov eax, 1
		ctrl.ToggleBreakpoint(id, 3) // the nop below it, which is in the text twice
		recordStop(ctrl, id, 3)
		ctrl.mu.Lock()
		ctrl.trace = TraceState{ID: 1, Spec: TraceSpec{DocID: id, Line: 3}}
		ctrl.stopDocID, ctrl.activeLine = id, 3
		ctrl.diags = []Diagnostic{{DocID: id, Line: 3}}
		ctrl.builtLines = map[string][]int{}
		ctrl.mu.Unlock()

		if discard {
			ctrl.UpdateTabContent(id, old+"# mine\n")
		}
		require.NoError(t, os.WriteFile(file, []byte(changed), 0o644))
		if discard {
			require.NoError(t, ctrl.SaveTab(id))
			_, err := ctrl.ResolveUnsaved(UnsavedDiscard)
			require.NoError(t, err)
		} else {
			ctrl.CheckDisk()
		}

		s := ctrl.Snapshot()
		require.Equal(t, changed, s.ActiveContent)
		assert.Equal(t, []int{5, 7}, s.Breakpoints, "breakpoints")
		assert.Equal(t, 5, s.Trace.Spec.Line, "trace")
		assert.Equal(t, map[int]bool{5: true}, s.CoverageLines, "executed lines")
		assert.Contains(t, s.HistoryInlays, 5, "notes")
		if assert.Len(t, s.Diagnostics, 1) {
			assert.Equal(t, 5, s.Diagnostics[0].Line, "error marks")
		}
		ctrl.mu.Lock()
		assert.Equal(t, 5, ctrl.activeLine, "paused line")
		for line, built := range []int{0, 0, 1, 0, 2, 3, 0, 4, 5} {
			assert.Equal(t, built, ctrl.builtLineLocked(id, line), "built line of %d", line)
		}
		ctrl.mu.Unlock()
	}
}

// A kept line outside the edits has the same text in both versions, and the
// edits account for every line.
func TestReloadEditsMatchTheTexts(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		var a, b []string
		for range rng.IntN(30) {
			line := string(rune('a' + rng.IntN(20)))
			if rng.IntN(5) > 0 {
				a = append(a, line)
			}
			if rng.IntN(5) > 0 {
				b = append(b, line)
			}
		}
		old, changed := strings.Join(a, "\n"), strings.Join(b, "\n")
		a, b = strings.Split(old, "\n"), strings.Split(changed, "\n")
		edits := reloadEdits(old, changed)
		edited := map[int]bool{}
		grown := 0
		for _, e := range edits {
			for i := range e.old {
				edited[e.at+i] = true
			}
			grown += e.new - e.old
		}
		require.Equal(t, len(b)-len(a), grown, "%q -> %q: %v", old, changed, edits)
		for i, text := range a {
			if edited[i+1] {
				continue
			}
			to, kept := edits.shift(i + 1)
			require.True(t, kept, "%q -> %q: %v, line %d", old, changed, edits, i+1)
			require.Equal(t, text, b[to-1], "%q -> %q: %v, line %d", old, changed, edits, i+1)
		}
	}
}

// BenchmarkLineEdits compares a key that adds a line with a reload of a large
// file changed all over.
func BenchmarkLineEdits(b *testing.B) {
	lines := make([]string, 100_000)
	for i := range lines {
		lines[i] = "    mov eax, " + strings.Repeat("1", i%7) + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676%26))
	}
	old := strings.Join(lines, "\n")
	typed := strings.Join(slices.Insert(slices.Clone(lines), 50_000, ""), "\n")
	for i := 0; i < len(lines); i += 10 {
		lines[i] += "\n    nop"
	}
	reloaded := strings.Join(lines, "\n")
	b.Run("typed", func(b *testing.B) {
		for b.Loop() {
			typedEdits(old, typed)
		}
	})
	b.Run("reloaded", func(b *testing.B) {
		for b.Loop() {
			reloadEdits(old, reloaded)
		}
	})
}
