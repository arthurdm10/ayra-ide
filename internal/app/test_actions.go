package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

const (
	defaultTestsDir    = "tests"
	defaultTestTimeout = 10 * time.Second
)

// RunTestcases builds src as tab tabID like RunBuildAndExec and runs it
// with the project's args once per NAME.out fixture in the project's tests
// directory, logging one verdict per case. While a lesson is active it builds
// the lesson's own program instead, whatever src and tabID are. Each case is
// limited by toolchain.run_timeout_sec, or 10 s when that is 0. StopDebug ends
// the batch, and so does replacing the workspace. It is ignored while another background operation runs.
func (c *Controller) RunTestcases(src, tabID string) {
	c.mu.Lock()
	if c.refuseBusyLocked() {
		c.mu.Unlock()
		c.notify()
		return
	}
	root := c.ws.Root()
	if root == "" {
		c.mu.Unlock()
		c.AppendLog("[test] open a folder to run testcases (expects a tests/ directory)")
		return
	}
	if c.refuseMachineLocked("[test] testcases") {
		c.mu.Unlock()
		c.notify()
		return
	}
	lesson := c.activeVariant != nil
	if lesson {
		src, tabID = "", c.activeVariant.EntryFile
	}
	plan, ok := c.prepareBuildLocked(src, tabID, lesson)
	if !ok {
		c.mu.Unlock()
		c.notify()
		return
	}
	c.busy = true
	kind := c.currentAssemblerLocked()
	backend := c.backends[kind]
	timeout := cmp.Or(time.Duration(c.cfg.Toolchain.RunTimeoutSec)*time.Second, defaultTestTimeout)
	dir := cmp.Or(c.ws.Project().TestsDir, defaultTestsDir)
	wasDebugging, dbg, prevBuild := c.stopDebugLocked()
	c.statusKind = statusWarn
	c.statusText = "Running testcases..."
	ctx, cancel := context.WithCancel(c.baseCtx)
	c.testCancel = cancel
	c.tests = nil

	c.wg.Go(func() {
		defer c.finishBusy()
		defer func() {
			cancel()
			c.mu.Lock()
			c.testCancel = nil
			c.mu.Unlock()
		}()

		if wasDebugging && dbg != nil {
			dbg.Stop()
		}
		if prevBuild != nil {
			_ = prevBuild.Cleanup()
		}
		// stopped reports whether StopDebug or Close ended the batch.
		stopped := func() bool {
			if ctx.Err() == nil {
				return false
			}
			if !c.isClosed() {
				c.setStatus(statusIdle, "Testcases stopped")
				c.AppendLog("[test] stopped")
			}
			return true
		}
		fail := func(msg string) {
			c.setStatus(statusErr, "Testcases not run")
			c.AppendLog("[test] " + msg)
		}

		cases, err := loadProjectTests(root, dir)
		if err != nil {
			fail(err.Error())
			return
		}
		if len(cases) == 0 {
			c.setStatus(statusWarn, "No testcases")
			c.AppendLog(fmt.Sprintf("[test] no testcases in %s/ (add NAME.out, optional NAME.in and NAME.exit)", strings.TrimSuffix(dir, "/")))
			return
		}
		if backend == nil || !backend.Available() {
			fail(fmt.Sprintf("assembler %s is not available", kind))
			return
		}

		buildCtx, cancelBuild := context.WithTimeout(ctx, defaultBuildTimeout)
		defer cancelBuild()
		br, err := backend.Build(buildCtx, plan.Req)
		defer func() {
			if br != nil {
				_ = br.Cleanup()
			}
		}()
		if stopped() {
			return
		}
		if err != nil {
			c.setStatus(statusErr, "Build failed")
			c.reportBuild(plan, br, err, "")
			return
		}
		c.reportBuild(plan, br, nil, "")

		passed := 0
		results := make([]TestResult, 0, len(cases))
		for _, tc := range cases {
			res, err := toolchain.RunTestcase(ctx, br.BinaryPath, plan.Args, tc, plan.WorkDir, timeout)
			if stopped() {
				return
			}
			switch {
			case err != nil:
				results = append(results, TestResult{Name: tc.Name, Err: err.Error()})
				c.AppendLog(fmt.Sprintf("[test] FAIL %s: %v", tc.Name, err))
			case res.Pass:
				passed++
				results = append(results, TestResult{Name: res.Name, Pass: true, DurationMs: res.Duration.Milliseconds()})
				c.AppendLog(fmt.Sprintf("[test] PASS %s (%d ms)", res.Name, res.Duration.Milliseconds()))
			default:
				results = append(results, TestResult{Name: res.Name, DurationMs: res.Duration.Milliseconds(), Diff: res.Diff})
				c.AppendLog(fmt.Sprintf("[test] FAIL %s: %s", res.Name, res.Diff))
			}
		}
		runSummary := &TestRun{Passed: passed, Total: len(cases), Results: results}
		c.mu.Lock()
		if ctx.Err() == nil { // replacing the workspace cancels under c.mu
			c.tests = runSummary
			c.evalLessonLocked(nil)
			c.rebuildTutorialStateLocked()
		}
		c.mu.Unlock()
		if stopped() {
			return
		}
		verdict := statusErr
		if passed == len(cases) {
			verdict = statusOk
		}
		c.AppendLog(fmt.Sprintf("[test] %d/%d testcases passed", passed, len(cases)))
		c.setStatus(verdict, fmt.Sprintf("Testcases: %d/%d passed", passed, len(cases)))
	})
	c.mu.Unlock()

	c.notify()
}

// loadProjectTests loads the fixtures in dir inside root, which neither dir nor
// a symlink in it may leave. A missing directory holds no testcases.
func loadProjectTests(root, dir string) ([]toolchain.Testcase, error) {
	if dir != "." { // SafeJoin accepts only paths below root
		var err error
		if _, dir, err = workspace.SafeJoin(root, dir); err != nil {
			return nil, err
		}
	}
	project, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = project.Close() }()
	cases, err := toolchain.LoadTestcases(project.FS(), dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return cases, err
}

// ShowSizeReport builds src as tab tabID like RunBuildAndExec, without
// running it, and logs the bytes each section and symbol of the binary takes.
// It is ignored while another background operation runs.
func (c *Controller) ShowSizeReport(src, tabID string) {
	c.mu.Lock()
	if c.refuseBusyLocked() {
		c.mu.Unlock()
		c.notify()
		return
	}
	plan, ok := c.prepareBuildLocked(src, tabID, false)
	if !ok {
		c.mu.Unlock()
		c.notify()
		return
	}
	c.busy = true
	kind := c.currentAssemblerLocked()
	backend := c.backends[kind]
	wasDebugging, dbg, prevBuild := c.stopDebugLocked()
	c.statusKind = statusWarn
	c.statusText = "Building..."
	baseCtx := c.baseCtx

	c.wg.Go(func() {
		defer c.finishBusy()

		if wasDebugging && dbg != nil {
			dbg.Stop()
		}
		if prevBuild != nil {
			_ = prevBuild.Cleanup()
		}
		if backend == nil || !backend.Available() {
			c.setStatus(statusErr, fmt.Sprintf("Assembler %s unavailable", strings.ToUpper(string(kind))))
			c.AppendLog(fmt.Sprintf("[build] assembler %s is not available", kind))
			return
		}

		buildCtx, cancel := context.WithTimeout(baseCtx, defaultBuildTimeout)
		defer cancel()
		br, err := backend.Build(buildCtx, plan.Req)
		defer func() {
			if br != nil {
				_ = br.Cleanup()
			}
		}()
		if c.isClosed() {
			return
		}
		if err != nil {
			c.setStatus(statusErr, "Build failed")
			c.reportBuild(plan, br, err, "")
			return
		}
		c.reportBuild(plan, br, nil, "")

		report, err := toolchain.AnalyzeSizes(br.BinaryPath)
		if err != nil {
			c.setStatus(statusErr, "Size report failed")
			c.AppendLog("[size] " + err.Error())
			return
		}
		var lines []string
		for line := range strings.SplitSeq(strings.TrimRight(toolchain.FormatSizeReport(report), "\n"), "\n") {
			lines = append(lines, "[size] "+line)
		}
		c.AppendLog(lines...)
		c.setStatus(statusOk, fmt.Sprintf("Size: %d bytes", report.Total))
	})
	c.mu.Unlock()

	c.notify()
}
