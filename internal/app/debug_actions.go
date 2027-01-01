package app

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

// CycleRegisterFormat cycles trace value formatting through
// HEX -> DEC -> UINT -> BIN -> HEX and triggers a redraw.
func (c *Controller) CycleRegisterFormat() {
	c.mu.Lock()
	c.regFormat = c.regFormat.Next()
	c.mu.Unlock()
	c.notify()
}

// SetRegisterFormat selects the trace value formatting mode.
func (c *Controller) SetRegisterFormat(f RegisterFormat) {
	c.mu.Lock()
	c.regFormat = f
	c.mu.Unlock()
	c.notify()
}

// CycleSIMDFormat cycles SIMD vector lane decoding through
// f32 -> f64 -> i8 -> i16 -> i32 -> i64 -> hex -> f32.
func (c *Controller) CycleSIMDFormat() {
	c.mu.Lock()
	c.simdFormat = c.simdFormat.Next()
	c.mu.Unlock()
	c.notify()
}

// SetSIMDFormat selects the active SIMD lane display/edit format.
func (c *Controller) SetSIMDFormat(f debug.SIMDFormat) {
	c.mu.Lock()
	if f == "" {
		f = debug.SIMDFmtF32
	}
	c.simdFormat = f
	c.mu.Unlock()
	c.notify()
}

// WriteSIMDLane asynchronously edits one lane of a vector register using the
// active SIMD format.
func (c *Controller) WriteSIMDLane(reg string, lane int, value string) {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil || c.historyCursor >= 0 {
		c.mu.Unlock()
		c.AppendLog("[debug] edit SIMD lane requires the live paused debug session (return to Live to edit)")
		return
	}
	dbg := c.dbg
	format := c.simdFormat.String()
	c.wg.Go(func() {
		if err := dbg.WriteSIMDLane(reg, format, lane, value); err != nil {
			c.AppendLog("[debug] " + err.Error())
		}
	})
	c.mu.Unlock()
}

// ToggleInspectorZebra toggles alternating row striping in inspector tables.
func (c *Controller) ToggleInspectorZebra() {
	c.mu.Lock()
	c.zebraRows = !c.zebraRows
	c.mu.Unlock()
	c.notify()
}

// ToggleDisassemblyFlavor flips the active disassembly syntax between "intel"
// and "att". When a debug session is active, it asks the engine to switch live.
// While idle, or debugging an opened binary, it also reloads the static listing
// in the new syntax: that listing is then what the Disassembly tab shows.
func (c *Controller) ToggleDisassemblyFlavor() {
	c.mu.Lock()
	cur := c.disasmFlavor
	static := c.debugState == DebugIdle || c.bin.session != nil
	if static {
		// A load under way already has the requested syntax.
		if l := c.an.view.Listing; l != nil && !c.an.view.Busy {
			cur = l.Syntax
		} else {
			cur = cmp.Or(c.analysisSyntax, c.shownTargetLocked().syntax, cur)
		}
	}
	if cur == "" {
		cur = c.debugSnap.DisasmFlavor
	}
	next := "intel"
	if cur == "intel" {
		next = "att"
	}
	c.disasmFlavor = next
	if static && !c.closed {
		c.analysisSyntax = next
		if c.an.view.Path != "" {
			c.loadAnalysisLocked()
		}
	}
	dbg := c.dbg
	active := !c.closed && c.debugState != DebugIdle && dbg != nil
	if active {
		c.wg.Go(func() {
			if err := dbg.SetDisassemblyFlavor(next); err != nil {
				c.AppendLog("[debug] " + err.Error())
			}
		})
	}
	c.mu.Unlock()
	c.notify()
}

// StartDebug asynchronously builds src as tab tabID and launches the configured
// debugger engine with the current breakpoint set. src, tabID and the .ayra.json
// settings mean the same as for RunBuildAndExec; the args and working directory
// go to the debug LaunchSpec. The compiled BuildResult directory is retained
// while debugging and cleaned up when the target exits, on a subsequent
// build/debug start, on workspace/assembler switch, on StopDebug, or on Close.
func (c *Controller) StartDebug(src, tabID string) {
	c.startDebug(src, tabID, startOptions{})
}

// startDebug is StartDebug with options. With opts.replay, the program is first
// run under rr and the session debugs that recording. With opts.through, the
// session runs to the target instruction and steps it once. With opts.trace, it
// continues past its first stop. With opts.orDisk, docID may have no tab: its file
// is then built. With opts.again, a live replay starts over on its own recording,
// without a build, unless the program's text or build settings changed since.
func (c *Controller) startDebug(src, docID string, opts startOptions) {
	replay := opts.replay
	c.mu.Lock()
	if c.refuseBusyLocked() {
		c.mu.Unlock()
		c.notify()
		return
	}
	if !c.debugAvail || c.dbg == nil {
		c.statusKind = statusErr
		c.statusText = "Debugger not available"
		c.mu.Unlock()
		c.AppendLog("[debug] debugger is not available")
		return
	}
	plan, ok := c.prepareBuildLocked(src, docID, opts.orDisk)
	if !ok || replay && plan.Req.Machine != "" && c.refuseMachineLocked("[rr] Record and Replay") {
		c.mu.Unlock()
		c.notify()
		return
	}

	c.busy = true
	kind := c.currentAssemblerLocked()
	backend := c.backends[kind]
	wasDebugging, dbg, prevBuild := c.stopDebugLocked()
	recorded := c.recorded
	c.recorded = recordedRun{}
	c.through = opts.through
	c.traceRun = opts.trace
	c.trace.reset()
	gen := c.debugGen
	c.debugMachine = plan.Req.Machine != ""
	c.debugReplay = replay // for RestartDebug, even when this start fails
	c.debugState = DebugStarting
	c.statusKind = statusWarn
	c.statusText = "Starting debugger..."
	baseCtx := c.baseCtx
	c.builtLines = make(map[string][]int)
	clear(c.closedTexts) // a file closed before is built as it is on disk now
	req := plan.Req
	runTimeout := time.Duration(c.cfg.Toolchain.RunTimeoutSec) * time.Second
	annotate := c.cfg.Debug.Annotations

	c.wg.Go(func() {
		launched := false
		defer func() {
			if !launched {
				c.mu.Lock()
				if c.debugGen == gen && c.debugState == DebugStarting {
					c.debugState = DebugIdle
				}
				c.mu.Unlock()
			}
			c.finishBusy()
		}()

		if wasDebugging {
			dbg.Stop()
		}
		// GDB reports resolved paths; resolve root once so stops map back.
		root := plan.WorkDir
		if root != "" {
			if r, err := filepath.EvalSymlinks(root); err == nil {
				root = r
			}
		}
		// Taken before the build, so that a later change is noticed next time.
		var now recordedRun
		if replay {
			now = newRecordedRun(baseCtx, prevBuild, plan, req.SourcePath, root)
		}
		reuse := opts.again && prevBuild != nil && recorded.br == prevBuild &&
			!now.unsure && reflect.DeepEqual(recorded, now)
		if prevBuild != nil && !reuse {
			_ = prevBuild.Cleanup()
		}

		var rrPath string
		if replay && !reuse {
			var err error
			if rrPath, err = exec.LookPath("rr"); err != nil {
				c.setStatus(statusErr, "rr not installed")
				c.AppendLog("[rr] Record and Replay needs rr on PATH (https://rr-project.org)")
				return
			}
		}

		if req.Machine != "" {
			if _, ok := c.findQEMU(); !ok {
				return
			}
		}

		br := prevBuild
		if reuse {
			c.AppendLog("[rr] replaying the same recording")
		} else {
			if backend == nil || !backend.Available() {
				c.setStatus(statusErr, fmt.Sprintf("Assembler %s unavailable", strings.ToUpper(string(kind))))
				c.AppendLog(fmt.Sprintf("[build] assembler %s is not available", kind))
				return
			}

			buildCtx, cancelBuild := context.WithTimeout(baseCtx, defaultBuildTimeout)
			defer cancelBuild()

			var err error
			br, err = backend.Build(buildCtx, req)
			if err != nil {
				if br != nil {
					_ = br.Cleanup()
				}
				if c.isDebugGenStale(gen) {
					return
				}
				c.setStatus(statusErr, "Build failed")
				c.reportBuild(plan, br, err, "")
				return
			}
			if c.isDebugGenStale(gen) {
				_ = br.Cleanup()
				return
			}
			c.reportBuild(plan, br, nil, "")
		}
		if replay {
			now.br = br
			recorded = now
		}
		var ann sessionAnnotations
		if annotate {
			src := builtSourceText(req.Source, br.SourcePath)
			included, skipped := includedSources(plan, src, root)
			ann = compileAnnotations(src, br.SourcePath, string(plan.Assembler), included...)
			ann.problems = append(ann.problems, skipped...)
			ann.atMain = req.LinkLibc
			c.AppendLog(ann.problems...)
		}

		lp := launchPlan{machine: req.Machine != "", br: br, docID: plan.DocID, ann: ann}
		lp.prepare = func(cs *consoleSession) (debug.LaunchSpec, string, bool) {
			var traceDir string
			if reuse {
				traceDir = filepath.Join(br.WorkDir, toolchain.ReplayTraceDir)
			} else if replay {
				// Ends cs itself when there is no recording to replay.
				dir, ok := c.recordRun(gen, rrPath, br, plan, cs, runTimeout)
				if !ok {
					return debug.LaunchSpec{}, "", false
				}
				traceDir = dir
			}

			// Read after the build and recording so toggles made during them are
			// included.
			c.mu.Lock()
			// The trace is not left to the sync after the launch, which an early
			// pass could beat.
			launchBPs := c.sourceBreakpointsLocked(c.sessionMoves.current(plan.DocID), br.SourcePath, root)
			syntax := c.disasmFlavor
			var stdinPath string
			if !replay {
				stdinPath = c.debugStdin
			}
			c.resumeErr = ""
			if replay && c.debugGen == gen {
				c.recorded = recorded
			}
			c.mu.Unlock()
			// A LOG must be in place for the first instruction that runs.
			launchBPs = append(launchBPs, ann.logs()...)
			if syntax == "" && lang.DetectSyntaxFlavor(builtSourceText(req.Source, br.SourcePath), string(kind)) == lang.SyntaxIntel {
				syntax = "intel"
			}

			spec := debug.LaunchSpec{
				BinaryPath:  br.BinaryPath,
				Breakpoints: launchBPs,
				Args:        plan.Args,
				WorkDir:     plan.WorkDir,
				StdinPath:   stdinPath,
				Syntax:      syntax,
				StopAtMain:  req.LinkLibc,
				ReplayTrace: traceDir,
			}
			if req.Machine != "" {
				spec.Machine = new(machineSpec(br))
			}
			return spec, root, true
		}
		launched = c.launchDebugLockedOut(gen, lp)
	})
	c.mu.Unlock()

	c.notify()
}

// launchPlan is what launchDebugLockedOut needs of a program that is ready to
// debug.
type launchPlan struct {
	machine bool                   // it boots a machine
	br      *toolchain.BuildResult // the session owns it, and cleans it up
	docID   string                 // document br was built from; "" for none
	ann     sessionAnnotations
	// binary marks an opened file: its breakpoints wait for the first published
	// stop, which tells the load address.
	binary bool
	// prepare completes the launch once the console exists: it returns the
	// spec, without TTY, and the resolved source root. When it returns false it
	// has already ended the console and discarded br.
	prepare func(cs *consoleSession) (spec debug.LaunchSpec, root string, ok bool)
}

// launchDebugLockedOut opens a console, starts the debugger on plan and hands
// the session to consumeDebugEvents, unless session gen was superseded
// meanwhile. The caller holds busy and not c.mu. It reports whether the
// session is live; on false it has released everything plan held.
func (c *Controller) launchDebugLockedOut(gen uint64, plan launchPlan) bool {
	br := plan.br
	cs, err := c.openConsole(plan.machine)
	if err != nil {
		_ = br.Cleanup()
		c.setStatus(statusErr, "Debug start failed")
		c.AppendLog("[debug] cannot open console: " + err.Error())
		return false
	}

	spec, root, ok := plan.prepare(cs)
	if !ok {
		return false
	}
	spec.TTY = cs.slave.Name()

	// Started here so a long recording does not count against it.
	startCtx, cancelStart := context.WithTimeout(c.baseCtx, defaultDebugStartDelay)
	defer cancelStart()

	events, err := c.dbg.Start(startCtx, spec)
	if err != nil {
		c.endConsole(cs)
		_ = br.Cleanup()
		if c.isDebugGenStale(gen) {
			return false
		}
		c.setStatus(statusErr, "Debug start failed")
		c.AppendLog("[debug] " + err.Error())
		return false
	}

	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		// StopDebug (or a newer action) raced the launch: end the session
		// it could not see. busy is still held, so no newer session exists.
		c.dbg.Stop()
		c.endConsole(cs)
		_ = br.Cleanup()
		return false
	}
	defer c.mu.Unlock()
	c.binarySize = br.BinarySize
	c.debugBuild = br
	c.debugAnn = plan.ann
	c.bpWant++
	c.addrSent = c.addrWant
	c.console = cs
	c.debugBuiltID = c.sessionMoves.current(plan.docID)
	c.debugBuiltPath = br.SourcePath
	c.debugRoot = root
	c.wg.Go(func() { c.consumeDebugEvents(gen, events, br, cs) })
	// Sends the annotations, and toggles made since the spec's were read.
	if !plan.binary {
		c.wg.Go(func() { c.applyPending(gen) })
	}
	return true
}

// consumeDebugEvents applies one session's events to the controller state
// until the channel closes. Events from a superseded session (stale gen) are
// drained and ignored. It never calls dbg.Stop: the engine has one session
// slot, so a late Stop here could end a newer session.
//
// It owns the session's console cs and ends it exactly once: at exit, or when
// the channel closes (every Stop path) or the controller shuts down. A session
// that ends on its own turns idle only after its last output and exit line are
// logged, so a caller that waits for idle sees the whole log.
func (c *Controller) consumeDebugEvents(gen uint64, events <-chan debug.Event, br *toolchain.BuildResult, cs *consoleSession) {
	open := cs // nil once ended
	defer func() { c.endConsole(open) }()
	var partial strings.Builder // GDB splits console text across records
	exited := false
	abiPaused := false // the last non-refresh stop had no ABI checking
	stopped := false   // a first stop was published
	for {
		var ev debug.Event
		var ok bool
		select {
		case ev, ok = <-events:
		case <-c.baseCtx.Done():
			return
		}
		if !ok {
			break
		}
		if ev.Kind == debug.EventOutput {
			if c.isDebugGenStale(gen) {
				continue
			}
			partial.WriteString(ev.Text)
			text := partial.String()
			cut := strings.LastIndexByte(text, '\n')
			if cut < 0 {
				continue
			}
			partial.Reset()
			partial.WriteString(text[cut+1:])
			if lines := gdbLogLines(text[:cut]); len(lines) > 0 {
				c.AppendLog(lines...)
			}
			continue
		}
		if ev.Kind == debug.EventTrace {
			c.addTraceHit(gen, ev.Trace)
			continue
		}
		if ev.Kind == debug.EventBreakpointsDeleted {
			c.dropDeletedBreakpoints(gen, ev.Breakpoints, ev.BreakpointAddrs)
			if ev.WatchpointsDeleted {
				c.mu.Lock()
				if !c.closed && c.debugGen == gen && c.dbg != nil {
					c.refreshWatchpointsLocked(gen)
				}
				c.mu.Unlock()
			}
			continue
		}
		if ev.Kind == debug.EventExited {
			c.endConsole(open)
			open = nil
		}

		var failed []debug.Breakpoint // ASSERTs, before GDB's one is added
		first := false
		if ev.Kind == debug.EventStopped {
			first = !stopped && ev.Snapshot.StopReason != "refresh"
			stopped = stopped || first
			// Before the stop is published, so no resume can overtake it.
			failed = c.sharedFailedAsserts(gen, ev.Snapshot, first)
		}

		c.mu.Lock()
		if c.closed || c.debugGen != gen {
			c.mu.Unlock()
			continue
		}
		var cleanup *toolchain.BuildResult
		var showDoc string // document to bring to front for this stop
		var stepDelta string
		var doMemRefresh bool
		switch ev.Kind {
		case debug.EventRunning:
			c.debugState = DebugRunning
			c.historyCursor = -1
			c.statusKind = statusWarn
			c.statusText = "Running…"
		case debug.EventStopped:
			snap := ev.Snapshot
			if snap.StopReason == "refresh" && c.debugState == DebugRunning && c.resumeErr == "" {
				c.resumeErr = "the debugger could not resume the program" // the old stop came back
			}
			c.debugState = DebugStopped
			moved := snap.StopReason != "refresh" || snap.RIP != c.debugSnap.RIP
			c.debugSnap = cloneDebugSnapshot(snap)
			c.stopAddrBPs = maps.Clone(c.addrBPs)
			c.binaryStopLocked(snap, moved)
			c.activeLine = snap.Line
			if snap.StopReason != "entry" && snap.StopReason != "refresh" {
				stepDelta = formatStepDelta(snap)
			}
			if snap.Syscall != nil {
				info := enrichSyscall(*snap.Syscall)
				c.lastSyscall = &info
				if snap.StopReason != "refresh" {
					line := formatSyscallLog(info)
					if stepDelta != "" {
						stepDelta += "\n" + line
					} else {
						stepDelta = line
					}
				}
			} else {
				c.lastSyscall = nil
			}
			if snap.Crash != nil && snap.StopReason != "refresh" {
				crashLine := formatCrashLog(snap.Crash)
				if stepDelta != "" {
					stepDelta += "\n" + crashLine
				} else {
					stepDelta = crashLine
				}
			}
			if snap.StopReason != "refresh" {
				if lines := abiLogLines(snap.ABI, &abiPaused); c.cfg.Debug.ABICheck && len(lines) > 0 {
					if stepDelta != "" {
						stepDelta += "\n"
					}
					stepDelta += strings.Join(lines, "\n")
				}
				if lines := guardLogLines(snap); len(lines) > 0 {
					if stepDelta != "" {
						stepDelta += "\n"
					}
					stepDelta += strings.Join(lines, "\n")
				}
			}
			if len(snap.GuardsReleased) > 0 && c.dbg != nil { // the engine removed them
				c.refreshWatchpointsLocked(gen)
			}
			doMemRefresh = true
			c.debugAnn.watchesDue = true
			if c.pendingLocked() {
				c.wg.Go(func() { c.applyPending(gen) })
			}
			docID, mapped := docForFile(snap.File, c.debugBuiltID, c.debugBuiltPath, c.debugRoot, c.sessionMoves)
			c.stopDocID = docID
			if mapped {
				c.activeLine = c.editorLineLocked(docID, snap.Line)
			}
			if snap.StopReason != "refresh" {
				c.stopSeq++
				c.memPrev = c.memSeen
				c.valuePrev = c.valueSeen
				entry := makeHistoryEntry(docID, snap)
				entry.Line = c.activeLine
				c.history.push(entry)
				c.historyCursor = -1
				if mapped {
					c.coverage.mark(docID, c.activeLine)
				}
				// An opened binary is not the lesson's program.
				if c.bin.session != nil {
				} else if dbg, exprs := c.onTutorialStopLocked(gen, c.stopSeq); dbg != nil && len(exprs) > 0 {
					stopSeq := c.stopSeq
					c.wg.Go(func() { c.evalTutorialExprs(gen, stopSeq, dbg, exprs) })
				}
			}
			if mapped && docID != c.ws.ActiveID() {
				showDoc = docID
			}
			verb := "Paused"
			switch {
			case snap.StopReason == "replay-end" || snap.Record.AtHistoryEnd:
				verb = "End of recording"
			case snap.StopReason == "cpu-reset":
				verb = "CPU reset (triple fault)"
			case snap.Signal == "SIGINT":
				verb = "Interrupted"
			}
			c.statusKind = statusWarn
			if mapped {
				c.statusText = fmt.Sprintf("%s @ line %d (RIP 0x%x)", verb, c.activeLine, snap.RIP)
			} else {
				where := "no source"
				if snap.Machine != nil && snap.Line == 0 {
					where = outsideProgram(snap.RIP)
				}
				c.statusText = fmt.Sprintf("%s @ 0x%x (%s)", verb, snap.RIP, where)
			}
			if bp := snap.Breakpoint; bp != nil && snap.StopReason != "refresh" {
				if _, ok := c.debugAnn.asserts[*bp]; ok {
					failed = append(failed, *bp)
					slices.SortFunc(failed, compareBreakpoints)
				}
			}
			// bp.Line is the annotation's line; a comment-only ASSERT stops
			// further down.
			for i, bp := range failed {
				if i == 0 {
					c.statusText = fmt.Sprintf("Assertion failed @ %s (RIP 0x%x)", sourceLine(bp.File, c.debugBuiltPath, bp.Line), snap.RIP)
				}
				if stepDelta != "" {
					stepDelta += "\n"
				}
				stepDelta += fmt.Sprintf("[assert] FAILED %s: %s", sourceLine(bp.File, c.debugBuiltPath, bp.Line), c.debugAnn.asserts[bp])
			}
			// A trace or Run Through This Line would run past the first stop.
			// Run Through This Line still steps the line it is already on.
			if first && len(failed) > 0 {
				c.traceRun = false
				if t := c.through; t != nil && (docID != t.docID || snap.Line != t.line) {
					c.through = nil
					c.appendLogLocked(fmt.Sprintf("[debug] stopped at line %d before reaching line %d", snap.Line, t.line))
				}
			}
			if snap.StopReason != "refresh" {
				if c.through != nil && c.advanceThroughLocked(gen, snap, docID) {
					doMemRefresh = false
				}
				if c.traceRun && !c.stopsAtLocked(docID, c.activeLine) {
					doMemRefresh = false
					c.launchThroughStepLocked(gen, debug.Engine.Continue)
				}
				c.traceRun = false
			}
		case debug.EventExited:
			exited = true
			var throughLine int
			if c.through != nil {
				throughLine = c.through.line
			}
			cleanup = c.endDebugLocked(br, cs)
			c.statusKind = statusOk
			if c.debugReplay { // the code GDB reports is not the program's
				c.statusText = "Replay ended"
				c.appendLogLocked("[debug] replay ended")
				break
			}
			if throughLine > 0 {
				c.statusKind = statusWarn
				c.statusText = fmt.Sprintf("line %d was not reached", throughLine)
			} else {
				c.statusText = fmt.Sprintf("Process exited (%d)", ev.ExitCode)
				if c.debugMachine {
					c.statusText = fmt.Sprintf("Machine stopped (%d)", ev.ExitCode)
				}
			}
			msg := fmt.Sprintf("[debug] exited with code %d", ev.ExitCode)
			if c.debugMachine {
				msg = fmt.Sprintf("[debug] the machine reset or powered off (QEMU exit status %d)", ev.ExitCode)
			}
			if ev.Text != "" {
				msg += " (" + ev.Text + ")"
			}
			c.appendLogLocked(msg)
		}
		if doMemRefresh && !c.closed && c.debugGen == gen {
			c.memSeq++
			seq := c.memSeq
			c.wg.Go(func() { c.refreshMemory(gen, seq) })
			c.refreshValuesLocked()
		}
		c.mu.Unlock()

		if stepDelta != "" && !c.isDebugGenStale(gen) {
			c.AppendLog(strings.Split(stepDelta, "\n")...)
		}

		if cleanup != nil {
			_ = cleanup.Cleanup()
		}
		if showDoc != "" && !c.isDebugGenStale(gen) {
			c.showDocument(showDoc)
		}
		c.notify()
	}

	if rest := gdbLogLines(partial.String()); len(rest) > 0 && !c.isDebugGenStale(gen) {
		c.AppendLog(rest...)
	}
	if exited {
		return
	}
	c.endConsole(open)
	open = nil
	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		return
	}
	cleanup := c.endDebugLocked(br, cs)
	c.statusKind = statusErr
	c.statusText = "Debugger terminated"
	c.appendLogLocked("[debug] debugger terminated unexpectedly")
	c.mu.Unlock()
	if cleanup != nil {
		_ = cleanup.Cleanup()
	}
	c.notify()
}

// endDebugLocked returns the controller to DebugIdle after the session behind
// br and cs ended on its own, and returns br for cleanup if it is still
// tracked. It stops routing input to cs; the caller ends cs.
func (c *Controller) endDebugLocked(br *toolchain.BuildResult, cs *consoleSession) *toolchain.BuildResult {
	if c.console == cs {
		c.console = nil
	}
	c.debugState = DebugIdle
	c.bin.session = nil
	c.activeLine = 0
	c.stopDocID = ""
	c.debugSnap = debug.Snapshot{}
	c.history.reset()
	c.historyCursor = -1
	c.coverage.clear()
	c.disasmFlavor = ""
	c.bpSent, c.addrSent = c.bpWant, c.addrWant
	c.stopAddrBPs = nil
	clear(c.addrBPs)
	c.watchpoints = nil
	c.syscallCatch = false
	c.lastSyscall = nil
	c.clearMemoryLocked()
	c.clearValuesLocked()
	c.memErr = ""
	c.memSeq++
	if c.debugBuild != br {
		return nil
	}
	c.debugAnn = sessionAnnotations{}
	c.sessionMoves = nil
	c.debugBuild = nil
	c.through, c.traceRun = nil, false
	c.onTutorialDebugEndedLocked()
	return br
}

// showDocument brings the document id to the front: a scratch tab is
// selected, a workspace file is opened (or focused) as a tab.
func (c *Controller) showDocument(id string) {
	if isScratchID(id) {
		c.SelectTab(id)
		return
	}
	if err := c.OpenFile(id); err != nil {
		c.AppendLog("[debug] cannot open " + id + ": " + err.Error())
	}
}

func gdbLogLines(text string) []string {
	var out []string
	for ln := range strings.SplitSeq(text, "\n") {
		if ln = strings.TrimRight(ln, "\r"); ln != "" {
			out = append(out, "[gdb] "+expandTabs(ln, 0))
		}
	}
	return out
}

// StepDebug asynchronously resumes the stopped target according to action:
// "si" (single instruction), "ni" (next instruction over calls), or
// "continue" (until breakpoint, signal, or exit). The resulting stop arrives
// as an engine event. Calls outside DebugStopped are dropped, so key repeat
// cannot queue steps.
func (c *Controller) StepDebug(action string) {
	var call func(debug.Engine) error
	switch action {
	case "si":
		call = debug.Engine.StepInstruction
	case "ni":
		call = debug.Engine.NextInstruction
	case "continue":
		call = debug.Engine.Continue
	default:
		return
	}

	c.runExecHelper(call)
}

// StepOutDebug returns to the caller frame when StepOut is enabled, or logs
// the plain-language reason when it is disabled.
func (c *Controller) StepOutDebug() {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	st := c.debugSnap.StepOut
	if st.Method == debug.StepOutDisabled {
		reason := st.Reason
		if reason == "" {
			reason = "no caller frame available"
		}
		c.mu.Unlock()
		c.AppendLog("[debug] step out unavailable: " + reason)
		return
	}
	c.debugState = DebugRunning
	dbg := c.dbg
	gen := c.debugGen
	c.wg.Go(func() {
		if !c.applyPending(gen) {
			return
		}
		err := dbg.StepOut()
		if err == nil {
			return
		}
		c.mu.Lock()
		if !c.closed && c.debugGen == gen && c.debugState == DebugRunning {
			c.debugState = DebugStopped
			c.refreshValuesLocked()
		}
		c.mu.Unlock()
		c.AppendLog("[debug] " + err.Error())
	})
	c.mu.Unlock()
	c.notify()
}

// sourceFileLocked maps docID to the source file path in the running build.
func (c *Controller) sourceFileLocked(docID string) (string, bool) {
	return launchFile(docID, c.debugBuiltID, c.debugBuiltPath, c.debugRoot, c.sessionMoves)
}

// RunToCursor runs the paused target to 0-based editor line0 of docID using a
// temporary breakpoint.
func (c *Controller) RunToCursor(docID string, line0 int) {
	if line0 < 0 {
		return
	}
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	file, ok := c.sourceFileLocked(docID)
	if !ok {
		c.mu.Unlock()
		c.AppendLog("[debug] run to cursor: file is not part of the running build")
		return
	}
	line := c.builtLineLocked(docID, line0+1)
	if line == 0 {
		c.mu.Unlock()
		c.AppendLog("[debug] run to cursor: this line was added after the program was built; restart to use it")
		return
	}
	c.debugState = DebugRunning
	dbg := c.dbg
	gen := c.debugGen
	bp := debug.Breakpoint{File: file, Line: line}
	c.wg.Go(func() {
		if !c.applyPending(gen) {
			return
		}
		err := dbg.RunToLocation(bp)
		if err == nil {
			return
		}
		c.mu.Lock()
		if !c.closed && c.debugGen == gen && c.debugState == DebugRunning {
			c.debugState = DebugStopped
			c.refreshValuesLocked()
		}
		c.mu.Unlock()
		c.AppendLog("[debug] " + err.Error())
	})
	c.mu.Unlock()
	c.notify()
}

// RunToAddress runs the paused target to the instruction at addr using a
// validated temporary breakpoint.
func (c *Controller) RunToAddress(addr uint64) {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	c.debugState = DebugRunning
	dbg := c.dbg
	gen := c.debugGen
	c.wg.Go(func() {
		if !c.applyPending(gen) {
			return
		}
		err := dbg.RunToAddress(addr)
		if err == nil {
			return
		}
		c.mu.Lock()
		if !c.closed && c.debugGen == gen && c.debugState == DebugRunning {
			c.debugState = DebugStopped
			c.refreshValuesLocked()
		}
		c.mu.Unlock()
		c.AppendLog("[debug] " + err.Error())
	})
	c.mu.Unlock()
	c.notify()
}

// WriteRegister asynchronously updates a general-purpose register (or eflags)
// on the paused debug target.
func (c *Controller) WriteRegister(name string, value uint64) {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil || c.historyCursor >= 0 {
		c.mu.Unlock()
		c.AppendLog("[debug] write register requires the live paused debug session (return to Live to edit)")
		return
	}
	dbg := c.dbg
	c.wg.Go(func() {
		if err := dbg.WriteRegister(name, value); err != nil {
			c.AppendLog("[debug] " + err.Error())
		}
	})
	c.mu.Unlock()
}

// ToggleFlag asynchronously flips one architectural status flag bit on the
// paused debug target.
func (c *Controller) ToggleFlag(name string) {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil || c.historyCursor >= 0 {
		c.mu.Unlock()
		c.AppendLog("[debug] toggle flag requires the live paused debug session (return to Live to edit)")
		return
	}
	dbg := c.dbg
	c.wg.Go(func() {
		if err := dbg.ToggleFlag(name); err != nil {
			c.AppendLog("[debug] " + err.Error())
		}
	})
	c.mu.Unlock()
}

// SetNextInstruction asynchronously moves $pc to addr without resuming
// execution on the paused debug target.
func (c *Controller) SetNextInstruction(addr uint64) {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil || c.historyCursor >= 0 {
		c.mu.Unlock()
		c.AppendLog("[debug] set next instruction requires the live paused debug session (return to Live to edit)")
		return
	}
	dbg := c.dbg
	c.wg.Go(func() {
		if err := dbg.SetNextInstruction(addr); err != nil {
			c.AppendLog("[debug] " + err.Error())
		}
	})
	c.mu.Unlock()
}

// SetNextInstructionAtLine moves $pc to the disassembled instruction matching
// 0-based editor line0 of docID so multi-file workspaces never jump to the
// same line number in another source file.
func (c *Controller) SetNextInstructionAtLine(docID string, line0 int) {
	if line0 < 0 {
		return
	}
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil || c.historyCursor >= 0 {
		c.mu.Unlock()
		c.AppendLog("[debug] set next instruction requires the live paused debug session (return to Live to edit)")
		return
	}
	targetLine := c.builtLineLocked(docID, line0+1)
	var targetAddr uint64
	for _, dl := range c.debugSnap.Disasm {
		if dl.Line != targetLine || dl.Address == 0 {
			continue
		}
		if dl.File == "" {
			continue
		}
		if mappedID, ok := docForFile(dl.File, c.debugBuiltID, c.debugBuiltPath, c.debugRoot, c.sessionMoves); ok && mappedID == docID {
			targetAddr = dl.Address
			break
		}
	}
	if targetAddr == 0 {
		c.mu.Unlock()
		c.AppendLog("[debug] no disassembled instruction for cursor line in this file; use |→ in the Disassembly tab")
		return
	}
	dbg := c.dbg
	c.wg.Go(func() {
		if err := dbg.SetNextInstruction(targetAddr); err != nil {
			c.AppendLog("[debug] " + err.Error())
		}
	})
	c.mu.Unlock()
}

// ToggleSyscallCatch enables or disables persistent syscall catchpoints on
// the active debug session.
func (c *Controller) ToggleSyscallCatch() {
	c.mu.Lock()
	if c.closed || c.dbg == nil || c.debugState == DebugIdle {
		c.mu.Unlock()
		c.AppendLog("[syscall] start a debug session before toggling syscall catchpoints")
		return
	}
	if c.syscallBusy {
		c.mu.Unlock()
		return
	}
	c.syscallBusy = true
	next := !c.syscallCatch
	dbg := c.dbg
	gen := c.debugGen
	c.wg.Go(func() {
		err := dbg.SetSyscallCatch(next)
		c.mu.Lock()
		c.syscallBusy = false
		if err == nil && !c.closed && c.debugGen == gen {
			c.syscallCatch = next
		}
		c.mu.Unlock()
		if err != nil {
			c.AppendLog("[syscall] " + err.Error())
			return
		}
		state := "disabled"
		if next {
			state = "enabled"
		}
		c.AppendLog("[syscall] catchpoints " + state)
		c.notify()
	})
	c.mu.Unlock()
}

// ContinueUntilSyscall resumes execution until the next syscall entry/return.
func (c *Controller) ContinueUntilSyscall() {
	c.runExecHelper(debug.Engine.ContinueUntilSyscall)
}

// ContinueUntilExit resumes execution until the program is about to exit.
func (c *Controller) ContinueUntilExit() {
	c.runExecHelper(debug.Engine.ContinueUntilExit)
}

// SetDebugStdin makes later debug sessions read stdin from the file at the
// absolute path instead of the console, exactly as a pipe would deliver it.
// "" goes back to the console.
func (c *Controller) SetDebugStdin(path string) {
	c.mu.Lock()
	c.debugStdin = path
	c.mu.Unlock()
}

// ContinueUntilCall resumes execution until a call instruction in the current
// function.
func (c *Controller) ContinueUntilCall() {
	c.runExecHelper(debug.Engine.ContinueUntilCall)
}

// runExecHelper resumes the stopped target with call. A failure restores the
// stopped state and is reported in ResumeError and the log.
func (c *Controller) runExecHelper(call func(debug.Engine) error) {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	c.debugState = DebugRunning
	c.resumeErr = ""
	dbg := c.dbg
	gen := c.debugGen
	c.wg.Go(func() {
		if !c.applyPending(gen) {
			return
		}
		err := call(dbg)
		if err == nil {
			return
		}
		c.mu.Lock()
		if !c.closed && c.debugGen == gen {
			c.resumeErr = err.Error()
			// Restore only the DebugRunning set above; a stop or exit that
			// raced in must win.
			if c.debugState == DebugRunning {
				c.debugState = DebugStopped
				c.refreshValuesLocked()
			}
		}
		c.appendLogLocked("[debug] " + err.Error())
		c.mu.Unlock()
		c.notify()
	})
	c.mu.Unlock()
	c.notify()
}

func enrichSyscall(ev debug.SyscallEvent) SyscallInfo {
	info := SyscallInfo{SyscallEvent: ev}
	if spec, ok := lang.LookupSyscall(ev.Number); ok {
		if info.Name == "" {
			info.Name = spec.Name
		}
		info.ArgNames = slices.Clone(spec.Args)
	}
	return info
}

func formatSyscallLog(info SyscallInfo) string {
	name := info.Name
	if name == "" {
		name = fmt.Sprintf("#%d", info.Number)
	}
	if info.Phase == "return" {
		if info.Errno != "" {
			return fmt.Sprintf("[syscall] return %s (%d) -> %d (-%s)", name, info.Number, info.RetVal, info.Errno)
		}
		return fmt.Sprintf("[syscall] return %s (%d) -> %d (0x%x)", name, info.Number, info.RetVal, uint64(info.RetVal))
	}
	var args []string
	for i, an := range info.ArgNames {
		if i >= len(info.Args) {
			break
		}
		args = append(args, fmt.Sprintf("%s=0x%x", an, info.Args[i]))
	}
	if len(args) > 0 {
		return fmt.Sprintf("[syscall] entry %s (%d)  %s", name, info.Number, strings.Join(args, " "))
	}
	return fmt.Sprintf("[syscall] entry %s (%d)", name, info.Number)
}

// SendGDBCommand echoes cmd to the Console and dispatches it asynchronously to
// the active debug session via EvalConsole. Returns debug.ErrNotActive when no
// debug session is active.
func (c *Controller) SendGDBCommand(cmd string) error {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return nil
	}
	c.mu.Lock()
	if c.closed || (c.debugState != DebugStopped && c.debugState != DebugRunning) || c.dbg == nil {
		c.mu.Unlock()
		return debug.ErrNotActive
	}
	dbg := c.dbg
	c.mu.Unlock()

	c.AppendLog("(gdb) " + cmd)
	c.wg.Go(func() {
		if err := dbg.EvalConsole(cmd); err != nil {
			c.AppendLog("[gdb] error: " + err.Error())
		}
	})
	return nil
}

// InterruptDebug asynchronously pauses a running debug target; the pause
// arrives as a stop event. While a Run executes, or a run is being recorded,
// it sends ^C to the program's terminal instead. It is ignored otherwise.
func (c *Controller) InterruptDebug() {
	c.mu.Lock()
	if c.runCancel != nil {
		cs := c.console
		c.mu.Unlock()
		_ = cs.master.SetWriteDeadline(time.Now().Add(consoleWriteTimeout))
		_, _ = cs.master.WriteString("\x03")
		return
	}
	if c.closed || c.debugState != DebugRunning || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	dbg := c.dbg
	c.wg.Go(func() {
		if err := dbg.Interrupt(); err != nil {
			c.AppendLog("[debug] " + err.Error())
		}
	})
	c.mu.Unlock()
}

// RestartDebug ends any debug session and starts a new one. While a launched
// session lives it rebuilds the program being debugged, from that document's
// own buffer or, without a tab, its file, and ignores src and tabID: a stop may
// have switched the active tab to an included file, which is not the program. A
// program from a scratch tab that was closed since cannot be rebuilt: the session
// ends and the log says why. Otherwise it starts src as tab tabID, like
// StartDebug. Either way it keeps the last debug session's mode. A live replay
// starts over on the same recording, and goes on when its document cannot be
// built any more. It is recorded again when the program was edited, moved or
// given other build settings or arguments since, or when it had ended. While a start or a Run still holds busy the
// new session cannot begin; the stop still applies and the dropped restart is
// logged rather than silently lost. While an opened binary is being debugged, it
// restarts that binary and ignores src and tabID.
func (c *Controller) RestartDebug(src, tabID string) {
	c.mu.Lock()
	opts := startOptions{replay: c.debugReplay} // the last session's mode, ended or not
	if c.debugBuild != nil {                    // debugBuiltID outlives its session; debugBuild does not
		src, tabID, opts.orDisk = "", c.debugBuiltID, true
	}
	var binary *binaryTarget
	if s := c.bin.session; s != nil {
		t := s.binaryTarget
		binary = &t
	}
	opts.again = opts.replay && c.debugBuild != nil && binary == nil && !c.busy
	c.mu.Unlock()
	if opts.again {
		c.startDebug(src, tabID, opts) // ends the session but keeps its recording
		return
	}

	c.StopDebug()
	c.mu.Lock()
	busy := c.busy && !c.closed
	c.mu.Unlock()
	if busy {
		c.AppendLog("[debug] restart ignored while busy")
		return
	}
	if binary != nil {
		c.debugBinary(*binary, false)
		return
	}
	c.startDebug(src, tabID, opts)
}

// StopDebug terminates any active debug session, Run or Run Testcases, clears
// debugger state, removes its tracked build directory, and signals a redraw.
func (c *Controller) StopDebug() {
	c.mu.Lock()
	if c.runCancel != nil {
		c.runCancel()
	}
	if c.buildCancel != nil {
		c.buildCancel()
	}
	if c.testCancel != nil {
		c.testCancel()
	}
	wasDebugging, dbg, br := c.stopDebugLocked()
	c.statusKind = statusIdle
	c.statusText = "Debug stopped"
	c.mu.Unlock()

	if dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}
	if wasDebugging {
		c.AppendLog("[debug] session stopped")
		return
	}
	c.notify()
}

func (c *Controller) stopDebugLocked() (wasDebugging bool, dbg debug.Engine, br *toolchain.BuildResult) {
	wasDebugging = c.debugState != DebugIdle
	if c.debugState == DebugStarting && c.runCancel != nil {
		c.runCancel() // the recording belongs to the start being discarded
	}
	dbg = c.dbg
	br = c.debugBuild
	c.debugGen++
	c.debugState = DebugIdle
	c.bin.session = nil
	c.activeLine = 0
	c.stopDocID = ""
	c.builtLines = nil
	c.debugSnap = debug.Snapshot{}
	c.history.reset()
	c.historyCursor = -1
	c.coverage.clear()
	if wasDebugging {
		c.disasmFlavor = ""
	}
	c.stopAddrBPs = nil
	c.bpSent, c.addrSent = c.bpWant, c.addrWant
	clear(c.addrBPs)
	c.watchpoints = nil
	c.syscallCatch = false
	c.lastSyscall = nil
	c.clearMemoryLocked()
	c.clearValuesLocked()
	c.memErr = ""
	c.memSeq++
	c.debugBuild = nil
	c.debugAnn = sessionAnnotations{}
	c.sessionMoves = nil
	c.through, c.traceRun = nil, false
	c.onTutorialDebugEndedLocked()
	if c.runCancel == nil {
		// Input stops going to the debug console; its consumer ends it once
		// the stopped session's channel closes.
		c.console = nil
	}
	if wasDebugging {
		c.statusKind = statusIdle
		c.statusText = "Ready"
	}
	return wasDebugging, dbg, br
}

func (c *Controller) isDebugGenStale(gen uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed || c.debugGen != gen
}

func cloneDebugSnapshot(in debug.Snapshot) debug.Snapshot {
	out := in
	out.Registers = slices.Clone(in.Registers)
	out.Flags = slices.Clone(in.Flags)
	if len(in.SIMD) > 0 {
		out.SIMD = make([]debug.SIMDRegister, len(in.SIMD))
		for i, sr := range in.SIMD {
			sr.Bytes = bytes.Clone(sr.Bytes)
			sr.PrevBytes = bytes.Clone(sr.PrevBytes)
			out.SIMD[i] = sr
		}
	}
	out.FPControl = slices.Clone(in.FPControl)
	for i := range out.FPControl {
		out.FPControl[i].Fields = slices.Clone(out.FPControl[i].Fields)
	}
	out.Stack = slices.Clone(in.Stack)
	for i := range out.Stack {
		out.Stack[i].Chain = slices.Clone(out.Stack[i].Chain)
	}
	out.Frames = slices.Clone(in.Frames)
	for i := range out.Frames {
		out.Frames[i].Slots = slices.Clone(out.Frames[i].Slots)
	}
	out.FlagReasons = slices.Clone(in.FlagReasons)
	out.VMMap = slices.Clone(in.VMMap)
	out.Disasm = make([]debug.DisasmLine, len(in.Disasm))
	for i, dl := range in.Disasm {
		dl.Bytes = slices.Clone(dl.Bytes)
		out.Disasm[i] = dl
	}
	out.BreakpointAddrs = slices.Clone(in.BreakpointAddrs)
	if in.Branch != nil {
		br := *in.Branch
		out.Branch = &br
	}
	if in.Syscall != nil {
		sc := *in.Syscall
		out.Syscall = &sc
	}
	if in.Crash != nil {
		cr := *in.Crash
		out.Crash = &cr
	}
	if in.GuardHit != nil {
		out.GuardHit = new(*in.GuardHit)
	}
	out.GuardsReleased = slices.Clone(in.GuardsReleased)
	out.ABI.Violations = slices.Clone(in.ABI.Violations)
	return out
}

// abiLogLines returns the Console lines for one stop's ABI report. *paused
// tracks whether the checker was already known to be off, so a run of
// unchecked stops logs one "paused" line and the return to checking one
// "resumed" line. A report with no Reason is a snapshot that never ran the
// checker and changes nothing.
func abiLogLines(r debug.ABIReport, paused *bool) []string {
	var out []string
	switch {
	case !r.Checked && r.Reason != "" && !*paused:
		*paused = true
		out = append(out, "[abi] checks paused: "+r.Reason)
	case r.Checked && *paused:
		*paused = false
		out = append(out, "[abi] checks resumed")
	}
	for _, v := range r.Violations {
		out = append(out, "[abi] "+v.Message)
	}
	return out
}

// ToggleABICheck turns the System V ABI checker's Console reports and
// banner on or off and saves the choice as debug.abi_check. The engine keeps
// tracking either way.
func (c *Controller) ToggleABICheck() {
	c.UpdateConfigDeferred(func(cfg *config.Config) { cfg.Debug.ABICheck = !cfg.Debug.ABICheck })
}

func formatCrashLog(cr *debug.CrashInfo) string {
	line := "[crash] " + cr.Summary
	if cr.Hint != "" {
		line += "\n[crash] hint: " + cr.Hint
	}
	return line
}

// builtSourceText returns the source text of a build: the in-memory source when
// there is one, otherwise the saved file the build compiled. Read failures
// yield "", which syntax detection takes for the default flavor.
func builtSourceText(buildSrc, path string) string {
	if buildSrc != "" {
		return buildSrc
	}
	b, _ := os.ReadFile(path)
	return string(b)
}
