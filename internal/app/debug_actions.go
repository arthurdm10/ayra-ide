package app

import (
	"asm-ide/internal/debug"
	"asm-ide/internal/lang"
	"asm-ide/internal/toolchain"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ToggleRegisterDecimal switches register formatting between hexadecimal and
// decimal display modes and triggers a redraw.
func (c *Controller) ToggleRegisterDecimal() {
	c.mu.Lock()
	c.showDecimal = !c.showDecimal
	c.mu.Unlock()

	c.notify()
}

// StartDebug asynchronously builds src and launches the configured debugger
// engine with the current breakpoint set. When src is empty, the active editor
// tab's content is used. Active workspace .asmide.json settings (include_paths,
// extra flags, link_libc, args, and workspace working directory) are forwarded
// to the build and debug LaunchSpec; when the active tab is an .inc header and
// entry_file is configured, entry_file is built instead (using its open buffer
// if dirty). The compiled BuildResult directory is retained while debugging
// and cleaned up when the target exits, on a subsequent build/debug start, on
// workspace/assembler switch, on StopDebug, or on Close.
func (c *Controller) StartDebug(src string) {
	c.startDebug(src, "")
}

// startDebug is StartDebug building document targetID instead of the active
// tab when targetID is set (see prepareBuildLocked).
func (c *Controller) startDebug(src, targetID string) {
	c.mu.Lock()
	if c.closed || c.busy {
		c.mu.Unlock()
		return
	}
	if !c.debugAvail || c.dbg == nil {
		c.statusKind = statusErr
		c.statusText = "Debugger not available"
		c.mu.Unlock()
		c.AppendLog("[debug] debugger is not available")
		return
	}

	c.busy = true
	kind := c.currentAssemblerLocked()
	backend := c.backends[kind]
	wasDebugging, dbg, prevBuild := c.stopDebugLocked()
	gen := c.debugGen
	c.debugState = DebugStarting
	c.statusKind = statusWarn
	c.statusText = "Starting debugger..."
	baseCtx := c.baseCtx
	plan := c.prepareBuildLocked(src, targetID)
	req := plan.Req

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
		if prevBuild != nil {
			_ = prevBuild.Cleanup()
		}

		if backend == nil || !backend.Available() {
			c.setStatus(statusErr, fmt.Sprintf("Assembler %s unavailable", strings.ToUpper(string(kind))))
			c.AppendLog(fmt.Sprintf("[build] assembler %s is not available", kind))
			return
		}

		buildCtx, cancelBuild := context.WithTimeout(baseCtx, defaultBuildTimeout)
		defer cancelBuild()

		br, err := backend.Build(buildCtx, req)
		if err != nil {
			if br != nil {
				_ = br.Cleanup()
			}
			if c.isDebugGenStale(gen) {
				return
			}
			c.setStatus(statusErr, "Build failed")
			c.AppendLog("── BUILD ERROR ──")
			if br != nil && strings.TrimSpace(br.BuildLog) != "" {
				c.AppendLog(splitPrefixedLines(strings.TrimSpace(br.BuildLog), "")...)
			} else {
				c.AppendLog(err.Error())
			}
			return
		}
		if c.isDebugGenStale(gen) {
			_ = br.Cleanup()
			return
		}

		startCtx, cancelStart := context.WithTimeout(baseCtx, defaultDebugStartDelay)
		defer cancelStart()

		cs, err := c.openConsole()
		if err != nil {
			_ = br.Cleanup()
			c.setStatus(statusErr, "Debug start failed")
			c.AppendLog("[debug] cannot open console: " + err.Error())
			return
		}

		// GDB reports resolved paths; resolve root once so stops map back.
		root := plan.WorkDir
		if root != "" {
			if r, err := filepath.EvalSymlinks(root); err == nil {
				root = r
			}
		}
		// Read after the build so toggles made during it are included.
		c.mu.Lock()
		launchBPs := launchBreakpoints(c.breakpoints, plan.DocID, br.SourcePath, root)
		c.mu.Unlock()
		syntax := ""
		if lang.DetectSyntaxFlavor(debugSyntaxSource(req.Source, br.SourcePath), string(kind)) == lang.SyntaxIntel {
			syntax = "intel"
		}

		events, err := dbg.Start(startCtx, debug.LaunchSpec{
			BinaryPath:  br.BinaryPath,
			Breakpoints: launchBPs,
			Args:        plan.Args,
			WorkDir:     plan.WorkDir,
			TTY:         cs.slave.Name(),
			Syntax:      syntax,
			StopAtMain:  req.LinkLibc,
		})
		if err != nil {
			c.endConsole(cs)
			_ = br.Cleanup()
			if c.isDebugGenStale(gen) {
				return
			}
			c.setStatus(statusErr, "Debug start failed")
			c.AppendLog("[debug] " + err.Error())
			return
		}

		c.mu.Lock()
		if c.closed || c.debugGen != gen {
			c.mu.Unlock()
			// StopDebug (or a newer action) raced the launch: end the session
			// it could not see. busy is still held, so no newer session exists.
			dbg.Stop()
			c.endConsole(cs)
			_ = br.Cleanup()
			return
		}
		c.binarySize = br.BinarySize
		c.debugBuild = br
		c.console = cs
		c.debugBuiltID = plan.DocID
		c.debugBuiltPath = br.SourcePath
		c.debugRoot = root
		launched = true
		c.wg.Go(func() { c.consumeDebugEvents(gen, events, br, cs) })
		// Toggles made since launchBPs was read reach no session otherwise.
		c.wg.Go(func() { c.syncBreakpoints(gen) })
		c.mu.Unlock()
	})
	c.mu.Unlock()

	c.notify()
}

// consumeDebugEvents applies one session's events to the controller state
// until the channel closes. Events from a superseded session (stale gen) are
// drained and ignored. It never calls dbg.Stop: the engine has one session
// slot, so a late Stop here could end a newer session.
//
// It owns the session's console cs and ends it exactly once: at exit before
// the exit line is logged, or when the channel closes (every Stop path) or
// the controller shuts down.
func (c *Controller) consumeDebugEvents(gen uint64, events <-chan debug.Event, br *toolchain.BuildResult, cs *consoleSession) {
	defer func() { c.endConsole(cs) }()
	var partial strings.Builder // GDB splits console text across records
	exited := false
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

		c.mu.Lock()
		if c.closed || c.debugGen != gen {
			c.mu.Unlock()
			continue
		}
		var cleanup *toolchain.BuildResult
		var showDoc string // document to bring to front for this stop
		switch ev.Kind {
		case debug.EventRunning:
			c.debugState = DebugRunning
			c.statusKind = statusWarn
			c.statusText = "Running…"
		case debug.EventStopped:
			snap := ev.Snapshot
			c.debugState = DebugStopped
			c.debugSnap = cloneDebugSnapshot(snap)
			c.activeLine = snap.Line
			docID, mapped := docForFile(snap.File, c.debugBuiltID, c.debugBuiltPath, c.debugRoot)
			c.stopDocID = docID
			if mapped && docID != c.ws.ActiveID() {
				showDoc = docID
			}
			verb := "Paused"
			if snap.Signal == "SIGINT" {
				verb = "Interrupted"
			}
			c.statusKind = statusWarn
			if mapped {
				c.statusText = fmt.Sprintf("%s @ line %d (RIP 0x%x)", verb, snap.Line, snap.RIP)
			} else {
				c.statusText = fmt.Sprintf("%s @ 0x%x (no source)", verb, snap.RIP)
			}
		case debug.EventExited:
			exited = true
			cleanup = c.endDebugLocked(br, cs)
			c.statusKind = statusOk
			c.statusText = fmt.Sprintf("Process exited (%d)", ev.ExitCode)
		}
		c.mu.Unlock()

		if cleanup != nil {
			_ = cleanup.Cleanup()
		}
		if showDoc != "" && !c.isDebugGenStale(gen) {
			c.showDocument(showDoc)
		}
		if ev.Kind == debug.EventExited {
			// The program's last output must be logged before its exit line.
			c.endConsole(cs)
			cs = nil
			msg := fmt.Sprintf("[debug] exited with code %d", ev.ExitCode)
			if ev.Text != "" {
				msg += " (" + ev.Text + ")"
			}
			c.AppendLog(msg)
			continue
		}
		c.notify()
	}

	if rest := gdbLogLines(partial.String()); len(rest) > 0 && !c.isDebugGenStale(gen) {
		c.AppendLog(rest...)
	}
	if exited {
		return
	}
	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		return
	}
	cleanup := c.endDebugLocked(br, cs)
	c.statusKind = statusErr
	c.statusText = "Debugger terminated"
	c.mu.Unlock()
	if cleanup != nil {
		_ = cleanup.Cleanup()
	}
	c.AppendLog("[debug] debugger terminated unexpectedly")
}

// endDebugLocked returns the controller to DebugIdle after the session behind
// br and cs ended on its own, and returns br for cleanup if it is still
// tracked. It stops routing input to cs; the caller ends cs.
func (c *Controller) endDebugLocked(br *toolchain.BuildResult, cs *consoleSession) *toolchain.BuildResult {
	if c.console == cs {
		c.console = nil
	}
	c.debugState = DebugIdle
	c.activeLine = 0
	c.stopDocID = ""
	c.debugSnap = debug.Snapshot{}
	if c.debugBuild != br {
		return nil
	}
	c.debugBuild = nil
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

	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	c.debugState = DebugRunning
	dbg := c.dbg
	gen := c.debugGen
	c.wg.Go(func() {
		err := call(dbg)
		if err == nil {
			return
		}
		c.mu.Lock()
		// Restore only the DebugRunning set above; a stop or exit that raced
		// in must win.
		if !c.closed && c.debugGen == gen && c.debugState == DebugRunning {
			c.debugState = DebugStopped
		}
		c.mu.Unlock()
		c.AppendLog("[debug] " + err.Error())
	})
	c.mu.Unlock()

	c.notify()
}

// InterruptDebug asynchronously pauses a running debug target; the pause
// arrives as a stop event. While a Run executes it sends ^C to the program's
// terminal instead. It is ignored otherwise.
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
// own buffer, and ignores src: a stop may have switched the active tab to an
// included file, which is not the program. Otherwise it starts from src with
// the same semantics as StartDebug. While a start or a Run still holds busy
// the new session cannot begin; the stop still applies and the dropped
// restart is logged rather than silently lost.
func (c *Controller) RestartDebug(src string) {
	c.mu.Lock()
	target := ""
	if c.debugBuild != nil { // debugBuiltID outlives its session; debugBuild does not
		target = c.debugBuiltID
	}
	c.mu.Unlock()

	c.StopDebug()
	c.mu.Lock()
	busy := c.busy && !c.closed
	c.mu.Unlock()
	if busy {
		c.AppendLog("[debug] restart ignored while busy")
		return
	}
	c.startDebug(src, target)
}

// StopDebug terminates any active debug session or executing Run, clears
// debugger state, removes its tracked build directory, and signals a redraw.
func (c *Controller) StopDebug() {
	c.mu.Lock()
	if c.runCancel != nil {
		c.runCancel()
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
	dbg = c.dbg
	br = c.debugBuild
	c.debugGen++
	c.debugState = DebugIdle
	c.activeLine = 0
	c.stopDocID = ""
	c.debugSnap = debug.Snapshot{}
	c.debugBuild = nil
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
	out.Stack = slices.Clone(in.Stack)
	return out
}

// debugSyntaxSource returns the text used to detect the assembly syntax flavor:
// the in-memory build source when there is one, otherwise the saved file the
// build compiled. Read failures yield "", which detects as the default flavor.
func debugSyntaxSource(buildSrc, path string) string {
	if buildSrc != "" {
		return buildSrc
	}
	b, _ := os.ReadFile(path)
	return string(b)
}
