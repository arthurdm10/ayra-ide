package debug

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A binary whose symbols elfsafe refuses must still be debuggable.
func TestGDBEngineWithoutELFSymbols(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	eng.sess.syms = nil // what a refused file leaves; the session is stopped

	require.NoError(t, eng.StepInstruction())
	snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	assert.NotZero(t, snap.RIP)
	assert.NotEmpty(t, snap.Registers)
	assert.NotEmpty(t, snap.Stack)
	assert.False(t, snap.LoadBiasKnown)
}
