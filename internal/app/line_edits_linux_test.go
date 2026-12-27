package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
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
	c.StartDebug(src, activeTab(c))
	pausedAt("mov eax, 1")

	edit("_start:\n", "# a comment\n\n_start:\n    nop\n")
	got, want := c.Snapshot().ActiveLine, line0("mov eax, 1")+1
	assert.Equal(t, want, got, "after the edit the paused line")
	s := c.Snapshot()
	n := line0("mov eax, 1") + 1
	assert.True(t, s.CoverageLines[n], "executed lines %v lack line %d", s.CoverageLines, n)
	assert.Len(t, s.CoverageLines, 1, "executed lines")
	if assert.NotEmpty(t, s.History) {
		assert.Equal(t, n, s.History[0].Line, "history line")
	}
	c.ToggleBreakpoint(id, line0("nop")) // not in the program, so it cannot stop there
	c.ToggleBreakpoint(id, line0("mov eax, 4"))
	c.StepDebug("continue")
	pausedAt("mov eax, 3")
	c.StepDebug("continue")
	pausedAt("mov eax, 4")

	s = c.Snapshot()
	n = line0("mov eax, 4") + 1
	assert.True(t, s.CoverageLines[n], "executed lines %v lack line %d", s.CoverageLines, n)
	assert.NotEmpty(t, s.HistoryInlays[n], "notes %v lack line %d", s.HistoryInlays, n)

	edit("    mov eax, 2\n", "")
	c.RunToCursor(id, line0("mov eax, 60"))
	pausedAt("mov eax, 60")

	c.StartDebug(src, activeTab(c)) // now the lines are those of the edited text
	stops = c.Snapshot().StopSeq
	pausedAt("nop")
	c.StepDebug("continue")
	pausedAt("mov eax, 3")
}
