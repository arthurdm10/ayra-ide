package app

import (
	"asm-ide/internal/debug"
	"cmp"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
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

// ToggleAddressBreakpoint toggles an instruction-address breakpoint for the
// active debug session. If GDB rejects the address (e.g. ErrMidInstruction),
// the toggle is rolled back and the error is logged.
func (c *Controller) ToggleAddressBreakpoint(addr uint64) {
	if addr == 0 {
		return
	}
	c.mu.Lock()
	if c.closed || c.debugState == DebugIdle || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	_, wasSet := c.addrBPs[addr]
	if wasSet {
		delete(c.addrBPs, addr)
	} else {
		c.addrBPs[addr] = struct{}{}
	}
	gen := c.debugGen
	c.wg.Go(func() { c.syncAddressBreakpoints(gen, addr, wasSet) })
	c.mu.Unlock()
	c.notify()
}

// syncAddressBreakpoints serializes address-breakpoint updates on bpSyncMu and
// re-reads c.addrBPs under c.mu so rapid toggles cannot overwrite GDB with a
// stale set. On failure it rolls back addr only if no later toggle flipped it.
func (c *Controller) syncAddressBreakpoints(gen, addr uint64, wasSet bool) {
	c.bpSyncMu.Lock()
	defer c.bpSyncMu.Unlock()

	c.mu.Lock()
	if c.closed || c.debugGen != gen || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	dbg := c.dbg
	addrs := slices.Sorted(maps.Keys(c.addrBPs))
	c.mu.Unlock()

	err := dbg.SetAddressBreakpoints(addrs)
	if err == nil || errors.Is(err, debug.ErrNotActive) || c.isDebugGenStale(gen) {
		return
	}
	failed := parseFailedAddrBPs(err)
	c.mu.Lock()
	if !c.closed && c.debugGen == gen {
		if len(failed) > 0 {
			for _, fa := range failed {
				if slices.Contains(addrs, fa) {
					delete(c.addrBPs, fa)
				} else {
					c.addrBPs[fa] = struct{}{}
				}
			}
		} else {
			_, currentlySet := c.addrBPs[addr]
			if currentlySet == !wasSet {
				if wasSet {
					c.addrBPs[addr] = struct{}{}
				} else {
					delete(c.addrBPs, addr)
				}
			}
		}
	}
	c.mu.Unlock()
	c.AppendLog(splitPrefixedLines(err.Error(), "[debug] address breakpoint ")...)
}

func parseFailedAddrBPs(err error) []uint64 {
	var out []uint64
	for line := range strings.SplitSeq(err.Error(), "\n") {
		line = strings.TrimSpace(line)
		hexPart, _, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.HasPrefix(hexPart, "0x") || strings.HasPrefix(hexPart, "0X") {
			if v, pErr := strconv.ParseUint(hexPart[2:], 16, 64); pErr == nil && v != 0 {
				out = append(out, v)
			}
		}
	}
	return out
}

// ToggleDisasmBreakpoint toggles a breakpoint on a disassembled instruction:
// if the line maps to an open source document, it toggles the unified source
// breakpoint; otherwise it toggles an instruction-address breakpoint.
func (c *Controller) ToggleDisasmBreakpoint(line debug.DisasmLine) {
	if line.File != "" && line.Line > 0 {
		c.mu.Lock()
		docID, mapped := docForFile(line.File, c.debugBuiltID, c.debugBuiltPath, c.debugRoot)
		if mapped {
			_, mapped = c.ws.DocumentByID(docID)
		}
		c.mu.Unlock()
		if mapped {
			c.ToggleBreakpoint(docID, line.Line-1)
			return
		}
	}
	c.ToggleAddressBreakpoint(line.Address)
}

// effectiveBreakpointAddrsLocked reconciles the last stop snapshot's resolved
// breakpoint addresses with live source and address breakpoint toggles so the
// Disasm panel updates immediately while paused.
func (c *Controller) effectiveBreakpointAddrsLocked() []uint64 {
	if c.debugState == DebugIdle {
		return nil
	}
	type srcLoc struct {
		docID string
		line  int
	}
	addrToLoc := make(map[uint64]srcLoc)
	firstAddrForLoc := make(map[srcLoc]uint64)
	for _, dl := range c.debugSnap.Disasm {
		if dl.Address == 0 || dl.File == "" || dl.Line <= 0 {
			continue
		}
		if docID, ok := docForFile(dl.File, c.debugBuiltID, c.debugBuiltPath, c.debugRoot); ok {
			loc := srcLoc{docID: docID, line: dl.Line}
			addrToLoc[dl.Address] = loc
			if _, exists := firstAddrForLoc[loc]; !exists {
				firstAddrForLoc[loc] = dl.Address
			}
		}
	}

	seen := make(map[uint64]struct{}, len(c.debugSnap.BreakpointAddrs)+len(c.addrBPs))
	seenLoc := make(map[srcLoc]struct{})
	for _, addr := range c.debugSnap.BreakpointAddrs {
		if addr == 0 {
			continue
		}
		if loc, ok := addrToLoc[addr]; ok {
			if _, set := c.breakpoints[loc.docID][loc.line]; set {
				seen[addr] = struct{}{}
				seenLoc[loc] = struct{}{}
			}
			continue
		}
		if _, wasAddrBP := c.stopAddrBPs[addr]; wasAddrBP {
			continue
		}
		seen[addr] = struct{}{}
	}
	for addr := range c.addrBPs {
		if addr != 0 {
			seen[addr] = struct{}{}
			if loc, ok := addrToLoc[addr]; ok {
				seenLoc[loc] = struct{}{}
			}
		}
	}
	for loc, firstAddr := range firstAddrForLoc {
		if _, already := seenLoc[loc]; already {
			continue
		}
		if _, set := c.breakpoints[loc.docID][loc.line]; set {
			seen[firstAddr] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(seen))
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
