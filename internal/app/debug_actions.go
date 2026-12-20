package app

import (
	"asm-ide/internal/debug"
	"asm-ide/internal/lang"
	"asm-ide/internal/toolchain"
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

// ToggleRegisterDecimal switches register formatting between hexadecimal and
// decimal display modes and triggers a redraw.
func (c *Controller) ToggleRegisterDecimal() {
	c.mu.Lock()
	c.showDecimal = !c.showDecimal
	c.mu.Unlock()

	c.notify()
}

// ToggleBreakpoint toggles a breakpoint on 0-based editor line line0, storing
// it as a 1-based source line number for the debugger. Negative line numbers
// are ignored.
func (c *Controller) ToggleBreakpoint(line0 int) {
	if line0 < 0 {
		return
	}
	line1 := line0 + 1

	c.mu.Lock()
	if _, ok := c.breakpoints[line1]; ok {
		delete(c.breakpoints, line1)
	} else {
		c.breakpoints[line1] = struct{}{}
	}
	c.mu.Unlock()

	c.notify()
}

// HasBreakpoint reports whether a breakpoint is set on 0-based editor line line0.
func (c *Controller) HasBreakpoint(line0 int) bool {
	if line0 < 0 {
		return false
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.breakpoints[line0+1]
	return ok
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
	bps := slices.Sorted(maps.Keys(c.breakpoints))
	wasDebugging := c.debugging
	dbg := c.dbg
	prevBuild := c.debugBuild
	c.debugGen++
	gen := c.debugGen
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.debugBuild = nil
	c.statusKind = statusWarn
	c.statusText = "Starting debugger..."
	baseCtx := c.baseCtx
	req, runArgs, workDir := c.prepareBuildLocked(src)

	c.wg.Go(func() {
		defer c.finishBusy()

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
			if c.isDebugGenStale(gen, false) {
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
		if c.isDebugGenStale(gen, false) {
			_ = br.Cleanup()
			return
		}

		startCtx, cancelStart := context.WithTimeout(baseCtx, defaultDebugStartDelay)
		defer cancelStart()

		launchBPs := make([]debug.Breakpoint, len(bps))
		for i, l := range bps {
			launchBPs[i] = debug.Breakpoint{File: br.SourcePath, Line: l}
		}
		syntax := ""
		if lang.DetectSyntaxFlavor(debugSyntaxSource(req.Source, br.SourcePath), string(kind)) == lang.SyntaxIntel {
			syntax = "intel"
		}

		snap, err := dbg.Start(startCtx, debug.LaunchSpec{
			BinaryPath:  br.BinaryPath,
			Breakpoints: launchBPs,
			Args:        runArgs,
			WorkDir:     workDir,
			Syntax:      syntax,
			StopAtMain:  req.LinkLibc,
		})
		if err != nil {
			_ = br.Cleanup()
			if c.isDebugGenStale(gen, false) {
				return
			}
			c.setStatus(statusErr, "Debug start failed")
			c.AppendLog("[debug] " + err.Error())
			return
		}

		c.mu.Lock()
		if c.closed || c.debugGen != gen {
			c.mu.Unlock()
			dbg.Stop()
			_ = br.Cleanup()
			return
		}
		c.binarySize = br.BinarySize
		c.debugSnap = cloneDebugSnapshot(snap)
		if snap.Exited {
			c.debugging = false
			c.activeLine = 0
			c.statusKind = statusOk
			c.statusText = fmt.Sprintf("Process exited (%d)", snap.ExitCode)
		} else {
			c.debugging = true
			c.activeLine = snap.Line
			c.debugBuild = br
			c.statusKind = statusWarn
			c.statusText = fmt.Sprintf("Paused @ line %d (RIP 0x%x)", snap.Line, snap.RIP)
		}
		c.mu.Unlock()

		if outLines := splitPrefixedLines(snap.TargetOut, "stdout │ "); len(outLines) > 0 {
			c.AppendLog(outLines...)
		}

		if snap.Exited {
			dbg.Stop()
			_ = br.Cleanup()
			c.AppendLog(fmt.Sprintf("[debug] exited with code %d (0x%X)", snap.ExitCode, snap.ExitCode))
			return
		}
		c.AppendLog(fmt.Sprintf("[debug] paused at line %d (RIP=0x%016x)", snap.Line, snap.RIP))
	})
	c.mu.Unlock()

	c.notify()
}

// StepDebug asynchronously advances the active debug session according to
// action: "si" (single instruction), "ni" (next instruction over calls), or
// "continue" (resume until breakpoint or exit). Unknown actions or calls made
// when no session is active or another operation is busy are ignored.
func (c *Controller) StepDebug(action string) {
	if action != "si" && action != "ni" && action != "continue" {
		return
	}

	c.mu.Lock()
	if c.closed || c.busy || !c.debugging || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	c.busy = true
	dbg := c.dbg
	gen := c.debugGen

	c.wg.Go(func() {
		defer c.finishBusy()

		var (
			snap debug.Snapshot
			err  error
		)
		switch action {
		case "si":
			snap, err = dbg.StepInstruction()
		case "ni":
			snap, err = dbg.NextInstruction()
		case "continue":
			snap, err = dbg.Continue()
		}

		if err != nil {
			if c.isDebugGenStale(gen, true) {
				return
			}
			c.setStatus(statusErr, "Step error")
			c.AppendLog("[debug] " + err.Error())
			return
		}

		var brToClean *toolchain.BuildResult
		c.mu.Lock()
		if c.closed || !c.debugging || c.debugGen != gen {
			c.mu.Unlock()
			return
		}
		c.debugSnap = cloneDebugSnapshot(snap)
		if snap.Exited {
			c.debugging = false
			c.activeLine = 0
			brToClean = c.debugBuild
			c.debugBuild = nil
			c.statusKind = statusOk
			c.statusText = fmt.Sprintf("Process exited (%d)", snap.ExitCode)
		} else {
			c.activeLine = snap.Line
			c.statusKind = statusWarn
			c.statusText = fmt.Sprintf("Paused @ line %d (RIP 0x%x)", snap.Line, snap.RIP)
		}
		c.mu.Unlock()

		if outLines := splitPrefixedLines(snap.TargetOut, "stdout │ "); len(outLines) > 0 {
			c.AppendLog(outLines...)
		}

		if snap.Exited {
			dbg.Stop()
			if brToClean != nil {
				_ = brToClean.Cleanup()
			}
			c.AppendLog(fmt.Sprintf("[debug] exited with code %d (0x%X)", snap.ExitCode, snap.ExitCode))
		}
	})
	c.mu.Unlock()

	c.notify()
}

// StopDebug terminates any active debug session, clears debugger state,
// removes its tracked build directory, and signals a redraw.
func (c *Controller) StopDebug() {
	c.mu.Lock()
	wasDebugging := c.debugging
	dbg := c.dbg
	br := c.debugBuild
	c.debugGen++
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.debugBuild = nil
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
	wasDebugging = c.debugging
	dbg = c.dbg
	br = c.debugBuild
	c.debugGen++
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.debugBuild = nil
	if wasDebugging {
		c.statusKind = statusIdle
		c.statusText = "Ready"
	}
	return wasDebugging, dbg, br
}

func (c *Controller) isDebugGenStale(gen uint64, requireDebugging bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.debugGen != gen {
		return true
	}
	return requireDebugging && !c.debugging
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
