// Package toolchain provides headless x86-64 assembler/linker backends, static
// analysis of ELF files (disassembly, control-flow graphs, section and symbol
// sizes) and isolated binary execution, including testcase runs. It also owns the
// starter templates, the bundled io64 includes, and the check for the external
// tools the IDE needs.
//
// It intentionally contains zero UI or rendering imports so build and execution
// logic remains pure Go and unit-testable without a display server.
package toolchain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	maxRunOutputBytes = 1 << 20 // 1 MiB cap per stream (stdout/stderr)
	runWaitDelay      = 500 * time.Millisecond
)

var errRunTimeout = errors.New("execution timed out")

// Kind identifies an assembly toolchain backend.
type Kind string

// Supported x86-64 assembler kinds.
const (
	KindGAS   Kind = "gas"
	KindNASM  Kind = "nasm"
	KindClang Kind = "clang" // GAS syntax, assembled by LLVM
)

// Values of BuildRequest.Machine.
const (
	MachineBootSector = "boot-sector" // a disk image the BIOS boots
	MachineKernel     = "kernel"      // an ELF file QEMU loads by its PVH note
)

// BuildRequest describes the assembly source, include search directories,
// linker mode, and optional extra assembler/linker flags passed to a Backend.
type BuildRequest struct {
	Source       string   // source text; when empty and SourcePath set, SourcePath is assembled directly from disk
	SourcePath   string   // optional on-disk file path (absolute) of the document being built
	WorkDir      string   // optional workspace root used to resolve relative IncludePaths
	IncludePaths []string // extra include search dirs (-I); relative entries resolved against WorkDir
	ExtraAsm     []string
	ExtraLink    []string
	LinkLibc     bool // link with `gcc -no-pie -g` (libc main) instead of `ld`
	// Machine is MachineBootSector or MachineKernel for a program that runs
	// without an operating system, and "" for a Linux program. LinkLibc must be
	// false with it.
	Machine string
}

// BuildResult holds the paths, metadata, and combined tool output produced by
// assembling and linking a program. WorkDir is intentionally preserved after a
// successful Build so debuggers can inspect the binary and source file; callers
// should invoke Cleanup when the build artifacts are no longer needed. On
// assemble or link failures WorkDir is empty because the temporary directory is
// removed, while SourcePath remains set to the path the assembler read
// (possibly a staged copy) so callers can map diagnostics back to the editor tab.
type BuildResult struct {
	Assembler  Kind
	WorkDir    string
	SourcePath string
	BinaryPath string
	BinarySize int64
	BuildLog   string
	BuildTime  time.Duration
	// ListingPath is the assembler listing inside WorkDir, which ParseListing
	// turns into per-line machine-code bytes. It is empty when the build failed
	// and for Clang, which writes no listing.
	ListingPath string
	// ImagePath is the disk image of a MachineBootSector build inside WorkDir, and
	// empty for every other build. BinaryPath then only holds the symbols.
	ImagePath string
}

// Cleanup removes the temporary build directory created for this build result.
// It is safe to call on a nil receiver or an empty WorkDir.
func (r *BuildResult) Cleanup() error {
	if r == nil || r.WorkDir == "" {
		return nil
	}
	return os.RemoveAll(r.WorkDir)
}

// RunResult captures the output, exit status, duration, and timeout state of
// executing a compiled binary.
type RunResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
	TimedOut bool
	// Truncated reports that stdout or stderr hit the capture cap.
	Truncated bool
}

// Backend assembles and links x86-64 source code into an executable binary.
// Platform-specific implementations live behind this seam so future OS targets
// can plug in without modifying callers.
type Backend interface {
	Kind() Kind
	Available() bool
	Build(ctx context.Context, req BuildRequest) (*BuildResult, error)
}

// limitedBuffer captures up to limit bytes while discarding excess writes so
// runaway target output cannot exhaust memory or stall child pipes.
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
			b.truncated = true
		}
		_, _ = b.buf.Write(p)
	} else if len(p) > 0 {
		b.truncated = true
	}
	return n, nil
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}

// Run executes binaryPath directly without a shell using no extra arguments
// and the current working directory. It delegates to RunArgs.
func Run(parent context.Context, binaryPath string, timeout time.Duration) (*RunResult, error) {
	return RunArgs(parent, binaryPath, nil, "", timeout)
}

// RunArgs executes binaryPath directly without a shell, passing args as command
// line arguments and setting the child process working directory to workDir
// when non-empty. It enforces timeout when positive and captures up to 1 MiB
// each of stdout and stderr along with the process exit code. Non-zero exit
// codes and execution timeouts are reported in RunResult rather than as Go
// errors; errors indicate parent cancellation or failure to start or wait on
// the binary. Processes the program started and left running are killed when it
// ends.
func RunArgs(parent context.Context, binaryPath string, args []string, workDir string, timeout time.Duration) (*RunResult, error) {
	return runCaptured(parent, binaryPath, args, workDir, nil, timeout)
}

// RunInput is RunArgs with stdin fed from a byte slice.
func RunInput(ctx context.Context, binaryPath string, args []string, workDir string, stdin []byte, timeout time.Duration) (*RunResult, error) {
	return runCaptured(ctx, binaryPath, args, workDir, bytes.NewReader(stdin), timeout)
}

func runCaptured(ctx context.Context, binaryPath string, args []string, workDir string, stdin io.Reader, timeout time.Duration) (*RunResult, error) {
	stdout := &limitedBuffer{limit: maxRunOutputBytes}
	stderr := &limitedBuffer{limit: maxRunOutputBytes}
	res, err := run(ctx, binaryPath, args, workDir, RunLimit{Wall: timeout}, func(cmd *exec.Cmd) error {
		cmd.Stdin = stdin
		cmd.Stdout = stdout
		cmd.Stderr = stderr
		return nil
	})
	if res != nil {
		res.Stdout = stdout.String()
		res.Stderr = stderr.String()
		res.Truncated = stdout.truncated || stderr.truncated
	}
	return res, err
}

// RunLimit says when a run is ended with RunResult.TimedOut set. A zero field
// sets no limit.
type RunLimit struct {
	Wall time.Duration // time since the start, waiting for input included
	// CPU is processor time, in whole seconds. It ends an endless loop but not a
	// program that waits, for input or anything else.
	CPU time.Duration
}

// RunConsole runs binaryPath with stdin, stdout, and stderr on tty (a pty
// slave), so the program can prompt for and read interactive input. The
// child becomes a session leader with tty as its controlling terminal, so
// 0x03 written to the master interrupts it with SIGINT (reported as
// ExitCode -1). RunResult.Stdout and Stderr stay empty: the output is on the
// terminal. Errors follow RunArgs.
func RunConsole(ctx context.Context, binaryPath string, args []string, workDir string, tty *os.File, limit RunLimit) (*RunResult, error) {
	if tty == nil {
		return nil, errors.New("console terminal is nil")
	}
	return run(ctx, binaryPath, args, workDir, limit, func(cmd *exec.Cmd) error {
		cmd.Stdin = tty
		cmd.Stdout = tty
		cmd.Stderr = tty
		return attachTTY(cmd)
	})
}

// run executes binaryPath after setup wires its stdio, mapping timeouts and
// exit statuses into RunResult as documented on RunArgs.
func run(parent context.Context, binaryPath string, args []string, workDir string, limit RunLimit, setup func(*exec.Cmd) error) (*RunResult, error) {
	if binaryPath == "" {
		return nil, errors.New("binary path is empty")
	}

	ctx := parent
	var cancel context.CancelFunc
	if limit.Wall > 0 {
		ctx, cancel = context.WithTimeoutCause(parent, limit.Wall, errRunTimeout)
		defer cancel()
	}

	start := time.Now()
	cmd := exec.CommandContext(ctx, binaryPath, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	kill := KillGroupOnCancel(cmd)
	if err := setup(cmd); err != nil {
		return nil, fmt.Errorf("exec binary: %w", err)
	}

	var cpuTime time.Duration
	err := cmd.Start()
	if err == nil {
		if limit.CPU > 0 {
			limitCPU(cmd.Process.Pid, limit.CPU)
			cpuTime = waitCPUTime(cmd.Process.Pid)
		}
		err = cmd.Wait()
	}
	res := &RunResult{Duration: time.Since(start)}
	kill() // children the program left running
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		err = nil // the program exited 0; only a child still held its output open
	}

	if err != nil {
		if errors.Is(context.Cause(ctx), errRunTimeout) || ctx.Err() == nil && hitCPULimit(cmd.ProcessState, cpuTime, limit.CPU) {
			res.TimedOut = true
			res.ExitCode = -1
			return res, nil
		}
		if parentErr := parent.Err(); parentErr != nil {
			return nil, fmt.Errorf("exec binary: %w", parentErr)
		}
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			res.ExitCode = exitErr.ExitCode()
			return res, nil
		}
		return nil, fmt.Errorf("exec binary: %w", err)
	}

	return res, nil
}

// resolveIncludeDirs returns a deduplicated, cleaned, ordered list of include
// search directories derived from req.SourcePath, req.WorkDir, and
// req.IncludePaths (resolving relative entries against req.WorkDir when set).
func resolveIncludeDirs(req BuildRequest) []string {
	var dirs []string
	seen := make(map[string]struct{})
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		cleaned := filepath.Clean(dir)
		if _, dup := seen[cleaned]; dup {
			return
		}
		seen[cleaned] = struct{}{}
		dirs = append(dirs, cleaned)
	}

	if srcPath := strings.TrimSpace(req.SourcePath); srcPath != "" {
		add(filepath.Dir(srcPath))
	}
	workDir := strings.TrimSpace(req.WorkDir)
	if workDir != "" {
		add(workDir)
	}
	for _, raw := range req.IncludePaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) && workDir != "" {
			p = filepath.Join(workDir, p)
		}
		add(p)
	}
	return dirs
}

// formatIncludeArgs formats include search directories as assembler -I flags.
// NASM requires a trailing path separator on -I paths to join filenames reliably.
func formatIncludeArgs(kind Kind, dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	args := make([]string, 0, len(dirs)*2)
	sep := string(os.PathSeparator)
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if kind == KindNASM && !os.IsPathSeparator(dir[len(dir)-1]) {
			dir += sep
		}
		args = append(args, "-I", dir)
	}
	return args
}

// ReplayTraceDir is the entry of BuildResult.WorkDir that holds an rr
// recording of the program. It is named here, not by the code that records,
// because rr refuses to record over an existing file: a staged source must
// never get this name.
const ReplayTraceDir = "rr-trace"

// reservedNames are the entries created in a build's work directory, which a
// staged source must not share.
var reservedNames = []string{"main", "main.o", "main.lst", bundledIncludeDir, expandedSourceName, ReplayTraceDir}

// tempSourceName sanitizes sourcePath into a safe base filename for staging
// unsaved source inside a temporary build directory, falling back to "main"+ext
// if empty, invalid, or one of reservedNames.
func tempSourceName(sourcePath, ext string) string {
	sourcePath = strings.TrimSpace(sourcePath)
	if sourcePath != "" {
		base := filepath.Base(sourcePath)
		if base != "" && base != "." && base != ".." && !slices.Contains(reservedNames, base) && !strings.ContainsAny(base, `/\`) {
			return base
		}
	}
	return "main" + ext
}
