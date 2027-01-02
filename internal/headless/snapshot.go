package headless

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

const defaultSnapshotTimeout = 10 * time.Second

// SnapshotOptions describes one headless debug run.
type SnapshotOptions struct {
	Path      string        // assembly source file
	Assembler string        // "gas", "nasm", "clang", or "" for the project's choice, else by extension
	Breaks    []int         // 1-based lines in Path
	Steps     int           // single steps after the stop
	UntilExit bool          // run to the entry of exit/exit_group
	Stdin     []byte        // program input
	MemExpr   string        // "" = no memory section
	MemLen    int           // 0 = 128
	Format    string        // "json" (default) or "text"
	Timeout   time.Duration // whole run; 0 = 10s
}

func (o SnapshotOptions) check(deps Deps) error {
	if o.Format != "" && o.Format != "json" && o.Format != "text" {
		return fmt.Errorf("format must be json or text, not %q", o.Format)
	}
	if kind := kindFor(o.Path, o.Assembler); !deps.has(kind) {
		return fmt.Errorf("assembler %q is not available", kind)
	}
	if deps.Engine == nil || !deps.Engine.Available() {
		return errors.New("debugger is not available")
	}
	if err := checkMemLen(o.MemLen); err != nil {
		return err
	}
	if slices.ContainsFunc(o.Breaks, func(l int) bool { return l < 1 }) {
		return errors.New("breakpoint lines start at 1")
	}
	if o.Steps < 0 {
		return errors.New("steps must not be negative")
	}
	if o.UntilExit && len(o.Breaks) > 0 {
		return errors.New("until-exit and break cannot be combined")
	}
	return nil
}

// RunSnapshot builds Path, runs it under the debugger as opts describe, writes
// one snapshot to stdout, and returns the process exit code.
func RunSnapshot(ctx context.Context, opts SnapshotOptions, deps Deps, stdout, stderr io.Writer) int {
	path, err := sourceFile(opts.Path)
	if err != nil {
		return usage(stderr, "%v", err)
	}
	project := projectOf(path)
	if project.Machine != "" {
		return usage(stderr, "%s", app.MachineRefusal("--headless", project.Machine))
	}
	if opts.Assembler == "" {
		opts.Assembler = project.Assembler
	}
	if err := opts.check(deps); err != nil {
		return usage(stderr, "%v", err)
	}
	opts.Path = path

	snap, runErr := capture(ctx, opts, deps)
	if opts.Format == "text" {
		_, err = io.WriteString(stdout, app.FormatHeadlessText(snap))
	} else {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		err = enc.Encode(app.NewHeadlessSnapshot(snap))
	}
	switch {
	case err != nil:
		return usage(stderr, "write snapshot: %v", err)
	case runErr != nil:
		_, _ = fmt.Fprintf(stderr, "ayra-ide: %v\n", runErr)
		return exitFailed
	case snap.Debug.Crash != nil:
		_, _ = fmt.Fprintf(stderr, "ayra-ide: program crashed: %s\n", snap.Debug.Crash.Signal)
		return exitFailed
	}
	return exitOK
}

// projectOf returns the settings in the .ayra.json beside path. A file that
// cannot be read has none; opening the folder logs why.
func projectOf(path string) workspace.ProjectConfig {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	project, _, _ := workspace.LoadProjectConfig(filepath.Dir(path))
	return project
}

// capture is RunSnapshot without the printing, for the grader. On error the
// snapshot is the state at the moment of failure.
func capture(ctx context.Context, opts SnapshotOptions, deps Deps) (app.StateSnapshot, error) {
	ctx, cancel := withDefault(ctx, opts.Timeout, defaultSnapshotTimeout)
	defer cancel()

	stdin, err := stdinFile(opts.Stdin)
	if err != nil {
		return app.StateSnapshot{}, fmt.Errorf("program input: %w", err)
	}
	defer func() { _ = os.Remove(stdin) }()

	s := newSession(deps)
	defer s.ctrl.Close()
	s.ctrl.SetDebugStdin(stdin)

	snap, err := s.drive(ctx, opts)
	if strings.TrimSpace(opts.MemExpr) == "" {
		snap.MemoryRegion, snap.MemoryError = debug.MemoryRegion{}, ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = errors.New("timed out")
	}
	return snap, err
}

// stdinFile writes data to a temporary file for the debugger to redirect stdin
// from. The caller removes it.
func stdinFile(data []byte) (string, error) {
	f, err := os.CreateTemp("", "ayra-ide-stdin-")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return filepath.Abs(f.Name())
}

func (s session) drive(ctx context.Context, opts SnapshotOptions) (app.StateSnapshot, error) {
	if err := s.open(ctx, opts.Path, kindFor(opts.Path, opts.Assembler)); err != nil {
		return s.ctrl.Snapshot(), err
	}
	breaks := slices.Compact(slices.Sorted(slices.Values(opts.Breaks)))
	docID := s.ctrl.Snapshot().ActiveTabID
	for _, line := range breaks {
		s.ctrl.ToggleBreakpoint(docID, line-1)
	}

	s.ctrl.StartDebug("", docID)
	snap, err := s.waitFor(ctx, func(st app.StateSnapshot) bool {
		return !st.Busy && (st.DebugState == app.DebugStopped || st.DebugState == app.DebugIdle)
	})
	if err != nil {
		return snap, err
	}
	if snap.DebugState != app.DebugStopped {
		return snap, fmt.Errorf("build or launch failed: %s", snap.StatusText)
	}

	// advance issues one resume command and waits for the stop it causes.
	advance := func(command func()) error {
		seq := snap.StopSeq
		command()
		var werr error
		snap, werr = s.waitFor(ctx, func(st app.StateSnapshot) bool {
			return st.DebugState == app.DebugIdle || (st.DebugState == app.DebugStopped && (st.StopSeq > seq || st.ResumeError != ""))
		})
		switch {
		case werr != nil:
		case snap.DebugState == app.DebugIdle:
			werr = errors.New("the program ended before the requested stop")
		case snap.ResumeError != "":
			s.settle(ctx) // the old stop can come back before its reason does
			snap = s.ctrl.Snapshot()
			werr = fmt.Errorf("resume the program: %s", snap.ResumeError)
		}
		return werr
	}

	switch {
	case opts.UntilExit:
		for !atExit(snap.Debug) && snap.Debug.Crash == nil {
			if err := advance(s.ctrl.ContinueUntilExit); err != nil {
				return snap, err
			}
		}
	case len(breaks) > 0 && (snap.ActiveTabID != docID || !slices.Contains(breaks, snap.ActiveLine)):
		if err := advance(func() { s.ctrl.StepDebug("continue") }); err != nil {
			return snap, err
		}
	}
	for range opts.Steps {
		if snap.Debug.Crash != nil {
			break
		}
		if err := advance(func() { s.ctrl.StepDebug("si") }); err != nil {
			return snap, err
		}
	}

	if expr := strings.TrimSpace(opts.MemExpr); expr != "" {
		s.ctrl.SetMemoryLength(cmp.Or(opts.MemLen, 128))
		s.ctrl.JumpMemory(expr)
		if snap, err = s.waitFor(ctx, func(st app.StateSnapshot) bool { return !st.MemoryPending }); err != nil {
			return snap, err
		}
		if snap.DebugState == app.DebugIdle {
			return snap, errors.New("the program ended during memory read")
		}
	}
	s.settle(ctx)
	return s.ctrl.Snapshot(), nil
}

// open loads path and selects the assembler, which must happen after the load
// because a folder's .ayra.json may select another one.
func (s session) open(ctx context.Context, path string, kind toolchain.Kind) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	// OpenPath analyzes a binary and opens no folder, so the wait below would
	// only end at the timeout.
	if toolchain.IsELF(path) {
		return fmt.Errorf("cannot open %s: it is a binary, not a source file", path)
	}
	name := filepath.Base(path)
	s.ctrl.OpenPath(path)
	snap, err := s.waitFor(ctx, func(st app.StateSnapshot) bool {
		return st.WorkspaceRoot != "" || st.StatusKind == "err"
	})
	if err != nil {
		return err
	}
	if snap.ActiveRelPath != name {
		return fmt.Errorf("cannot open %s", path)
	}
	if !s.ctrl.SetAssembler(kind) {
		return fmt.Errorf("assembler %q is not available", kind)
	}
	return nil
}

// atExit reports whether d is the stop of ContinueUntilExit: nothing else
// catches syscalls here.
func atExit(d debug.Snapshot) bool {
	return d.Syscall != nil && d.Syscall.Phase == "entry"
}
