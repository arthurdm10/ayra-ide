//go:build linux && qemu

package debug

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wakes counts in CX how often a timer interrupt has woken it from its hlt.
const wakes = `.code16
start: xor %cx, %cx
ljmp $SEG, $go - OFF
go: sti
1: hlt # hlt
inc %cx # after
jmp 1b # jmp
nop # other`

// A change interrupts an idle machine just behind its hlt. A breakpoint there is
// reached only when the machine wakes.
func TestQEMUChangesLoseNoPass(t *testing.T) {
	change := func(q *qemuSession, bp Breakpoint, unused string, times int, pause time.Duration) {
		other := Breakpoint{File: q.file, Line: q.line(unused)}
		for range times {
			assert.NoError(q.t, q.eng.SetBreakpoints([]Breakpoint{bp, other}))
			time.Sleep(pause)
			assert.NoError(q.t, q.eng.SetBreakpoints([]Breakpoint{bp}))
			time.Sleep(pause)
		}
	}
	// inOrder fails if a count is there twice, or more than gap in a row are missing.
	inOrder := func(t *testing.T, seen []uint64, atLeast int, gap uint64) {
		t.Helper()
		assert.Greater(t, len(seen), atLeast)
		for i := 1; i < len(seen); i++ {
			if d := (seen[i] - seen[i-1]) & 0xffff; d == 0 || d > 1+gap {
				assert.Fail(t, "a pass is missing or there twice", "%d after %d", seen[i], seen[i-1])
			}
		}
	}
	// during returns the counts that were traced and logged while run changed
	// things, until the machine was paused.
	during := func(q *qemuSession, run func()) (traced, logged []uint64) {
		go func() {
			run()
			assert.NoError(q.t, q.eng.Interrupt())
		}()
		var text strings.Builder
		for over := time.After(10 * time.Second); ; {
			select {
			case ev := <-q.ch:
				switch ev.Kind {
				case EventTrace:
					traced = append(traced, ev.Trace.Values...)
				case EventOutput:
					text.WriteString(ev.Text)
				case EventStopped:
					for _, m := range regexp.MustCompile(`cx=(\d+)`).FindAllStringSubmatch(text.String(), -1) {
						n, _ := strconv.ParseUint(m[1], 10, 64)
						logged = append(logged, n)
					}
					assert.Equal(q.t, "SIGINT", ev.Snapshot.Signal)
					assert.LessOrEqual(q.t, strings.Count(text.String(), "SIGINT"), 1)
					return traced, logged
				}
			case <-over:
				require.FailNow(q.t, "no stop")
			}
		}
	}

	t.Run("traced", func(t *testing.T) {
		q, _ := newQEMUSession(t, inSegment(wakes+bootEnd, false))
		trace := Breakpoint{File: q.file, Line: q.line("after"), TraceID: 7, TraceExprs: "$rcx"}
		require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{trace}))
		require.NoError(t, q.eng.Continue())
		traced, _ := during(q, func() { change(q, trace, "other", 10, 70*time.Millisecond) })
		inOrder(t, traced, 15, 0)
	})
	t.Run("logged in a fast loop", func(t *testing.T) {
		q, _ := newQEMUSession(t, inSegment(loopProgram, false))
		log := Breakpoint{File: q.file, Line: q.line("body"), LogMessage: "cx={$rcx:d}"}
		require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{log}))
		require.NoError(t, q.eng.Continue())
		_, logged := during(q, func() { change(q, log, "go", 20, 10*time.Millisecond) })
		inOrder(t, logged, 50, 1) // see docs/tech-debt.md
	})
	for _, based := range []bool{false, true} {
		t.Run("counted, based="+strconv.FormatBool(based), func(t *testing.T) {
			q, _ := newQEMUSession(t, inSegment(wakes+bootEnd, based))
			counted := Breakpoint{File: q.file, Line: q.line("after"), IgnoreCount: 30}
			require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{counted}))
			require.NoError(t, q.eng.Continue())
			change(q, counted, "other", 7, 60*time.Millisecond)
			snap := q.do(func() error { return nil })
			r, _ := regValue(snap, "RCX")
			assert.EqualValues(t, 30, r.Value&0xffff)
		})
		t.Run("continued from there, based="+strconv.FormatBool(based), func(t *testing.T) {
			q, _ := newQEMUSession(t, inSegment(wakes+bootEnd, based))
			bp := Breakpoint{File: q.file, Line: q.line("after")}
			require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{bp}))
			for pass := range uint64(6) {
				snap := q.do(q.eng.Continue) // from the pass before, where it has stopped
				if pass%2 == 1 {
					require.NoError(t, q.eng.Continue())
					other := Breakpoint{File: q.file, Line: q.line("other")}
					snap = q.do(func() error { return q.eng.SetBreakpoints([]Breakpoint{bp, other}) })
					require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{bp}))
				}
				r, _ := regValue(snap, "RCX")
				assert.Equal(t, pass+pass/2+pass%2, r.Value&0xffff)
				assert.Equal(t, "breakpoint-hit", snap.StopReason)
			}
		})
	}
}
