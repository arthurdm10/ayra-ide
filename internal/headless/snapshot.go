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
	"sync"
	"time"

	"asm-ide/internal/app"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
)

const defaultSnapshotTimeout = 10 * time.Second

// SnapshotOptions describes one headless debug run.
type SnapshotOptions struct {
	Path      string        // assembly source file
	Assembler string        // "gas", "nasm", or "" to choose by extension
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
		_, _ = fmt.Fprintf(stderr, "asm-ide: %v\n", runErr)
		return exitFailed
	case snap.Debug.Crash != nil:
		_, _ = fmt.Fprintf(stderr, "asm-ide: program crashed: %s\n", snap.Debug.Crash.Signal)
		return exitFailed
	}
	return exitOK
}

// capture is RunSnapshot without the printing, for the grader. On error the
// snapshot is the state at the moment of failure.
func capture(ctx context.Context, opts SnapshotOptions, deps Deps) (app.StateSnapshot, error) {
	ctx, cancel := withDefault(ctx, opts.Timeout, defaultSnapshotTimeout)
	defer cancel()

	s := newSession(deps)
	feedCtx, stopFeed := context.WithCancel(ctx)
	fed := make(chan error, 1)
	var feeder sync.WaitGroup
	defer func() {
		stopFeed()
		s.ctrl.Close() // unblocks a feeder stuck on a full terminal
		feeder.Wait()
	}()

	snap, err := s.drive(ctx, opts, func() {
		feeder.Go(func() { fed <- s.feed(feedCtx, opts.Stdin) })
	})
	if opts.MemExpr == "" {
		snap.MemoryRegion, snap.MemoryError = debug.MemoryRegion{}, ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = errors.New("timed out")
	}
	select {
	case ferr := <-fed:
		if err == nil && ferr != nil {
			err = fmt.Errorf("send input: %w", ferr)
		}
	default: // the program stopped without reading all of it
	}
	return snap, err
}

// feed writes the program's input, then end-of-file, so a read past the input
// returns 0 instead of blocking.
func (s session) feed(ctx context.Context, stdin []byte) error {
	data := stdin
	for len(data) > 0 && ctx.Err() == nil {
		n, err := s.ctrl.SendConsoleBytes(data[:min(len(data), 1024)])
		data = data[n:]
		switch {
		case errors.Is(err, app.ErrNoProgram):
			return nil // it exited without reading everything
		case err != nil && !errors.Is(err, os.ErrDeadlineExceeded):
			return err
		}
	}
	// A terminal's ^D only ends input at the start of a line; after a partial
	// line the first one just delivers the line.
	eofs := 1
	if len(stdin) > 0 && stdin[len(stdin)-1] != '\n' {
		eofs = 2
	}
	for range eofs {
		if err := s.ctrl.SendConsoleEOF(); err != nil && !errors.Is(err, app.ErrNoProgram) {
			return err
		}
	}
	return nil
}

func (s session) drive(ctx context.Context, opts SnapshotOptions, startInput func()) (app.StateSnapshot, error) {
	if err := s.open(ctx, opts.Path, kindFor(opts.Path, opts.Assembler)); err != nil {
		return s.ctrl.Snapshot(), err
	}
	breaks := slices.Compact(slices.Sorted(slices.Values(opts.Breaks)))
	docID := s.ctrl.Snapshot().ActiveTabID
	for _, line := range breaks {
		s.ctrl.ToggleBreakpoint(docID, line-1)
	}

	s.ctrl.StartDebug(s.ctrl.Snapshot().ActiveContent)
	snap, err := s.waitFor(ctx, func(st app.StateSnapshot) bool {
		return !st.Busy && (st.DebugState == app.DebugStopped || st.DebugState == app.DebugIdle)
	})
	if err != nil {
		return snap, err
	}
	if snap.DebugState != app.DebugStopped {
		return snap, fmt.Errorf("build or launch failed: %s", snap.StatusText)
	}
	startInput()

	// advance issues one resume command and waits for the stop it causes.
	advance := func(command func()) error {
		seq := snap.StopSeq
		command()
		var werr error
		snap, werr = s.waitFor(ctx, func(st app.StateSnapshot) bool {
			return st.DebugState == app.DebugIdle || (st.DebugState == app.DebugStopped && st.StopSeq > seq)
		})
		if werr == nil && snap.DebugState == app.DebugIdle {
			werr = errors.New("the program ended before the requested stop")
		}
		return werr
	}

	switch {
	case opts.UntilExit:
		for !atExit(snap.Debug) && snap.Debug.Crash == nil {
			if err := advance(s.ctrl.ContinueUntilSyscall); err != nil {
				return snap, err
			}
		}
	case len(breaks) > 0 && !slices.Contains(breaks, snap.ActiveLine):
		if err := advance(func() { s.ctrl.StepDebug("continue") }); err != nil {
			return snap, err
		}
	}
	for range opts.Steps {
		if err := advance(func() { s.ctrl.StepDebug("si") }); err != nil {
			return snap, err
		}
	}

	if opts.MemExpr != "" {
		s.ctrl.SetMemoryLength(cmp.Or(opts.MemLen, 128))
		s.ctrl.JumpMemory(opts.MemExpr)
		if snap, err = s.waitFor(ctx, func(st app.StateSnapshot) bool { return !st.MemoryPending }); err != nil {
			return snap, err
		}
	}
	s.settle(ctx)
	return s.ctrl.Snapshot(), nil
}

// open loads path and selects the assembler, which must happen after the load
// because a folder's .asmide.json may select another one.
func (s session) open(ctx context.Context, path string, kind toolchain.Kind) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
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

// atExit reports whether d is the stop at the entry of exit or exit_group, the
// last moment registers and memory are readable.
func atExit(d debug.Snapshot) bool {
	sc := d.Syscall
	return sc != nil && sc.Phase == "entry" && (sc.Number == 60 || sc.Number == 231)
}
