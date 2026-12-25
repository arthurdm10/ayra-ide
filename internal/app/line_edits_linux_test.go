package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
)

// While a program is paused, its source can gain and lose lines. The debugger
// still counts the lines that were built.
func TestDebugAfterEditsAboveBreakpoint(t *testing.T) {
	eng := debug.NewGDBEngine()
	if !eng.Available() || !(toolchain.GASBackend{}).Available() {
		t.Skip("as or gdb not available on PATH")
	}
	c := newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, eng)
	src := `.intel_syntax noprefix
.global _start
_start:
    mov eax, 1
    mov eax, 2
    mov eax, 3
    mov eax, 4
    mov edi, 0
    mov eax, 60
    syscall
`
	id := c.NewScratchTab("").ID
	edit := func(old, new string) {
		t.Helper()
		require.Equal(t, 1, strings.Count(src, old), "%q is not in the source once", old)
		src = strings.Replace(src, old, new, 1)
		c.UpdateTabContent(id, src)
	}
	line0 := func(text string) int { return slices.Index(strings.Split(src, "\n"), "    "+text) }
	stops := uint64(0)
	pausedAt := func(text string) {
		t.Helper()
		stops++
		got, want := waitStop(t, c, stops).ActiveLine, line0(text)+1
		require.Equal(t, want, got, "paused at line %d, want %d (%s)", got, want, text)
	}

	c.UpdateTabContent(id, src)
	c.ToggleBreakpoint(id, line0("mov eax, 3"))
	c.StartDebug(src)
	pausedAt("mov eax, 1")

	edit("_start:\n", "# a comment\n\n_start:\n    nop\n")
	got, want := c.Snapshot().ActiveLine, line0("mov eax, 1")+1
	assert.Equal(t, want, got, "after the edit the paused line")
	s := c.Snapshot()
	if n := line0("mov eax, 1") + 1; !s.CoverageLines[n] || len(s.CoverageLines) != 1 || s.History[0].Line != n {
		t.Errorf("executed lines %v and history line %d, want %d", s.CoverageLines, s.History[0].Line, n)
	}
	c.ToggleBreakpoint(id, line0("nop")) // not in the program, so it cannot stop there
	c.ToggleBreakpoint(id, line0("mov eax, 4"))
	c.StepDebug("continue")
	pausedAt("mov eax, 3")
	c.StepDebug("continue")
	pausedAt("mov eax, 4")

	if s := c.Snapshot(); !s.CoverageLines[line0("mov eax, 4")+1] || s.HistoryInlays[line0("mov eax, 4")+1] == "" {
		t.Errorf("executed lines %v and notes %v lack line %d", s.CoverageLines, s.HistoryInlays, line0("mov eax, 4")+1)
	}

	edit("    mov eax, 2\n", "")
	c.RunToCursor(id, line0("mov eax, 60"))
	pausedAt("mov eax, 60")

	c.StartDebug(src) // now the lines are those of the edited text
	stops = c.Snapshot().StopSeq
	pausedAt("nop")
	c.StepDebug("continue")
	pausedAt("mov eax, 3")
}
