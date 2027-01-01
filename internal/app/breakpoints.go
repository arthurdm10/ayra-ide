package app

import (
	"cmp"
	"errors"
	"fmt"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// BreakpointOptions are the per-line breakpoint settings beyond "stop here".
// The zero value is a plain enabled breakpoint.
type BreakpointOptions struct {
	Disabled    bool   // kept in the gutter but never stops the program
	Condition   string // GDB expression; "" stops every time
	IgnoreCount int    // hits to skip before the first stop
	LogMessage  string // non-empty: print "{expr}" template and keep running
}

// BreakpointMark is how a breakpoint is drawn.
type BreakpointMark uint8

// NoBreakpoint is the zero value, so that a lookup of an unmarked line gives it.
const (
	NoBreakpoint BreakpointMark = iota
	PlainBreakpoint
	BreakpointWithOptions // a condition, a skip count or a log message
	DisabledBreakpoint    // whatever its options
	// BreakpointElsewhere is a row of a listing whose source line has a breakpoint
	// at another of its instructions: toggling this row removes that one.
	BreakpointElsewhere
	// BreakpointBelow is on a line without code, so the program stops at the next
	// line that has some, and BreakpointNever has no such line.
	BreakpointBelow
	BreakpointNever
)

// Mark returns how a breakpoint with options o is drawn; never NoBreakpoint.
func (o BreakpointOptions) Mark() BreakpointMark {
	switch {
	case o.Disabled:
		return DisabledBreakpoint
	case o != BreakpointOptions{}:
		return BreakpointWithOptions
	}
	return PlainBreakpoint
}

// debugBreakpoint returns opts as an engine breakpoint without a location.
func (o BreakpointOptions) debugBreakpoint() debug.Breakpoint {
	return debug.Breakpoint{Disabled: o.Disabled, Condition: o.Condition, IgnoreCount: o.IgnoreCount, LogMessage: o.LogMessage}
}

// BreakpointCheck is the answer to a CheckBreakpointLive call.
type BreakpointCheck struct {
	Seq  uint64 // CheckBreakpointLive call this answers
	Err  string // "" when the draft is valid
	Live bool   // true when evaluated against the stopped target
	// MayCall means that, with no error found, an expression was not evaluated
	// because it may call a function of the program. The draft can be saved.
	MayCall bool
	// Hint warns about a register written in a way GDB does not read as one, ""
	// when there is none or GDB evaluated every expression without an error.
	Hint string
}

// ToggleBreakpoint toggles a breakpoint on 0-based editor line line0 of open
// tab id, stored as a 1-based source line. Removing one drops its options.
// The UI passes the tab its editor holds rather than relying on the active
// tab, which a debugger stop can switch at any moment. While a launched
// session lives, the debugger's breakpoints are updated in the background.
// Negative lines and tabs that are not open are ignored.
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
		c.setBreakpointLocked(id, line1, BreakpointOptions{})
	}
	c.syncBreakpointsLocked()
	c.mu.Unlock()

	c.evalLesson()
	c.notify()
}

// setBreakpointLocked stores opts for line1 of document id.
func (c *Controller) setBreakpointLocked(id string, line1 int, opts BreakpointOptions) {
	set := c.breakpoints[id]
	if set == nil {
		set = make(map[int]BreakpointOptions)
		c.breakpoints[id] = set
	}
	set[line1] = opts
}

// syncBreakpointsLocked sends the breakpoint set, which has changed, to a live
// debug session and to the state file of the folder.
// debugBuild is set exactly while a launched session lives, including the
// DebugStarting stretch before its first event.
func (c *Controller) syncBreakpointsLocked() {
	c.saveBreakpointsSoonLocked()
	if !c.closed && c.debugBuild != nil {
		gen := c.debugGen
		c.bpWant++ // before a resume can look, so it waits for this set
		c.wg.Go(func() { c.syncBreakpoints(gen) })
	}
}

// BreakpointAt returns the options of the breakpoint on 0-based line line0 of
// document id, and whether there is one.
func (c *Controller) BreakpointAt(id string, line0 int) (BreakpointOptions, bool) {
	if line0 < 0 {
		return BreakpointOptions{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	opts, ok := c.breakpoints[id][line0+1]
	return opts, ok
}

// validate says why the options are not usable, or returns nil. The condition and
// the log expressions run at every hit, and in CheckBreakpointLive while they are
// typed, so they must not assign (see forbiddenIn). They may call functions, which
// the live check leaves out.
func (o BreakpointOptions) validate() error {
	if err := debug.ValidateBreakpoint(o.debugBreakpoint()); err != nil {
		return err
	}
	if why := forbiddenIn(o.Condition); why != "" {
		return errors.New("the condition " + why)
	}
	_, args, _ := debug.CompileLogMessage(o.LogMessage) // checked above
	for _, arg := range args {
		if why := forbiddenIn(arg); why != "" {
			return errors.New("the log message " + why)
		}
	}
	return nil
}

// SetBreakpointOptions stores opts on 0-based line line0 of open tab id,
// creating the breakpoint when the line has none. Invalid options (see
// validate) change nothing and return the reason.
func (c *Controller) SetBreakpointOptions(id string, line0 int, opts BreakpointOptions) error {
	if line0 < 0 {
		return errors.New("no such line")
	}
	if err := opts.validate(); err != nil {
		return err
	}
	c.mu.Lock()
	if _, open := c.ws.DocumentByID(id); !open {
		c.mu.Unlock()
		return errors.New("document is not open")
	}
	c.setBreakpointLocked(id, line0+1, opts)
	c.syncBreakpointsLocked()
	c.mu.Unlock()

	c.evalLesson()
	c.notify()
	return nil
}

// ToggleBreakpointEnabled flips Disabled on the breakpoint at 0-based line
// line0 of document id and keeps its other options. A line without a
// breakpoint is left alone.
func (c *Controller) ToggleBreakpointEnabled(id string, line0 int) {
	if line0 < 0 {
		return
	}
	c.mu.Lock()
	opts, ok := c.breakpoints[id][line0+1]
	if !ok {
		c.mu.Unlock()
		return
	}
	opts.Disabled = !opts.Disabled
	c.breakpoints[id][line0+1] = opts
	c.syncBreakpointsLocked()
	c.mu.Unlock()

	c.evalLesson()
	c.notify()
}

// CheckBreakpointLive validates draft options and returns a sequence number
// that the next BreakpointCheck in the snapshot carries. The static check runs
// at once. While the program is stopped, the condition and every log
// expression are also evaluated by the debugger in the background, so a typo
// shows before the breakpoint is saved; functions of the program are not called
// for that (see BreakpointCheck.MayCall). A newer call supersedes an older one.
func (c *Controller) CheckBreakpointLive(opts BreakpointOptions) uint64 {
	c.mu.Lock()
	c.breakCheckSeq++
	seq := c.breakCheckSeq
	c.breakCheck = BreakpointCheck{Seq: seq}
	err := opts.validate()
	if err != nil {
		c.breakCheck.Err = err.Error()
	}
	dbg, gen := c.dbg, c.debugGen
	if err == nil {
		var exprs []string
		if opts.Condition != "" {
			exprs = append(exprs, opts.Condition)
		}
		if opts.LogMessage != "" {
			_, args, _ := debug.CompileLogMessage(opts.LogMessage)
			exprs = append(exprs, args...)
		}
		hint := ""
		for _, e := range exprs {
			if hint = registerHint(e); hint != "" {
				break
			}
		}
		if !c.closed && dbg != nil && c.debugState == DebugStopped {
			c.wg.Go(func() { c.finishLiveCheck(dbg, gen, seq, exprs, hint) })
		} else {
			c.breakCheck.Hint = hint
		}
	}
	c.mu.Unlock()

	c.notify()
	return seq
}

// finishLiveCheck evaluates exprs against the stopped target and publishes the
// first failure, unless a newer check or session replaced this one. hint is kept
// unless the target proves it wrong.
func (c *Controller) finishLiveCheck(dbg debug.Engine, gen, seq uint64, exprs []string, hint string) {
	check := BreakpointCheck{Seq: seq, Live: true}
	for _, e := range exprs {
		err := dbg.CheckExpr(e)
		if errors.Is(err, debug.ErrMayCall) {
			check.MayCall = true
		} else if err != nil {
			check.Err = err.Error()
			break
		}
	}
	if check.Err != "" || check.MayCall {
		check.Hint = hint
	}
	c.mu.Lock()
	if c.closed || c.debugGen != gen || c.breakCheckSeq != seq {
		c.mu.Unlock()
		return
	}
	c.breakCheck = check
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
	c.mirrorBinaryBreakpointLocked(addr)
	gen := c.debugGen
	c.addrWant++ // as in syncBreakpointsLocked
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
	c.sendAddressBreakpoints(gen, addr, wasSet)
}

// sendAddressBreakpoints is syncAddressBreakpoints for a caller that holds
// bpSyncMu. An addr of 0 with wasSet false resends the set and rolls back
// nothing of its own.
func (c *Controller) sendAddressBreakpoints(gen, addr uint64, wasSet bool) {
	c.mu.Lock()
	if c.closed || c.debugGen != gen || c.dbg == nil || c.addrSent == c.addrWant {
		c.mu.Unlock()
		return
	}
	want := c.addrWant
	dbg := c.dbg
	addrs := slices.Sorted(maps.Keys(c.addrBPs))
	c.mu.Unlock()

	err := dbg.SetAddressBreakpoints(addrs)
	// A refusal while the program runs leaves the toggle pending.
	if c.isDebugGenStale(gen) || err != nil && refusedWhileRunning(err) {
		return
	}
	var failed []uint64
	if err != nil && !errors.Is(err, debug.ErrNotActive) {
		failed = parseFailedAddrBPs(err)
	}
	c.mu.Lock()
	if c.debugGen == gen {
		c.addrSent = want
	}
	if err == nil || errors.Is(err, debug.ErrNotActive) {
		c.mu.Unlock()
		return
	}
	if !c.closed && c.debugGen == gen {
		if len(failed) > 0 {
			for _, fa := range failed {
				if slices.Contains(addrs, fa) {
					delete(c.addrBPs, fa)
				} else {
					c.addrBPs[fa] = struct{}{}
				}
				c.mirrorBinaryBreakpointLocked(fa)
			}
		} else {
			_, currentlySet := c.addrBPs[addr]
			if currentlySet == !wasSet {
				if wasSet {
					c.addrBPs[addr] = struct{}{}
				} else {
					delete(c.addrBPs, addr)
				}
				c.mirrorBinaryBreakpointLocked(addr)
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
		docID, mapped := docForFile(line.File, c.debugBuiltID, c.debugBuiltPath, c.debugRoot, c.sessionMoves)
		if mapped {
			_, mapped = c.ws.DocumentByID(docID)
		}
		line0 := c.editorLineLocked(docID, line.Line) - 1
		c.mu.Unlock()
		if mapped && line0 >= 0 {
			c.ToggleBreakpoint(docID, line0)
			return
		}
	}
	c.ToggleAddressBreakpoint(line.Address)
}

// disasmBreakpointsLocked reconciles the last stop snapshot's resolved
// breakpoint addresses with live source and address breakpoint toggles so the
// Disassembly panel updates immediately while paused. A disabled breakpoint, which
// the debugger does not know, is at the first address of its line. shown is the
// listing on display when it is not the live one, but that of an earlier stop.
func (c *Controller) disasmBreakpointsLocked(shown []debug.DisasmLine) map[uint64]BreakpointMark {
	if c.debugState == DebugIdle {
		return nil
	}
	type srcLoc struct {
		docID string
		line  int
	}
	addrToLoc := make(map[uint64]srcLoc)
	firstAddrForLoc := make(map[srcLoc]uint64)
	for _, lines := range [...][]debug.DisasmLine{shown, c.debugSnap.Disasm} {
		for _, dl := range lines {
			if dl.Address == 0 || dl.File == "" || dl.Line <= 0 {
				continue
			}
			if docID, ok := docForFile(dl.File, c.debugBuiltID, c.debugBuiltPath, c.debugRoot, c.sessionMoves); ok {
				loc := srcLoc{docID: docID, line: c.editorLineLocked(docID, dl.Line)}
				addrToLoc[dl.Address] = loc
				if _, exists := firstAddrForLoc[loc]; !exists {
					firstAddrForLoc[loc] = dl.Address
				}
			}
		}
	}

	marks := make(map[uint64]BreakpointMark, len(c.debugSnap.BreakpointAddrs)+len(c.addrBPs))
	seenLoc := make(map[srcLoc]struct{})
	for _, addr := range c.debugSnap.BreakpointAddrs {
		if addr == 0 {
			continue
		}
		if loc, ok := addrToLoc[addr]; ok {
			if opts, set := c.breakpoints[loc.docID][loc.line]; set && !opts.Disabled {
				marks[addr] = opts.Mark()
				seenLoc[loc] = struct{}{}
			}
			continue
		}
		if _, wasAddrBP := c.stopAddrBPs[addr]; wasAddrBP {
			continue
		}
		marks[addr] = PlainBreakpoint
	}
	for addr := range c.addrBPs {
		if addr != 0 {
			if marks[addr] == NoBreakpoint {
				marks[addr] = PlainBreakpoint
			}
			if loc, ok := addrToLoc[addr]; ok {
				seenLoc[loc] = struct{}{}
			}
		}
	}
	for loc, firstAddr := range firstAddrForLoc {
		opts, set := c.breakpoints[loc.docID][loc.line]
		if _, already := seenLoc[loc]; !set || already && !opts.Disabled || marks[firstAddr] != NoBreakpoint {
			continue
		}
		marks[firstAddr] = opts.Mark()
	}
	for addr, loc := range addrToLoc {
		if _, set := c.breakpoints[loc.docID][loc.line]; set && marks[addr] == NoBreakpoint {
			marks[addr] = BreakpointElsewhere
		}
	}
	if len(marks) == 0 {
		return nil
	}
	return marks
}

// enabledAddrs returns the sorted addresses where the program stops.
func enabledAddrs(marks map[uint64]BreakpointMark) []uint64 {
	var addrs []uint64
	for addr, mark := range marks {
		if mark != DisabledBreakpoint && mark != BreakpointElsewhere {
			addrs = append(addrs, addr)
		}
	}
	slices.Sort(addrs)
	return addrs
}

// syncBreakpoints sends the current breakpoint set to the debug session gen.
// bpSyncMu makes the last caller read the newest set, so racing toggles
// cannot leave GDB with an older one.
func (c *Controller) syncBreakpoints(gen uint64) {
	c.bpSyncMu.Lock()
	defer c.bpSyncMu.Unlock()
	c.sendBreakpoints(gen)
}

// sendBreakpoints is syncBreakpoints for a caller that holds bpSyncMu.
func (c *Controller) sendBreakpoints(gen uint64) {
	c.mu.Lock()
	if c.closed || c.debugGen != gen || c.debugBuild == nil || c.bpSent == c.bpWant {
		c.mu.Unlock()
		return
	}
	want := c.bpWant
	dbg := c.dbg
	bps := c.sourceBreakpointsLocked(c.debugBuiltID, c.debugBuiltPath, c.debugRoot)
	user := len(bps)
	for _, bp := range c.debugAnn.breakpoints {
		if !slices.Contains(bps[:user], bp) {
			bps = append(bps, bp)
		}
	}
	c.mu.Unlock()

	err := dbg.SetBreakpoints(bps)
	if c.isDebugGenStale(gen) {
		return
	}
	var lines []string
	refused := false
	// ErrNotActive: the program exited meanwhile, which does not change gen.
	if err != nil && !errors.Is(err, debug.ErrNotActive) {
		lines, refused = c.dropRefusedAnnotations(gen, err, bps[:user], bps[user:])
	}
	c.mu.Lock()
	if c.debugGen == gen && !refused {
		c.bpSent = want
	}
	c.mu.Unlock()
	if len(lines) > 0 {
		c.AppendLog(lines...)
	}
}

// dropDeletedBreakpoints removes the breakpoints that a console command deleted
// in session gen from the editor. One that was changed since is kept, as the
// debugger is about to get it. The text of a comment annotation and the rows of
// a trace stay: those are only off for the rest of the session.
func (c *Controller) dropDeletedBreakpoints(gen uint64, bps []debug.Breakpoint, addrs []uint64) {
	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		return
	}
	removed := 0
	for id, set := range c.breakpoints {
		file, ok := launchFile(id, c.debugBuiltID, c.debugBuiltPath, c.debugRoot, c.sessionMoves)
		if !ok {
			continue
		}
		for line, opts := range set {
			bp := opts.debugBreakpoint()
			bp.File, bp.Line = file, c.builtLineLocked(id, line)
			if slices.Contains(bps, bp) {
				delete(set, line)
				removed++
			}
		}
		if len(set) == 0 {
			delete(c.breakpoints, id)
		}
	}
	for _, addr := range addrs {
		if _, set := c.addrBPs[addr]; set {
			delete(c.addrBPs, addr)
			c.mirrorBinaryBreakpointLocked(addr)
			removed++
		}
	}
	c.debugAnn.breakpoints = slices.DeleteFunc(c.debugAnn.breakpoints, func(bp debug.Breakpoint) bool { return slices.Contains(bps, bp) })
	for _, bp := range bps {
		delete(c.debugAnn.asserts, bp)
		if bp.TraceID != 0 && bp.TraceID == c.trace.ID && c.trace.Err == "" && !c.trace.Full {
			c.trace.Err = "the trace is off: it was deleted in the GDB console"
		}
	}
	// A set sent before this event arrived may have brought them back.
	c.syncBreakpointsLocked()
	c.addrWant++
	c.wg.Go(func() { c.syncAddressBreakpoints(gen, 0, false) })
	c.mu.Unlock()

	if removed > 0 {
		c.AppendLog(fmt.Sprintf("[debug] breakpoints removed from the editor: %d", removed))
	}
	c.evalLesson()
	c.notify()
}

// refusedWhileRunning reports GDB refusing a command because the program is
// running, which a replay session does: its connection to rr takes no
// breakpoint or watchpoint change then. A watch on a register or a stack
// expression is refused with the second message.
func refusedWhileRunning(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "target is running") || strings.Contains(msg, "Selected thread is running")
}

// pendingLocked reports whether the session still lacks breakpoints or WATCH
// annotations the controller wants of it, or keeps watchpoints it does not.
func (c *Controller) pendingLocked() bool {
	return c.bpSent != c.bpWant || c.addrSent != c.addrWant || c.debugAnn.watchesDue && len(c.debugAnn.watches) > 0 ||
		len(c.debugAnn.unremoved) > 0
}

// applyPending gives session gen what it still lacks: breakpoints a replay
// or watchpoint removals refused while its program ran, and WATCH annotations
// once it has stopped. It
// runs after the launch, at every stop with something pending, and before every
// resume, so that a resume cannot overtake a retry. Nothing pending is a no-op.
// It reports false when the session was stopped or replaced meanwhile: a resume
// must then not reach the engine, which may already run the next session.
func (c *Controller) applyPending(gen uint64) bool {
	c.bpSyncMu.Lock()
	defer c.bpSyncMu.Unlock()

	c.mu.Lock()
	bps, addrs := c.bpSent != c.bpWant, c.addrSent != c.addrWant
	c.mu.Unlock()
	if bps {
		c.sendBreakpoints(gen)
	}
	if addrs {
		c.sendAddressBreakpoints(gen, 0, false)
	}
	c.retryRemovals(gen) // first: it frees debug registers
	c.installWatches(gen)

	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.closed && c.debugGen == gen
}

// sourceBreakpointsLocked returns the user's breakpoints and the trace for the
// program built from the last debug start's text. The arguments are those of
// launchFile.
func (c *Controller) sourceBreakpointsLocked(builtID, builtPath, root string) []debug.Breakpoint {
	out := launchBreakpoints(c.breakpoints, c.builtLineLocked, builtID, builtPath, root, c.sessionMoves)
	if bp, ok := c.trace.breakpoint(builtID, builtPath, root, c.sessionMoves); ok {
		if bp.Line = c.builtLineLocked(c.trace.Spec.DocID, bp.Line); bp.Line > 0 {
			out = append(out, bp)
		}
	}
	return out
}

// launchBreakpoints turns per-document breakpoints into debugger file:line
// breakpoints. The built document builtID maps to builtPath, the file the
// assembler compiled (a staged temp copy when the tab was dirty). Other
// workspace documents map to their file under root, where an included file
// is read from. Scratch documents other than builtID are not part of the
// program and are skipped. builtLine gives the line that was built, or 0 to skip
// one added since. The result is sorted by File, then Line.
func launchBreakpoints(bps map[string]map[int]BreakpointOptions, builtLine func(id string, line int) int, builtID, builtPath, root string, moves entryMoves) []debug.Breakpoint {
	var out []debug.Breakpoint
	for id, lines := range bps {
		file, ok := launchFile(id, builtID, builtPath, root, moves)
		if !ok {
			continue
		}
		for line, opts := range lines {
			if line = builtLine(id, line); line == 0 {
				continue
			}
			bp := opts.debugBreakpoint()
			bp.File, bp.Line = file, line
			out = append(out, bp)
		}
	}
	slices.SortFunc(out, compareBreakpoints)
	return out
}

// docForFile maps a stop's source file back to a document ID: builtPath is
// builtID, a file inside root is its slash-separated relative path, followed to
// where moves took it. It reports false for any other file, root itself, or an empty file.
func docForFile(file, builtID, builtPath, root string, moves entryMoves) (id string, ok bool) {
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
	return moves.current(filepath.ToSlash(rel)), true
}

func compareBreakpoints(a, b debug.Breakpoint) int {
	return cmp.Or(strings.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line))
}

func isScratchID(id string) bool {
	return strings.HasPrefix(id, "scratch:")
}

// launchFile is the file the debugger knows document id by, or false when id is
// not part of the program; see launchBreakpoints.
func launchFile(id, builtID, builtPath, root string, moves entryMoves) (string, bool) {
	switch {
	case id == builtID && builtPath != "":
		return builtPath, true
	case isScratchID(id) || root == "":
		return "", false
	}
	id, ok := moves.built(id)
	if !ok {
		return "", false
	}
	return filepath.Join(root, filepath.FromSlash(id)), true
}
