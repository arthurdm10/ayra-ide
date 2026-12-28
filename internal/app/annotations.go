package app

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// sessionAnnotations is what the WATCH, ASSERT and LOG comments of the built
// file and the files it includes became for one debug session.
type sessionAnnotations struct {
	breakpoints []debug.Breakpoint          // one per ASSERT and LOG
	asserts     map[debug.Breakpoint]string // ASSERT breakpoint -> the expression as written
	watches     []debug.WatchpointSpec
	watchLines  []int    // source line of each entry in watches
	watchFiles  []string // source file of each entry in watches
	watchesDue  bool     // the session has stopped, so watches can be installed
	// atMain is set for a libc build: the debugger runs it to main, and so
	// prints a LOG on the first stop itself.
	atMain   bool
	problems []string // "[annotation] <file>:<line>: <reason>"
	// unremoved holds the watchpoints a running replay refused to remove.
	unremoved []int
}

// annotatedSource is the text of a source file of the program and the path the
// debugger knows it by.
type annotatedSource struct{ file, text string }

// compileAnnotations turns the annotations of src, built as file by assembler,
// and of the files it includes into debugger requests. A malformed or invalid
// annotation, or one that could change the program (see forbiddenIn), becomes a
// problem line.
func compileAnnotations(src, file, assembler string, included ...annotatedSource) sessionAnnotations {
	out := sessionAnnotations{asserts: map[debug.Breakpoint]string{}}
	out.add(src, file, assembler)
	for _, inc := range included {
		out.add(inc.text, inc.file, assembler)
	}
	return out
}

// includedSources returns the files that src, the text plan was built from,
// includes, by the paths the debugger knows them by, and a problem line for each
// include whose annotations cannot be read. root is the resolved source root.
// Unlike readIncludes it follows absolute paths: the build has read those files,
// and the debugger knows them by those names.
func includedSources(plan buildPlan, src, root string) (out []annotatedSource, skipped []string) {
	assembler := string(plan.Assembler)
	var dirs []string
	if root != "" {
		dirs = slices.Concat(plan.Req.IncludePaths, flagIncludeDirs(plan.Assembler, plan.Req.ExtraAsm, root))
	}
	// An ID is a path, relative to root unless it is absolute.
	onDisk := func(id string) string {
		id = filepath.FromSlash(id)
		if filepath.IsAbs(id) {
			return id
		}
		return filepath.Join(root, id)
	}
	isFile := func(id string) bool {
		if root == "" && !filepath.IsAbs(id) {
			return false
		}
		st, err := os.Stat(onDisk(id))
		return err == nil && st.Mode().IsRegular()
	}
	find := func(target string) string {
		candidates := []string{target}
		if !filepath.IsAbs(target) {
			candidates = lang.SearchPaths(plan.DocID, dirs, target)
			// The build has its bundled files ahead of the folders of the flags:
			// only its own folder, the root and include_paths come first.
			if _, ok := toolchain.BundledInclude(target); ok {
				candidates = candidates[:min(len(candidates), 2+len(plan.Req.IncludePaths))]
			}
		}
		if i := slices.IndexFunc(candidates, isFile); i >= 0 {
			return candidates[i]
		}
		return "" // bundled, or in a conditional block that is not built
	}
	left := maxListingBytes
	read := func(id string) string {
		text, err := readCapped(onDisk(id), left)
		if err != nil {
			why := err.Error()
			if errors.Is(err, os.ErrInvalid) {
				why = fmt.Sprintf("past %d MiB of included text", maxListingBytes>>20)
			}
			skipped = append(skipped, fmt.Sprintf("[annotation] %s: not scanned: %s", path.Base(id), why))
			return ""
		}
		left -= len(text)
		return string(text)
	}
	included := lang.WalkIncludes(plan.DocID, src, assembler, find, read)

	unnamed := func(id, text string) {
		for _, d := range lang.UnnamedDirectives(id, text, assembler) {
			// A binary file holds no comments.
			if !strings.Contains(strings.ToLower(d.Text), "incbin") {
				skipped = append(skipped, fmt.Sprintf("[annotation] %s:%d: included file not scanned, its name cannot be read: %s", path.Base(id), d.Line, d.Text))
			}
		}
	}
	unnamed(plan.DocID, src)
	var seen []os.FileInfo
	for _, inc := range included {
		unnamed(inc.DocID, inc.Text)
		// Two names of one file would set each of its annotations twice.
		if st, err := os.Stat(onDisk(inc.DocID)); err == nil {
			if slices.ContainsFunc(seen, func(s os.FileInfo) bool { return os.SameFile(s, st) }) {
				continue
			}
			seen = append(seen, st)
		}
		file := filepath.FromSlash(inc.DocID)
		if !filepath.IsAbs(file) {
			var ok bool
			if file, ok = launchFile(inc.DocID, "", "", root, nil); !ok {
				continue
			}
		}
		out = append(out, annotatedSource{file: file, text: inc.Text})
	}
	if n := len(skipped) - maxMoveNotes; n > 0 {
		skipped = append(skipped[:maxMoveNotes], fmt.Sprintf("[annotation] %d more includes were not scanned", n))
	}
	return out, skipped
}

// logs returns the breakpoints of the LOGs.
func (out sessionAnnotations) logs() []debug.Breakpoint {
	return slices.DeleteFunc(slices.Clone(out.breakpoints), func(bp debug.Breakpoint) bool { return bp.LogMessage == "" })
}

// add compiles the annotations of src, which the debugger knows as file.
func (out *sessionAnnotations) add(src, file, assembler string) {
	for _, a := range lang.ParseAnnotations(file, src, assembler) {
		if a.Err != "" {
			out.problems = append(out.problems, annotationProblem(file, a.Line, a.Err))
			continue
		}
		bp := debug.Breakpoint{File: file, Line: a.Line}
		switch a.Kind {
		case lang.AnnotationWatch:
			if why := forbiddenIn(a.Text); why != "" {
				out.problems = append(out.problems, annotationProblem(file, a.Line, "WATCH "+why))
				continue
			}
			kind := debug.WatchWrite
			switch a.Access {
			case "r":
				kind = debug.WatchRead
			case "rw":
				kind = debug.WatchAccess
			}
			out.watches = append(out.watches, debug.WatchpointSpec{Expr: a.Text, Width: a.Width, Kind: kind})
			out.watchLines = append(out.watchLines, a.Line)
			out.watchFiles = append(out.watchFiles, file)
			continue
		case lang.AnnotationAssert:
			bp.Condition = "!(" + a.Text + ")"
		case lang.AnnotationLog:
			bp.LogMessage = a.Text
		}
		if err := debug.ValidateBreakpoint(bp); err != nil {
			out.problems = append(out.problems, annotationProblem(file, a.Line, err.Error()))
			continue
		}
		keyword, exprs := "ASSERT", []string{a.Text}
		if a.Kind == lang.AnnotationLog {
			keyword = "LOG"
			// Only the placeholders are evaluated; the message is valid here.
			_, exprs, _ = debug.CompileLogMessage(a.Text)
		}
		if i := slices.IndexFunc(exprs, func(e string) bool { return forbiddenIn(e) != "" }); i >= 0 {
			out.problems = append(out.problems, annotationProblem(file, a.Line, keyword+" "+forbiddenIn(exprs[i])))
			continue
		}
		out.breakpoints = append(out.breakpoints, bp)
		if a.Kind == lang.AnnotationAssert {
			out.asserts[bp] = a.Text
		}
	}
}

// sourceLine names a line of file in a message: the file is left out for the
// built one, builtPath.
func sourceLine(file, builtPath string, line int) string {
	if file == builtPath {
		return fmt.Sprintf("line %d", line)
	}
	return fmt.Sprintf("%s line %d", filepath.Base(file), line)
}

// forbiddenIn says why the GDB expression expr must not be evaluated by an
// annotation, or "" if it may. Annotations run at every hit without the user
// asking, so assignments, ++, --, $_shell (runs a command) and $_siginfo
// (reading it in a replay disables reverse execution) are refused. Quoted
// text is skipped, except that GDB also accepts those names single-quoted.
// Function calls in expr are not detected.
func forbiddenIn(expr string) string {
	name := func(s string) string {
		if s == "$_shell" || s == "$_siginfo" {
			return "must not use " + s
		}
		return ""
	}
	isWord := func(b byte) bool {
		return b == '$' || b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	for i := 0; i < len(expr); i++ {
		rest := expr[i:]
		switch c := expr[i]; {
		case c == '"' || c == '\'':
			end := i + 1
			for end < len(expr) && expr[end] != c {
				if expr[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(expr) {
				return "" // unterminated: GDB rejects it before evaluating
			}
			if why := name(expr[i+1 : end]); c == '\'' && why != "" {
				return why
			}
			i = end
		case isWord(c):
			end := i + 1
			for end < len(expr) && isWord(expr[end]) {
				end++
			}
			if why := name(expr[i:end]); why != "" {
				return why
			}
			i = end - 1
		case strings.HasPrefix(rest, "++") || strings.HasPrefix(rest, "--"):
			return "must not use ++ or --" // one token to GDB even in a--1
		case strings.HasPrefix(rest, "<<=") || strings.HasPrefix(rest, ">>="):
			return "must not assign: use == to compare"
		case strings.HasPrefix(rest, "==") || strings.HasPrefix(rest, "!=") ||
			strings.HasPrefix(rest, "<=") || strings.HasPrefix(rest, ">="):
			i++
		case c == '=':
			return "must not assign: use == to compare"
		}
	}
	return ""
}

func annotationProblem(file string, line int, reason string) string {
	return fmt.Sprintf("[annotation] %s:%d: %s", filepath.Base(file), line, reason)
}

// sharedFailedAsserts returns the failed ASSERTs bound to the address of the
// stop snap, other than the one GDB names: it names one breakpoint per stop.
// first marks the session's first stop: nothing was hit there, so the LOGs
// there are printed if GDB cannot have done it, and the annotations may not be
// sent yet, so they are sent now. It calls the debugger, so the caller holds no
// lock.
func (c *Controller) sharedFailedAsserts(gen uint64, snap debug.Snapshot, first bool) []debug.Breakpoint {
	// A signal on the same instruction, or a repeated snapshot, is no new pass.
	if snap.StopReason == "refresh" || !first && snap.Breakpoint == nil && snap.StopReason != "breakpoint-hit" {
		return nil
	}
	if first {
		c.printFirstLogs(gen, snap.RIP)
		c.mu.Lock()
		dbg, annotated := c.dbg, c.debugGen == gen && len(c.debugAnn.asserts) > 0
		c.mu.Unlock()
		if !annotated || !c.applyPending(gen) {
			return nil
		}
		snap.BreakpointsHere = dbg.BreakpointsAt(snap.RIP)
	}
	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		return nil
	}
	var due []debug.Breakpoint
	for _, bp := range snap.BreakpointsHere {
		if _, ok := c.debugAnn.asserts[bp]; ok && (snap.Breakpoint == nil || bp != *snap.Breakpoint) {
			due = append(due, bp)
		}
	}
	dbg := c.dbg
	c.mu.Unlock()
	slices.SortFunc(due, compareBreakpoints)

	return slices.DeleteFunc(due, func(bp debug.Breakpoint) bool {
		// The condition is the negated expression: nonzero means failed.
		v, err := dbg.EvalAddress(bp.Condition)
		if err != nil && !errors.Is(err, debug.ErrNotActive) && !c.isDebugGenStale(gen) {
			c.AppendLog(annotationProblem(bp.File, bp.Line, "ASSERT could not be checked: "+err.Error()))
		}
		return err != nil || v == 0
	})
}

// printFirstLogs prints the LOGs of session gen on the instruction at rip,
// where it starts. GDB prints nothing there: a program it has started, or
// attached to in a replay, has not run into any breakpoint. The LOGs were
// inserted with the launch, so the debugger knows their addresses.
func (c *Controller) printFirstLogs(gen uint64, rip uint64) {
	c.mu.Lock()
	dbg, logs := c.dbg, c.debugAnn.logs()
	skip := c.closed || c.debugGen != gen || c.debugAnn.atMain || len(logs) == 0
	c.mu.Unlock()
	if skip {
		return
	}
	due := slices.DeleteFunc(dbg.BreakpointsAt(rip), func(bp debug.Breakpoint) bool { return !slices.Contains(logs, bp) })
	slices.SortFunc(due, compareBreakpoints)
	for _, bp := range due {
		text, err := renderLog(dbg, bp.LogMessage)
		switch {
		case err == nil:
			c.AppendLog(gdbLogLines(text)...)
		case !errors.Is(err, debug.ErrNotActive) && !c.isDebugGenStale(gen):
			c.AppendLog(annotationProblem(bp.File, bp.Line, "LOG could not be printed: "+err.Error()))
		}
	}
}

// renderLog evaluates a LOG message at the current stop and formats it as GDB's
// dprintf does.
func renderLog(dbg debug.Engine, msg string) (string, error) {
	format, args, err := debug.CompileLogMessage(msg)
	if err != nil {
		return "", err
	}
	format = strings.TrimSuffix(format, "\n")
	var b strings.Builder
	for i := 0; i < len(format); i++ {
		switch rest := format[i:]; {
		case strings.HasPrefix(rest, "%%") || strings.HasPrefix(rest, `\\`):
			b.WriteByte(format[i])
			i++
		case format[i] == '%':
			v, err := dbg.EvalAddress(args[0])
			if err != nil {
				return "", err
			}
			args = args[1:]
			switch {
			case strings.HasPrefix(rest, "%ld"):
				b.WriteString(strconv.FormatInt(int64(v), 10))
				i += len("%ld") - 1
			case strings.HasPrefix(rest, "%s"):
				s, err := cString(dbg, v)
				if err != nil {
					return "", err
				}
				b.WriteString(s)
				i += len("%s") - 1
			default: // %#lx, which writes 0 without a prefix
				if v != 0 {
					b.WriteString("0x")
				}
				b.WriteString(strconv.FormatUint(v, 16))
				i += len("%#lx") - 1
			}
		default:
			b.WriteByte(format[i])
		}
	}
	return b.String(), nil
}

// cString reads the C string at addr, cut after 4096 bytes.
func cString(dbg debug.Engine, addr uint64) (string, error) {
	if addr == 0 {
		return "(null)", nil
	}
	const chunk, limit = 64, 4096
	var out []byte
	for len(out) < limit {
		mem, err := dbg.ReadMemoryRange(addr+uint64(len(out)), chunk)
		if err != nil {
			return "", err
		}
		for i, b := range mem.Data {
			if !mem.Valid[i] {
				return "", fmt.Errorf("cannot read memory at 0x%x", addr+uint64(len(out)))
			}
			if b == 0 {
				return string(out), nil
			}
			out = append(out, b)
		}
		if len(mem.Data) == 0 {
			return "", fmt.Errorf("cannot read memory at 0x%x", addr+uint64(len(out)))
		}
	}
	return string(out), nil
}

// removeWatchpoint removes watchpoint id from session gen. A running replay
// refuses, yet GDB drops it, so it is removed again at the next stop.
func (c *Controller) removeWatchpoint(dbg debug.Engine, gen uint64, id int) error {
	err := dbg.RemoveWatchpoint(id)
	if err == nil || !refusedWhileRunning(err) {
		return err
	}
	c.mu.Lock()
	stopped := false
	if !c.closed && c.debugGen == gen {
		c.debugAnn.unremoved = append(c.debugAnn.unremoved, id)
		stopped = c.debugState == DebugStopped // the stop beat the refusal
	}
	c.mu.Unlock()
	if stopped {
		c.applyPending(gen)
	}
	return err
}

// retryRemovals removes the watchpoints a running replay refused to remove.
// The caller holds bpSyncMu.
func (c *Controller) retryRemovals(gen uint64) {
	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		return
	}
	dbg, ids := c.dbg, slices.Clone(c.debugAnn.unremoved)
	c.mu.Unlock()

	for _, id := range ids {
		// Removed meanwhile by another request: nothing left to do.
		listed := slices.ContainsFunc(dbg.Watchpoints(), func(w debug.Watchpoint) bool { return w.ID == id })
		var err error
		if listed {
			if err = dbg.RemoveWatchpoint(id); err != nil && refusedWhileRunning(err) {
				return
			}
		}
		c.mu.Lock()
		if c.closed || c.debugGen != gen {
			c.mu.Unlock()
			return
		}
		c.debugAnn.unremoved = slices.DeleteFunc(c.debugAnn.unremoved, func(n int) bool { return n == id })
		c.mu.Unlock()
		switch {
		case err != nil:
			c.AppendLog("[watch] " + err.Error())
		case listed:
			c.syncWatchpoints(dbg, gen)
			c.AppendLog(fmt.Sprintf("[watch] removed #%d", id))
			c.notify()
		}
	}
}

// installWatches adds the WATCH annotations still to be installed, in source
// order. Each leaves the list once it is installed or permanently refused, so
// one a running replay refused stays for the next attempt. It does nothing
// before the first stop or once the session ended or was replaced. The caller
// holds bpSyncMu, which keeps two attempts from installing one twice.
func (c *Controller) installWatches(gen uint64) {
	// An exit keeps the generation, so the state is checked too.
	live := func() bool {
		return !c.closed && c.debugGen == gen && c.debugState != DebugIdle &&
			c.debugAnn.watchesDue && len(c.debugAnn.watches) > 0
	}
	for {
		c.mu.Lock()
		if !live() {
			c.mu.Unlock()
			return
		}
		dbg, builtPath := c.dbg, c.debugBuiltPath
		spec, line, file := c.debugAnn.watches[0], c.debugAnn.watchLines[0], c.debugAnn.watchFiles[0]
		c.mu.Unlock()

		wp, err := dbg.AddWatchpoint(spec)
		if err != nil && (errors.Is(err, debug.ErrNotActive) || refusedWhileRunning(err)) {
			return
		}
		// The list is read and stored under watchSyncMu, as in syncWatchpoints.
		c.watchSyncMu.Lock()
		var list []debug.Watchpoint
		if err == nil {
			list = dbg.Watchpoints()
		}
		c.mu.Lock()
		if !live() {
			c.mu.Unlock()
			c.watchSyncMu.Unlock()
			return
		}
		c.debugAnn.watches, c.debugAnn.watchLines = c.debugAnn.watches[1:], c.debugAnn.watchLines[1:]
		c.debugAnn.watchFiles = c.debugAnn.watchFiles[1:]
		if err != nil {
			c.appendLogLocked(annotationProblem(file, line, err.Error()))
		} else {
			c.watchpoints = list
			c.appendLogLocked(fmt.Sprintf("[watch] added #%d %s (WATCH, %s)", wp.ID, wp.Wrapped, sourceLine(file, builtPath, line)))
		}
		c.mu.Unlock()
		c.watchSyncMu.Unlock()
		c.notify()
	}
}

// dropRefusedAnnotations returns the log lines for err, the result of sending
// the user's breakpoints and trace (user) and the annotations' (ann) to session
// gen. A refused annotation is removed from the session, so it is reported once
// instead of being retried on every change. A refused trace is turned off. A
// refusal because the program is running is neither logged nor dropped; refused
// reports one, so that the caller tries again.
func (c *Controller) dropRefusedAnnotations(gen uint64, err error, user, ann []debug.Breakpoint) (out []string, refused bool) {
	// The engine joins one error per refused breakpoint; a reason may itself
	// span lines.
	errs := []error{err}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		errs = joined.Unwrap()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.debugGen != gen {
		return nil, false
	}
	for _, e := range errs {
		if refusedWhileRunning(e) {
			refused = true
			continue
		}
		if be, ok := errors.AsType[*debug.BreakpointError](e); ok {
			bp := be.Breakpoint
			if slices.Contains(ann, bp) {
				c.debugAnn.breakpoints = slices.DeleteFunc(c.debugAnn.breakpoints, func(b debug.Breakpoint) bool { return b == bp })
				delete(c.debugAnn.asserts, bp)
				out = append(out, annotationProblem(bp.File, bp.Line, strings.ReplaceAll(strings.TrimSpace(be.Err.Error()), "\n", " ")))
				continue
			}
			// A failed removal is not in user, and says nothing about the trace.
			if bp.TraceID != 0 && bp.TraceID == c.trace.ID && slices.Contains(user, bp) {
				c.trace.Err = "the trace is off: " + be.Err.Error()
			}
		}
		out = append(out, splitPrefixedLines(e.Error(), "[debug] breakpoint ")...)
	}
	return out, refused
}
