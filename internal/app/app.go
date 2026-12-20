// Package app provides the headless IDE coordinator that owns mutex-guarded
// runtime state and orchestrates asynchronous build, execution, and debugging
// workflows.
//
// It intentionally contains zero UI or rendering imports (such as gioui.org or
// gvcode) and signals redraws exclusively through an injected invalidate
// callback so the coordinator remains 100% unit-testable without a display
// server.
package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
)

const (
	maxLogLines            = 400
	defaultBuildTimeout    = 10 * time.Second
	defaultDebugStartDelay = 10 * time.Second

	statusIdle = "idle"
	statusOk   = "ok"
	statusWarn = "warn"
	statusErr  = "err"
)

// StateSnapshot is an immutable, deep-copied view of the coordinator's live
// state intended for race-free consumption by the UI frame loop.
type StateSnapshot struct {
	Config        config.Config
	ConfigVersion uint64
	Assembler     toolchain.Kind
	AssemblerList []toolchain.Kind
	ShowDecimal   bool
	Busy          bool
	Debugging     bool
	DebugAvail    bool
	StatusKind    string // "idle", "ok", "warn", "err"
	StatusText    string
	BinarySize    int64
	ActiveLine    int
	Breakpoints   []int // sorted 1-based line numbers
	Logs          []string
	Debug         debug.Snapshot
}

// Controller coordinates headless IDE runtime state, configuration updates,
// breakpoint management, and asynchronous build/run/debug goroutines.
//
// All public methods are safe for concurrent use. Call Close during shutdown
// to stop active debug sessions, wait for in-flight workers, and delete any
// remaining temporary build directories.
type Controller struct {
	cfgPath    string
	themesDir  string
	invalidate func()
	backends   map[toolchain.Kind]toolchain.Backend
	dbg        debug.Engine
	debugAvail bool

	baseCtx context.Context
	cancel  context.CancelFunc

	// saveMu serializes disk writes from UpdateConfig so out-of-order saves
	// cannot clobber newer configuration changes without blocking Snapshot.
	saveMu sync.Mutex

	mu            sync.Mutex
	closed        bool
	cfg           config.Config
	cfgVersion    uint64
	assemblerList []toolchain.Kind
	assemblerIdx  int
	showDecimal   bool
	busy          bool
	debugging     bool
	statusKind    string
	statusText    string
	binarySize    int64
	activeLine    int
	breakpoints   map[int]struct{}
	logs          []string
	debugGen      uint64
	debugSnap     debug.Snapshot
	debugBuild    *toolchain.BuildResult

	wg sync.WaitGroup
}

// NewController constructs a Controller from the initial user configuration,
// persistence paths, registered toolchain backends, optional debugger engine,
// and UI invalidation callback.
//
// Unavailable or nil backends are ignored when building the active assembler
// list; if no backend is available, the normalized default assembler kind is
// kept as a fallback entry so status displays remain well-defined. A nil
// invalidate callback is treated as a no-op.
func NewController(
	cfg config.Config,
	cfgPath, themesDir string,
	backends []toolchain.Backend,
	dbg debug.Engine,
	invalidate func(),
) *Controller {
	normCfg := config.Normalize(cfg)

	backendMap := make(map[toolchain.Kind]toolchain.Backend, len(backends))
	var asmList []toolchain.Kind
	for _, b := range backends {
		if b == nil || !b.Available() {
			continue
		}
		k := b.Kind()
		if _, exists := backendMap[k]; exists {
			continue
		}
		backendMap[k] = b
		asmList = append(asmList, k)
	}
	if len(asmList) == 0 {
		asmList = []toolchain.Kind{toolchain.Kind(normCfg.Toolchain.DefaultAssembler)}
	}

	asmIdx := slices.Index(asmList, toolchain.Kind(normCfg.Toolchain.DefaultAssembler))
	if asmIdx < 0 {
		asmIdx = 0
	}

	debugAvail := dbg != nil && dbg.Available()
	baseCtx, cancel := context.WithCancel(context.Background())

	c := &Controller{
		cfgPath:       cfgPath,
		themesDir:     themesDir,
		invalidate:    invalidate,
		backends:      backendMap,
		dbg:           dbg,
		debugAvail:    debugAvail,
		baseCtx:       baseCtx,
		cancel:        cancel,
		cfg:           normCfg,
		assemblerList: asmList,
		assemblerIdx:  asmIdx,
		statusKind:    statusIdle,
		statusText:    "Ready",
		breakpoints:   make(map[int]struct{}),
		logs: []string{
			"ASM-IDE — Linux x86-64",
			fmt.Sprintf("Detected assemblers: %v | Debugger available: %v", asmList, debugAvail),
		},
	}
	return c
}

// ThemesDir returns the directory path used for loading custom JSON themes.
func (c *Controller) ThemesDir() string {
	return c.themesDir
}

// Snapshot returns a deep-copied snapshot of all runtime state so callers can
// render UI frames without holding locks or racing with background workers.
func (c *Controller) Snapshot() StateSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	return StateSnapshot{
		Config:        c.cfg.Clone(),
		ConfigVersion: c.cfgVersion,
		Assembler:     c.currentAssemblerLocked(),
		AssemblerList: slices.Clone(c.assemblerList),
		ShowDecimal:   c.showDecimal,
		Busy:          c.busy,
		Debugging:     c.debugging,
		DebugAvail:    c.debugAvail,
		StatusKind:    c.statusKind,
		StatusText:    c.statusText,
		BinarySize:    c.binarySize,
		ActiveLine:    c.activeLine,
		Breakpoints:   slices.Sorted(maps.Keys(c.breakpoints)),
		Logs:          slices.Clone(c.logs),
		Debug:         cloneDebugSnapshot(c.debugSnap),
	}
}

// UpdateConfig applies fn to a copy of the active configuration, normalizes
// the result, increments ConfigVersion, persists it atomically to cfgPath when
// configured, and signals a UI redraw. Save errors are logged without panicking.
//
// fn executes while holding the Controller's internal state lock and must not
// call back into Controller methods. Calls made after Close are ignored.
func (c *Controller) UpdateConfig(fn func(*config.Config)) {
	if fn == nil {
		return
	}

	c.saveMu.Lock()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.saveMu.Unlock()
		return
	}
	next := c.cfg.Clone()
	fn(&next)
	next = config.Normalize(next)
	c.cfg = next
	c.cfgVersion++
	cfgPath := c.cfgPath
	c.mu.Unlock()

	var saveErr error
	if cfgPath != "" {
		saveErr = config.Save(cfgPath, next)
	}
	c.saveMu.Unlock()

	if saveErr != nil {
		c.AppendLog(fmt.Sprintf("[config] failed to save settings: %v", saveErr))
	}
	c.notify()
}

// AppendLog appends one or more lines to the console log buffer, capping the
// retained history at 400 lines, and triggers a redraw.
func (c *Controller) AppendLog(lines ...string) {
	if len(lines) == 0 {
		return
	}

	c.mu.Lock()
	c.logs = append(c.logs, lines...)
	if len(c.logs) > maxLogLines {
		keep := c.logs[len(c.logs)-maxLogLines:]
		trimmed := make([]string, maxLogLines)
		copy(trimmed, keep)
		c.logs = trimmed
	}
	c.mu.Unlock()

	c.notify()
}

// ClearLogs empties the console log buffer and triggers a redraw.
func (c *Controller) ClearLogs() {
	c.mu.Lock()
	c.logs = nil
	c.mu.Unlock()

	c.notify()
}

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

// CycleAssembler advances to the next available assembler backend, stopping
// any active debug session first. It returns the newly active assembler kind
// and true if the assembler changed, or the current kind and false when fewer
// than two assemblers are available or a background task is busy.
func (c *Controller) CycleAssembler() (toolchain.Kind, bool) {
	c.mu.Lock()
	if c.closed || c.busy || len(c.assemblerList) <= 1 {
		cur := c.currentAssemblerLocked()
		c.mu.Unlock()
		return cur, false
	}
	wasDebugging := c.debugging
	dbg := c.dbg
	br := c.debugBuild
	c.debugGen++
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.debugBuild = nil
	c.assemblerIdx = (c.assemblerIdx + 1) % len(c.assemblerList)
	next := c.assemblerList[c.assemblerIdx]
	c.mu.Unlock()

	if wasDebugging && dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}

	c.AppendLog(fmt.Sprintf("Switched assembler to %s", strings.ToUpper(string(next))))
	return next, true
}

// RunBuildAndExec asynchronously assembles, links, and executes src using the
// active assembler backend. Any active debug session is stopped first, and the
// temporary BuildResult directory is always cleaned up when execution finishes.
// Calls made while another background operation is in progress or after Close
// are ignored.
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

		br, err := backend.Build(buildCtx, toolchain.BuildRequest{Source: src})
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

		rr, err := toolchain.Run(baseCtx, br.BinaryPath, runTimeout)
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

// StartDebug asynchronously builds src and launches the configured debugger
// engine with the current breakpoint set. The compiled BuildResult directory
// is retained while debugging and cleaned up when the target exits, on a
// subsequent build/debug start, on StopDebug, or on Close.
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

		br, err := backend.Build(buildCtx, toolchain.BuildRequest{Source: src})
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

		snap, err := dbg.Start(startCtx, debug.LaunchSpec{
			BinaryPath:  br.BinaryPath,
			SourcePath:  br.SourcePath,
			Breakpoints: bps,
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

// Close cancels in-flight background operations, stops the debugger engine,
// waits for all worker goroutines and in-flight config saves to finish, and
// cleans up any remaining temporary build directory. Close is idempotent.
func (c *Controller) Close() {
	c.mu.Lock()
	wasClosed := c.closed
	c.closed = true
	c.debugGen++
	dbg := c.dbg
	wasActive := c.debugging || c.busy
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.mu.Unlock()

	// Drain any in-flight UpdateConfig disk save before returning.
	c.saveMu.Lock()
	c.saveMu.Unlock()

	if !wasClosed {
		c.cancel()
	}
	if dbg != nil && (wasActive || !wasClosed) {
		dbg.Stop()
	}

	c.wg.Wait()

	c.mu.Lock()
	br := c.debugBuild
	c.debugBuild = nil
	c.mu.Unlock()

	if br != nil {
		_ = br.Cleanup()
	}
}

func (c *Controller) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Controller) isDebugGenStale(gen uint64, requireDebugging bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.debugGen != gen {
		return true
	}
	return requireDebugging && !c.debugging
}

func (c *Controller) currentAssemblerLocked() toolchain.Kind {
	if len(c.assemblerList) == 0 {
		return toolchain.KindGAS
	}
	return c.assemblerList[c.assemblerIdx]
}

func (c *Controller) finishBusy() {
	c.mu.Lock()
	c.busy = false
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) setStatus(kind, msg string) {
	c.mu.Lock()
	c.statusKind = kind
	c.statusText = msg
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) notify() {
	if c.invalidate != nil {
		c.invalidate()
	}
}

func cloneDebugSnapshot(in debug.Snapshot) debug.Snapshot {
	out := in
	out.Registers = slices.Clone(in.Registers)
	out.Flags = slices.Clone(in.Flags)
	out.Stack = slices.Clone(in.Stack)
	return out
}

func splitPrefixedLines(text, prefix string) []string {
	trimmed := strings.TrimRight(text, "\n")
	if trimmed == "" {
		return nil
	}
	var out []string
	for ln := range strings.SplitSeq(trimmed, "\n") {
		out = append(out, prefix+ln)
	}
	return out
}
