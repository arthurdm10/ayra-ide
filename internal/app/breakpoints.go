package app

import (
	"asm-ide/internal/debug"
	"cmp"
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

// ToggleBreakpoint toggles a breakpoint on 0-based editor line line0 of open
// tab id, stored as a 1-based source line. The UI passes the tab its editor
// holds rather than relying on the active tab, which a debugger stop can
// switch at any moment. While a launched session lives, the debugger's
// breakpoints are updated in the background. Negative lines and tabs that
// are not open are ignored.
func (c *Controller) ToggleBreakpoint(id string, line0 int) {
	if line0 < 0 {
		return
	}
	line1 := line0 + 1

	c.mu.Lock()
	if _, open := c.ws.DocumentByID(id); !open {
		c.mu.Unlock()
		return
	}
	set := c.breakpoints[id]
	if _, ok := set[line1]; ok {
		delete(set, line1)
		if len(set) == 0 {
			delete(c.breakpoints, id)
		}
	} else {
		if set == nil {
			set = make(map[int]struct{})
			c.breakpoints[id] = set
		}
		set[line1] = struct{}{}
	}
	// debugBuild is set exactly while a launched session lives, including
	// the DebugStarting stretch before its first event.
	if !c.closed && c.debugBuild != nil {
		gen := c.debugGen
		c.wg.Go(func() { c.syncBreakpoints(gen) })
	}
	c.mu.Unlock()

	c.notify()
}

// HasBreakpoint reports whether a breakpoint is set on 0-based editor line
// line0 of document id.
func (c *Controller) HasBreakpoint(id string, line0 int) bool {
	if line0 < 0 {
		return false
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.breakpoints[id][line0+1]
	return ok
}

// syncBreakpoints sends the current breakpoint set to the debug session gen.
// bpSyncMu makes the last caller read the newest set, so racing toggles
// cannot leave GDB with an older one.
func (c *Controller) syncBreakpoints(gen uint64) {
	c.bpSyncMu.Lock()
	defer c.bpSyncMu.Unlock()

	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		return
	}
	dbg := c.dbg
	bps := launchBreakpoints(c.breakpoints, c.debugBuiltID, c.debugBuiltPath, c.debugRoot)
	c.mu.Unlock()

	err := dbg.SetBreakpoints(bps)
	// ErrNotActive: the program exited meanwhile, which does not change gen.
	if err == nil || errors.Is(err, debug.ErrNotActive) || c.isDebugGenStale(gen) {
		return
	}
	c.AppendLog(splitPrefixedLines(err.Error(), "[debug] breakpoint ")...)
}

// launchBreakpoints turns per-document breakpoints into debugger file:line
// breakpoints. The built document builtID maps to builtPath, the file the
// assembler compiled (a staged temp copy when the tab was dirty). Other
// workspace documents map to their file under root, where an included file
// is read from. Scratch documents other than builtID are not part of the
// program and are skipped. The result is sorted by File, then Line.
func launchBreakpoints(bps map[string]map[int]struct{}, builtID, builtPath, root string) []debug.Breakpoint {
	var out []debug.Breakpoint
	for id, lines := range bps {
		var file string
		switch {
		case id == builtID && builtPath != "":
			file = builtPath
		case isScratchID(id) || root == "":
			continue
		default:
			file = filepath.Join(root, filepath.FromSlash(id))
		}
		for line := range lines {
			out = append(out, debug.Breakpoint{File: file, Line: line})
		}
	}
	slices.SortFunc(out, compareBreakpoints)
	return out
}

// docForFile maps a stop's source file back to a document ID: builtPath is
// builtID, a file inside root is its slash-separated relative path. It
// reports false for any other file, root itself, or an empty file.
func docForFile(file, builtID, builtPath, root string) (id string, ok bool) {
	if file == "" {
		return "", false
	}
	file = filepath.Clean(file)
	if builtPath != "" && file == filepath.Clean(builtPath) {
		return builtID, builtID != ""
	}
	if root == "" {
		return "", false
	}
	rel, err := filepath.Rel(filepath.Clean(root), file)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func compareBreakpoints(a, b debug.Breakpoint) int {
	return cmp.Or(strings.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line))
}

func isScratchID(id string) bool {
	return strings.HasPrefix(id, "scratch:")
}
