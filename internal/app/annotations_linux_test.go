package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func gdbAnnotationController(t *testing.T) *Controller {
	t.Helper()
	eng := debug.NewGDBEngine()
	if !eng.Available() || !(toolchain.GASBackend{}).Available() {
		t.Skip("as or gdb not available on PATH")
	}
	return newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, eng)
}

// continueTo resumes the stopped session and waits for the stop on line.
func continueTo(t *testing.T, c *Controller, line int) {
	t.Helper()
	seq := c.Snapshot().StopSeq
	c.StepDebug("continue")
	waitUntil(t, 10*time.Second, "next stop", func() bool {
		s := c.Snapshot()
		return s.DebugState == DebugStopped && s.StopSeq > seq
	})
	require.Equal(t, line, c.Snapshot().Debug.Line, "logs %v", c.Snapshot().Logs)
}

// A user breakpoint on the line of the ASSERT's instruction is the one GDB
// names, once per pass, and the ASSERT is reported all the same.
func TestGDBAssertSharingAUserBreakpoint(t *testing.T) {
	const src = ".global _start\n_start:\n    nop\n    mov $2, %ecx\nagain:\n# ASSERT $rcx == 0\n    nop\n    loop again\n    mov $60, %eax\n    syscall\n"
	c := gdbAnnotationController(t)
	c.ToggleBreakpoint(c.Snapshot().ActiveTabID, 6) // the nop under the comment
	c.StartDebug(src, c.Snapshot().ActiveTabID)
	waitUntil(t, 20*time.Second, "entry stop", func() bool {
		s := c.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})

	for pass := 1; pass <= 2; pass++ {
		continueTo(t, c, 7)
		assert.Len(t, logsWith(c, "[assert] FAILED line 6: $rcx == 0"), pass, "logs %v", c.Snapshot().Logs)
	}
}
