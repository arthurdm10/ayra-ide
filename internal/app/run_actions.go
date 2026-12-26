package app

import (
	"context"
	"fmt"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// RunBuildAndExec asynchronously assembles, links, and executes src using the
// active assembler backend. When src is empty, the active editor tab's content
// is used. Active workspace .ayra.json settings (include_paths, extra flags,
// link_libc, args, and workspace working directory) are forwarded to the build
// and execution; when the active tab is an .inc header and entry_file is
// configured, entry_file is built instead (using its open buffer if dirty).
// Any active debug session is stopped first, and the temporary BuildResult
// directory is always cleaned up when execution finishes. The program runs on
// a pseudo-terminal: its output streams into the Console log as "│ " lines,
// SendConsoleInput feeds its stdin, InterruptDebug sends it ^C, and StopDebug
// ends it. toolchain.run_timeout_sec limits the processor time it uses, so a
// program that waits for input is not ended; 0 means no limit. Calls made while
// another background operation is in progress or after Close are ignored.
func (c *Controller) RunBuildAndExec(src string) {
	c.mu.Lock()
	if c.refuseBusyLocked() {
		c.mu.Unlock()
		c.notify()
		return
	}
	c.busy = true
	kind := c.currentAssemblerLocked()
	backend := c.backends[kind]
	runTimeout := time.Duration(c.cfg.Toolchain.RunTimeoutSec) * time.Second
	wasDebugging, dbg, prevBuild := c.stopDebugLocked()
	c.statusKind = statusWarn
	c.statusText = "Building..."
	baseCtx := c.baseCtx
	plan := c.prepareBuildLocked(src, "")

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

		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		c.binarySize = br.BinarySize
		c.mu.Unlock()

		c.reportBuild(plan, br, nil, fmt.Sprintf(
			"── Built %s (%d bytes) in %v ──",
			strings.ToUpper(string(kind)),
			br.BinarySize,
			br.BuildTime.Round(time.Millisecond),
		))
		c.setStatus(statusWarn, "Running...")

		cs, err := c.openConsole()
		if err != nil {
			c.setStatus(statusErr, "Run error")
			c.AppendLog("[run] cannot open console: " + err.Error())
			return
		}
		runCtx, cancelRun := context.WithCancel(baseCtx)
		c.mu.Lock()
		c.console = cs
		c.runCancel = cancelRun
		c.mu.Unlock()
		c.notify()

		rr, err := toolchain.RunConsole(runCtx, br.BinaryPath, plan.Args, plan.WorkDir, cs.slave, toolchain.RunLimit{CPU: runTimeout})
		stopped := runCtx.Err() != nil
		c.mu.Lock()
		c.console = nil
		c.runCancel = nil
		c.mu.Unlock()
		cancelRun()
		// The program's last output must be logged before its exit line.
		c.endConsole(cs)

		if c.isClosed() {
			return
		}
		if err != nil {
			if stopped {
				c.setStatus(statusIdle, "Run stopped")
				c.AppendLog("[run] stopped")
				return
			}
			c.setStatus(statusErr, "Run error")
			c.AppendLog("exec error: " + err.Error())
			return
		}

		if rr.TimedOut {
			c.setStatus(statusErr, fmt.Sprintf("Timed out (%v)", runTimeout))
			c.AppendLog(fmt.Sprintf("[run] stopped the program after %v of processor time: it may be in an endless loop (toolchain.run_timeout_sec; 0 = no limit)", runTimeout))
			return
		}

		c.setStatus(statusOk, fmt.Sprintf("Exited %d (%v)", rr.ExitCode, rr.Duration.Round(time.Microsecond)))
		c.AppendLog(fmt.Sprintf(
			"[run] exit code = %d (0x%X) in %v",
			rr.ExitCode,
			rr.ExitCode,
			rr.Duration.Round(time.Microsecond),
		))
	})
	c.mu.Unlock()

	c.notify()
}

// buildPlan is what a Run or Debug builds and how the program is launched.
type buildPlan struct {
	Req       toolchain.BuildRequest
	Assembler toolchain.Kind // selected when the build started
	Args      []string
	WorkDir   string
	DocID     string // ID of the document actually built (entry_file when building from an .inc tab)
}

// prepareBuildLocked plans a build of src as the active tab. A non-empty
// targetID builds that document instead, from its open buffer or, when its
// tab was closed, its file on disk; src is ignored then because it is the
// active tab's text. A closed scratch target falls back to the active tab.
func (c *Controller) prepareBuildLocked(src, targetID string) buildPlan {
	root := c.ws.Root()
	proj := c.ws.Project()
	doc, hasDoc := c.ws.Active()
	if targetID != "" {
		if t, open := c.ws.DocumentByID(targetID); open {
			doc, hasDoc, src = t, true, ""
		} else if root != "" && !isScratchID(targetID) {
			if abs, clean, err := workspace.SafeJoin(root, targetID); err == nil {
				// The tab was closed: build the file on disk.
				doc, hasDoc, src = workspace.Document{ID: clean, RelPath: clean, AbsPath: abs}, true, ""
			}
		}
	}

	var req toolchain.BuildRequest
	if root != "" {
		req.WorkDir = root
		req.IncludePaths = slices.Clone(proj.IncludePaths)
		req.ExtraAsm = slices.Clone(proj.ExtraAsmFlags)
		req.ExtraLink = slices.Clone(proj.ExtraLinkFlags)
		req.LinkLibc = proj.LinkLibc
	}

	var docID string
	if hasDoc {
		docID = doc.ID
	}

	effectiveSrc := src
	if effectiveSrc == "" && hasDoc {
		effectiveSrc = doc.Content
	}

	if hasDoc && !doc.Scratch {
		usedEntry := false
		if strings.EqualFold(filepath.Ext(doc.RelPath), ".inc") && proj.EntryFile != "" && root != "" {
			if entryAbs, cleanEntry, err := workspace.SafeJoin(root, proj.EntryFile); err == nil {
				if entryDoc, open := c.ws.DocumentByID(cleanEntry); open && entryDoc.Dirty {
					req.Source = entryDoc.Content
					req.SourcePath = entryAbs
				} else {
					req.Source = ""
					req.SourcePath = entryAbs
				}
				usedEntry = true
				docID = cleanEntry
			}
		}
		if !usedEntry {
			if !doc.Dirty && effectiveSrc == doc.Content {
				req.Source = ""
				req.SourcePath = doc.AbsPath
			} else {
				req.Source = effectiveSrc
				req.SourcePath = doc.AbsPath
			}
		}
	} else {
		req.Source = effectiveSrc
		req.LinkLibc = hasDoc && c.scratchLibc[doc.ID]
	}

	return buildPlan{Req: req, Assembler: c.currentAssemblerLocked(), Args: slices.Clone(proj.Args), WorkDir: root, DocID: docID}
}
