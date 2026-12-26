package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// sessionAnnotations is what the built file's WATCH, ASSERT and LOG comments
// became for one debug session.
type sessionAnnotations struct {
	breakpoints []debug.Breakpoint          // one per ASSERT and LOG
	asserts     map[debug.Breakpoint]string // ASSERT breakpoint -> the expression as written
	watches     []debug.WatchpointSpec
	watchLines  []int    // source line of each entry in watches
	watchesDue  bool     // the session has stopped, so watches can be installed
	problems    []string // "[annotation] <file>:<line>: <reason>"
}

// compileAnnotations turns the annotations of src, built as file by assembler,
// into debugger requests. A malformed or invalid annotation, or one that could
// change the program (see forbiddenIn), becomes a problem line.
func compileAnnotations(src, file, assembler string) sessionAnnotations {
	out := sessionAnnotations{asserts: map[debug.Breakpoint]string{}}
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
	return out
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
		dbg, file := c.dbg, c.debugBuiltPath
		spec, line := c.debugAnn.watches[0], c.debugAnn.watchLines[0]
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
		if err != nil {
			c.appendLogLocked(annotationProblem(file, line, err.Error()))
		} else {
			c.watchpoints = list
			c.appendLogLocked(fmt.Sprintf("[watch] added #%d %s (WATCH, line %d)", wp.ID, wp.Wrapped, line))
		}
		c.mu.Unlock()
		c.watchSyncMu.Unlock()
		c.notify()
	}
}

// dropRefusedAnnotations returns the log lines for err, the result of sending
// the user and annotation breakpoints to session gen. A refused annotation is
// removed from the session, so it is reported once instead of being retried on
// every change. On a line that also has a user breakpoint the refusal may be
// that one's, so it is left as an ordinary breakpoint error. A refusal because
// the program is running is neither logged nor dropped; refused reports one, so
// that the caller tries again.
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
		msg, dropped := e.Error(), false
		for _, bp := range ann {
			// The ": " keeps line 4 from matching line 40.
			reason, ok := strings.CutPrefix(msg, fmt.Sprintf("%s:%d: ", bp.File, bp.Line))
			if !ok || slices.ContainsFunc(user, func(u debug.Breakpoint) bool { return u.File == bp.File && u.Line == bp.Line }) {
				continue
			}
			c.debugAnn.breakpoints = slices.DeleteFunc(c.debugAnn.breakpoints, func(b debug.Breakpoint) bool { return b == bp })
			delete(c.debugAnn.asserts, bp)
			out = append(out, annotationProblem(bp.File, bp.Line, strings.ReplaceAll(strings.TrimSpace(reason), "\n", " ")))
			dropped = true
			break
		}
		if !dropped {
			out = append(out, splitPrefixedLines(msg, "[debug] breakpoint ")...)
		}
	}
	return out, refused
}
