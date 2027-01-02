package app

import (
	"cmp"
	"context"
	"fmt"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// RunBuildAndExec asynchronously assembles, links, and executes src, the text of
// open tab tabID, using the active assembler backend. When src is empty, the
// tab's content is used. The UI passes the tab its editor shows, as for
// UpdateTabContent: a debugger stop can make another one active meanwhile. The
// call does not change the active tab. When tabID is no longer open, it only logs
// that nothing was built.
//
// Active workspace .ayra.json settings (include_paths, extra flags, link_libc,
// args, and workspace working directory) are forwarded to the build and
// execution; when the tab is an .inc header and entry_file is configured,
// entry_file is built instead (using its open buffer if dirty).
//
// Any active debug session is stopped first, and the temporary BuildResult
// directory is always cleaned up when execution finishes. The program runs on
// a pseudo-terminal: its output streams into the Console log as "│ " lines,
// SendConsoleInput feeds its stdin, InterruptDebug sends it ^C, and StopDebug
// ends it. toolchain.run_timeout_sec limits the processor time it uses, so a
// program that waits for input is not ended; 0 means no limit. Calls made while
// another background operation is in progress or after Close are ignored.
func (c *Controller) RunBuildAndExec(src, tabID string) {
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
	runTimeout := time.Duration(c.cfg.Toolchain.RunTimeoutSec) * time.Second
	wasDebugging, dbg, prevBuild := c.stopDebugLocked()
	c.statusKind = statusWarn
	c.statusText = "Building..."
	runCtx, cancelRun := context.WithCancel(c.baseCtx)
	c.buildCancel = cancelRun

	c.wg.Go(func() {
		defer c.finishBusy()
		defer func() {
			cancelRun()
			c.mu.Lock()
			c.buildCancel = nil
			c.mu.Unlock()
		}()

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

		machine := plan.Req.Machine != ""
		var qemu string
		if machine {
			var ok bool
			if qemu, ok = c.findQEMU(); !ok {
				return
			}
		}

		buildCtx, cancel := context.WithTimeout(runCtx, defaultBuildTimeout)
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
		runStopped := func() {
			c.setStatus(statusIdle, "Run stopped")
			c.AppendLog("[run] stopped")
		}
		if runCtx.Err() != nil {
			runStopped()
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

		cs, err := c.openConsole(machine)
		if err != nil {
			c.setStatus(statusErr, "Run error")
			c.AppendLog("[run] cannot open console: " + err.Error())
			return
		}
		c.mu.Lock()
		c.console = cs
		c.runCancel, c.buildCancel = cancelRun, nil
		c.mu.Unlock()
		c.notify()

		program, args, dir, limit := br.BinaryPath, plan.Args, plan.WorkDir, toolchain.RunLimit{CPU: runTimeout}
		if machine {
			program, limit = qemu, toolchain.RunLimit{} // an operating system idles until it is stopped
			dir, args = machineRunArgs(br)
		}
		rr, err := toolchain.RunConsole(runCtx, program, args, dir, cs.slave, limit)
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
				runStopped()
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

		if machine {
			c.setStatus(statusOk, fmt.Sprintf("Machine stopped (%d)", rr.ExitCode))
			c.AppendLog(fmt.Sprintf("[run] the machine stopped after %v (QEMU exit status %d). If you did not expect that, Debug shows where", rr.Duration.Round(time.Millisecond), rr.ExitCode))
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
	wsSeq     uint64 // the workspace DocID is in
}

// prepareBuildLocked plans a build of src as document id, or of that document's
// own content when src is empty. A document without a tab is not built: the
// reason is logged and ok is false. With orDisk, its file is built instead.
func (c *Controller) prepareBuildLocked(src, id string, orDisk bool) (plan buildPlan, ok bool) {
	root := c.ws.Root()
	proj := c.ws.Project()
	doc, ok := c.ws.DocumentByID(id)
	if !ok && orDisk && root != "" && !isScratchID(id) {
		if abs, clean, err := workspace.SafeJoin(root, id); err == nil {
			doc, ok = workspace.Document{ID: clean, RelPath: clean, AbsPath: abs}, true
		}
	}
	if !ok {
		c.logNotOpenLocked(id)
		return buildPlan{}, false
	}

	var req toolchain.BuildRequest
	if root != "" {
		req.WorkDir = root
		req.IncludePaths = slices.Clone(proj.IncludePaths)
		req.ExtraAsm = slices.Clone(proj.ExtraAsmFlags)
		req.ExtraLink = slices.Clone(proj.ExtraLinkFlags)
		req.LinkLibc = proj.LinkLibc
		if !doc.Scratch {
			req.Machine = proj.Machine
		}
	}

	docID := doc.ID
	effectiveSrc := cmp.Or(src, doc.Content)

	if !doc.Scratch {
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
		req.LinkLibc = c.scratchLibc[doc.ID]
	}

	return buildPlan{Req: req, Assembler: c.currentAssemblerLocked(), Args: slices.Clone(proj.Args), WorkDir: root, DocID: docID, wsSeq: c.wsSeq}, true
}

// logNotOpenLocked says why a command given for tab id does nothing.
func (c *Controller) logNotOpenLocked(id string) {
	if id == "" {
		c.appendLogLocked("[build] nothing to build: no file is open")
		return
	}
	c.appendLogLocked(fmt.Sprintf("[build] nothing was built: %s is not open any more", id))
}
