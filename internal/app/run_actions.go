package app

import (
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/workspace"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// RunBuildAndExec asynchronously assembles, links, and executes src using the
// active assembler backend. When src is empty, the active editor tab's content
// is used. Active workspace .asmide.json settings (include_paths, extra flags,
// link_libc, args, and workspace working directory) are forwarded to the build
// and execution; when the active tab is an .inc header and entry_file is
// configured, entry_file is built instead (using its open buffer if dirty).
// Any active debug session is stopped first, and the temporary BuildResult
// directory is always cleaned up when execution finishes. Calls made while
// another background operation is in progress or after Close are ignored.
func (c *Controller) RunBuildAndExec(src string) {
	c.mu.Lock()
	if c.closed || c.busy {
		c.mu.Unlock()
		return
	}
	c.busy = true
	kind := c.currentAssemblerLocked()
	backend := c.backends[kind]
	runTimeout := time.Duration(c.cfg.Toolchain.RunTimeoutSec) * time.Second
	wasDebugging := c.debugging
	dbg := c.dbg
	prevBuild := c.debugBuild
	c.debugGen++
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.debugBuild = nil
	c.statusKind = statusWarn
	c.statusText = "Building..."
	baseCtx := c.baseCtx
	req, runArgs, workDir := c.prepareBuildLocked(src)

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

		br, err := backend.Build(buildCtx, req)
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
			c.AppendLog("── BUILD ERROR ──")
			if br != nil && strings.TrimSpace(br.BuildLog) != "" {
				c.AppendLog(splitPrefixedLines(strings.TrimSpace(br.BuildLog), "")...)
			} else {
				c.AppendLog(err.Error())
			}
			return
		}

		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		c.binarySize = br.BinarySize
		c.mu.Unlock()

		c.AppendLog(fmt.Sprintf(
			"── Built %s (%d bytes) in %v ──",
			strings.ToUpper(string(kind)),
			br.BinarySize,
			br.BuildTime.Round(time.Millisecond),
		))
		c.setStatus(statusWarn, "Running...")

		rr, err := toolchain.RunArgs(baseCtx, br.BinaryPath, runArgs, workDir, runTimeout)
		if c.isClosed() {
			return
		}
		if err != nil {
			c.setStatus(statusErr, "Run error")
			c.AppendLog("exec error: " + err.Error())
			return
		}

		if outLines := splitPrefixedLines(rr.Stdout, "stdout │ "); len(outLines) > 0 {
			c.AppendLog(outLines...)
		}
		if errLines := splitPrefixedLines(rr.Stderr, "stderr │ "); len(errLines) > 0 {
			c.AppendLog(errLines...)
		}

		if rr.TimedOut {
			c.setStatus(statusErr, fmt.Sprintf("Timed out (%v)", runTimeout))
			c.AppendLog(fmt.Sprintf("[run] killed after %v timeout", runTimeout))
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

func (c *Controller) prepareBuildLocked(src string) (toolchain.BuildRequest, []string, string) {
	root := c.ws.Root()
	proj := c.ws.Project()
	active, hasActive := c.ws.Active()

	var req toolchain.BuildRequest
	if root != "" {
		req.WorkDir = root
		req.IncludePaths = slices.Clone(proj.IncludePaths)
		req.ExtraAsm = slices.Clone(proj.ExtraAsmFlags)
		req.ExtraLink = slices.Clone(proj.ExtraLinkFlags)
		req.LinkLibc = proj.LinkLibc
	}

	effectiveSrc := src
	if effectiveSrc == "" && hasActive {
		effectiveSrc = active.Content
	}

	if hasActive && !active.Scratch {
		usedEntry := false
		if strings.EqualFold(filepath.Ext(active.RelPath), ".inc") && proj.EntryFile != "" && root != "" {
			if entryAbs, cleanEntry, err := workspace.SafeJoin(root, proj.EntryFile); err == nil {
				if entryDoc, open := c.ws.DocumentByID(cleanEntry); open && entryDoc.Dirty {
					req.Source = entryDoc.Content
					req.SourcePath = entryAbs
				} else {
					req.Source = ""
					req.SourcePath = entryAbs
				}
				usedEntry = true
			}
		}
		if !usedEntry {
			if !active.Dirty && effectiveSrc == active.Content {
				req.Source = ""
				req.SourcePath = active.AbsPath
			} else {
				req.Source = effectiveSrc
				req.SourcePath = active.AbsPath
			}
		}
	} else {
		req.Source = effectiveSrc
		req.LinkLibc = hasActive && c.scratchLibc[active.ID]
	}

	return req, slices.Clone(proj.Args), root
}
