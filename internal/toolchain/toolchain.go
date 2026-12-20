// Package toolchain provides headless x86-64 assembler/linker backends and
// isolated binary execution.
//
// It intentionally contains zero UI or rendering imports so build and execution
// logic remains pure Go and unit-testable without a display server.
package toolchain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
	KindGAS  Kind = "gas"
	KindNASM Kind = "nasm"
)

// BuildRequest describes the source code and optional extra assembler/linker
// flags passed to a Backend.
type BuildRequest struct {
	Source    string
	ExtraAsm  []string
	ExtraLink []string
}

// BuildResult holds the paths, metadata, and combined tool output produced by
// assembling and linking a program. WorkDir is intentionally preserved after a
// successful Build so debuggers can inspect the binary and source file; callers
// should invoke Cleanup when the build artifacts are no longer needed.
type BuildResult struct {
	Assembler  Kind
	WorkDir    string
	SourcePath string
	BinaryPath string
	BinarySize int64
	BuildLog   string
	BuildTime  time.Duration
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

// Run executes binaryPath directly without a shell, enforcing timeout when
// positive, and captures up to 1 MiB each of stdout and stderr along with the
// process exit code. Non-zero exit codes and execution timeouts are reported
// in RunResult rather than as Go errors; errors indicate parent cancellation
// or failure to start or wait on the binary.
func Run(parent context.Context, binaryPath string, timeout time.Duration) (*RunResult, error) {
	if binaryPath == "" {
		return nil, errors.New("binary path is empty")
	}

	ctx := parent
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeoutCause(parent, timeout, errRunTimeout)
		defer cancel()
	}

	start := time.Now()
	cmd := exec.CommandContext(ctx, binaryPath)
	cmd.WaitDelay = runWaitDelay

	stdout := &limitedBuffer{limit: maxRunOutputBytes}
	stderr := &limitedBuffer{limit: maxRunOutputBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	res := &RunResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		Duration: time.Since(start),
	}

	if err != nil {
		if errors.Is(context.Cause(ctx), errRunTimeout) {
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

// DefaultSource returns a working Linux x86-64 starter program for kind that
// sums 1..5 into RAX, prints a greeting, and exits with code 15.
func DefaultSource(kind Kind) string {
	if kind == KindNASM {
		return `; Linux x86-64 (NASM Intel syntax)
; Click Run to execute, or Debug + Step to inspect registers & RFLAGS!

section .data
    msg db "Hello from x86-64 Assembly!", 10
    len equ $ - msg

section .text
    global _start

_start:
    ; Sum 1..5 into RAX (result = 15 = 0x0F)
    xor rax, rax
    mov rcx, 5
.sum_loop:
    add rax, rcx
    dec rcx
    jnz .sum_loop

    ; Push result on stack so you can see it in the Stack panel
    push rax

    ; write(1, msg, len)
    mov rax, 1
    mov rdi, 1
    lea rsi, [rel msg]
    mov rdx, len
    syscall

    pop rdi                 ; exit code = 15 (0x0F)
    mov rax, 60             ; sys_exit
    syscall
`
	}

	return `# Linux x86-64 (GNU Assembler — Intel syntax)
# Click Run to execute, or Debug + Step to inspect live registers & RFLAGS!

.intel_syntax noprefix

.section .data
msg:
    .ascii "Hello from x86-64 Assembly!\n"
    len = . - msg

.section .text
.global _start

_start:
    # Sum 1..5 into RAX (result = 15 = 0x0F)
    xor rax, rax
    mov rcx, 5
sum_loop:
    add rax, rcx
    dec rcx
    jnz sum_loop

    # Push result on stack so you can inspect it in the Stack panel
    push rax

    # write(1, msg, len)
    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + msg]
    mov rdx, len
    syscall

    pop rdi                 # exit code = 15 (0x0F)
    mov rax, 60             # sys_exit
    syscall
`
}
