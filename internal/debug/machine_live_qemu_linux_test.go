//go:build linux && qemu

package debug

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// running resumes the machine and gives it time to get going.
func (q *qemuSession) running() {
	q.t.Helper()
	require.NoError(q.t, q.eng.Continue())
	waitEvent(q.t, q.ch, EventRunning, qemuTimeout)
	time.Sleep(50 * time.Millisecond)
}

// quiet fails if the session stops or GDB says something within a while.
func (q *qemuSession) quiet() {
	q.t.Helper()
	for over := time.After(300 * time.Millisecond); ; {
		select {
		case ev := <-q.ch:
			if ev.Kind != EventOutput || strings.Contains(ev.Text, "SIGINT") {
				assert.Fail(q.t, "the change shows", "%v %q", ev.Kind, ev.Text)
			}
		case <-over:
			return
		}
	}
}

// Breakpoints and watchpoints can change while the machine runs, without a stop
// that the user sees.
func TestQEMUChangesWhileRunning(t *testing.T) {
	for _, based := range []bool{false, true} {
		t.Run(fmt.Sprintf("based=%v", based), func(t *testing.T) {
			q, first := newQEMUSession(t, inSegment(loopProgram, based))
			at := func(name string) Breakpoint { return Breakpoint{File: q.file, Line: q.line(name)} }
			never := at("loop")
			never.Condition = "$cs == 0x1234"
			q.running()
			for range 10 {
				require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{never}))
				require.NoError(t, q.eng.SetBreakpoints(nil))
			}
			q.quiet()

			var snap Snapshot
			for range 15 {
				snap = q.do(func() error { return q.eng.SetBreakpoints([]Breakpoint{at("body")}) })
				assert.Equal(t, "breakpoint-hit", snap.StopReason)
				assert.Equal(t, q.line("body"), snap.Line)
				require.NoError(t, q.eng.SetBreakpoints(nil))
				snap = q.do(q.eng.StepInstruction)
				assert.Empty(t, snap.Signal, "an interrupt was left over")
				assert.Equal(t, q.line("body")+1, snap.Line)
				require.NoError(t, q.eng.Continue())
			}
			q.do(q.eng.Interrupt)
			snap = q.runTo("body")
			snap = q.do(q.eng.StepInstruction)

			q.running()
			snap = q.do(func() error { return q.eng.SetAddressBreakpoints([]uint64{snap.RIP}) })
			assert.Equal(t, q.line("body")+1, snap.Line)
			require.NoError(t, q.eng.SetAddressBreakpoints(nil))

			q.running()
			snap = q.do(func() error {
				_, err := q.eng.AddWatchpoint(WatchpointSpec{Expr: "0x600", Width: 2})
				return err
			})
			assert.Contains(t, snap.StopReason, "watchpoint")
			w := q.eng.Watchpoints()
			require.Len(t, w, 1)
			require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{never}))
			require.NoError(t, q.eng.RemoveWatchpoint(w[0].ID))
			q.running()
			assert.Equal(t, "SIGINT", q.do(q.eng.Interrupt).Signal, "Pause still works")

			q.running()
			for range 5 { // deleting them while it runs, too
				wp, err := q.eng.AddWatchpoint(WatchpointSpec{Expr: "0x9000", Width: 2})
				require.NoError(t, err)
				require.NoError(t, q.eng.SetAddressBreakpoints([]uint64{first.RIP}))
				require.NoError(t, q.eng.RemoveWatchpoint(wp.ID))
				require.NoError(t, q.eng.SetAddressBreakpoints(nil))
			}
			require.NoError(t, q.eng.SetBreakpoints(nil))
			q.do(q.eng.Interrupt)
			assert.Empty(t, q.eng.Watchpoints())
			rec, err := q.eng.currentSession().conn.command(t.Context(), "-break-list")
			require.NoError(t, err)
			assert.NotContains(t, rec.Line, "bkpt={", "left in GDB")
		})
	}
	t.Run("waiting for an interrupt", func(t *testing.T) {
		q, _ := newQEMUSession(t, ".code16\nsti\n1: hlt\nnop # after\njmp 1b"+bootEnd)
		q.running()
		snap := q.do(func() error { return q.eng.SetBreakpoints([]Breakpoint{{File: q.file, Line: q.line("after")}}) })
		assert.Equal(t, q.line("after"), snap.Line)
	})
	t.Run("halted for good", func(t *testing.T) {
		q, _ := newQEMUSession(t, ".code16\ncli\nhlt\nnop # never\nnop # next\n1: jmp 1b"+bootEnd)
		q.running()
		require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{{File: q.file, Line: q.line("next")}}))
		q.quiet()
	})
	t.Run("pause at the same time", func(t *testing.T) {
		q, _ := newQEMUSession(t, inSegment(loopProgram, false))
		for range 10 {
			q.running()
			changed := make(chan error, 1)
			go func() { changed <- q.eng.SetBreakpoints([]Breakpoint{{File: q.file, Line: q.line("go")}}) }()
			assert.Equal(t, "SIGINT", q.do(q.eng.Interrupt).Signal)
			require.NoError(t, <-changed)
			require.NoError(t, q.eng.SetBreakpoints(nil))
		}
	})
}

// A QEMU that does not obey is killed, so that the session ends.
func TestQEMUQuitOfAStuckServer(t *testing.T) {
	q, _ := newQEMUSession(t, ".code16\nhlt"+bootEnd)
	s := q.eng.currentSession()
	require.NoError(t, syscall.Kill(s.server.Process.Pid, syscall.SIGSTOP))
	s.quitServer()
	waitEvent(t, q.ch, EventExited, qemuTimeout)
	waitClosed(t, q.ch, qemuTimeout)
	qemuGone(t, s)
}

// QEMU must not outlive an IDE that crashes: a running machine keeps a
// processor busy.
func TestQEMUDiesWithTheIDE(t *testing.T) {
	const child = "AYRA_TEST_QEMU_CHILD"
	if os.Getenv(child) != "" {
		q, _ := newQEMUSession(t, ".code16\n1: jmp 1b"+bootEnd)
		q.running()
		fmt.Printf("qemu %d\n", q.eng.currentSession().server.Process.Pid)
		select {}
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestQEMUDiesWithTheIDE$")
	cmd.Env = append(os.Environ(), child+"=1", "TMPDIR="+t.TempDir())
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	defer func() { _, _ = cmd.Process.Kill(), cmd.Wait() }()
	pid := 0
	for sc := bufio.NewScanner(out); pid == 0 && sc.Scan(); {
		if n, ok := strings.CutPrefix(sc.Text(), "qemu "); ok {
			pid, _ = strconv.Atoi(n)
		}
	}
	require.NotZero(t, pid, "the child did not start QEMU")
	alive := func() bool { // a zombie has no command line
		line, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
		return err == nil && len(line) > 0
	}
	time.Sleep(100 * time.Millisecond)
	require.True(t, alive(), "QEMU ended while its parent lives")
	require.NoError(t, cmd.Process.Kill())
	if !assert.Eventually(t, func() bool { return !alive() }, 5*time.Second, 20*time.Millisecond, "QEMU is left") {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}
