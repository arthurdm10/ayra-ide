package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// RecordAndReplay builds like StartDebug, runs the program once under
// `rr record` on the console terminal, and opens a debug session that
// replays that run. Console input and Interrupt go to the program while it
// is recorded; Stop discards the recording.
func (c *Controller) RecordAndReplay(src, tabID string) {
	c.startDebug(src, tabID, startOptions{replay: true})
}

// recordedRun is what the recording in br's build directory was made from.
type recordedRun struct {
	br       *toolchain.BuildResult
	plan     buildPlan // Req.Source is the text that was built, also for a file on disk
	included []lang.IncludedSource
}

// newRecordedRun describes a run of plan, whose main source is read from path
// when plan holds no text. root is the resolved source root.
func newRecordedRun(br *toolchain.BuildResult, plan buildPlan, path, root string) recordedRun {
	plan.Req.Source = builtSourceText(plan.Req.Source, path)
	return recordedRun{br: br, plan: plan, included: readIncludes(plan, plan.Req.Source, root)}
}

// recordRun records one run of br's program into its build directory and
// returns the trace. ok is false when there is nothing to replay: it has then
// ended cs, removed the build and reported why. timeout 0 means no limit.
func (c *Controller) recordRun(gen uint64, rrPath string, br *toolchain.BuildResult, plan buildPlan, cs *consoleSession, timeout time.Duration) (traceDir string, ok bool) {
	discard := func() {
		c.endConsole(cs) // first, so rr's own message is logged above ours
		_ = br.Cleanup()
	}
	traceDir = filepath.Join(br.WorkDir, toolchain.ReplayTraceDir)
	ctx, cancel := context.WithCancel(c.baseCtx)
	defer cancel()

	// Published only while current: a Stop before this has no cancel to call.
	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		discard()
		c.AppendLog("[rr] recording stopped")
		return "", false
	}
	c.console = cs
	c.runCancel = cancel
	c.statusKind = statusWarn
	c.statusText = "Recording (rr)…"
	c.mu.Unlock()
	c.notify()

	args := append([]string{"record", "-o", traceDir, br.BinaryPath}, plan.Args...)
	res, err := toolchain.RunConsole(ctx, rrPath, args, plan.WorkDir, cs.slave, toolchain.RunLimit{Wall: timeout})

	c.mu.Lock()
	c.console = nil
	c.runCancel = nil
	stopped := ctx.Err() != nil || c.closed || c.debugGen != gen
	c.mu.Unlock()

	fail := func(status, msg string) (string, bool) {
		discard()
		c.setDebugStatus(gen, statusErr, status)
		c.AppendLog(msg)
		return "", false
	}
	switch {
	case stopped:
		discard()
		c.AppendLog("[rr] recording stopped")
		return "", false
	case err != nil:
		return fail("Recording failed", "[rr] "+err.Error())
	case res.TimedOut:
		return fail("Recording timed out", fmt.Sprintf("[rr] recording killed after %v (toolchain.run_timeout_sec; 0 = no limit)", timeout))
	}
	if _, err := os.Stat(filepath.Join(traceDir, "version")); err != nil {
		return fail("Recording failed", "[rr] rr did not produce a recording (its message is above)")
	}

	// rr exits with the program's code, or dies of the program's signal.
	if res.ExitCode < 0 {
		c.AppendLog("[rr] recorded a run ended by a signal; replaying")
	} else {
		c.AppendLog(fmt.Sprintf("[rr] recorded exit code = %d; replaying", res.ExitCode))
	}
	c.setDebugStatus(gen, statusWarn, "Starting debugger...")
	return traceDir, true
}

// setDebugStatus is setStatus for debug session gen: once a Stop or a newer
// action superseded it, the status is theirs.
func (c *Controller) setDebugStatus(gen uint64, kind, msg string) {
	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		return
	}
	c.statusKind = kind
	c.statusText = msg
	c.mu.Unlock()
	c.notify()
}
