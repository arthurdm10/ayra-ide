// Package debug defines the headless debugger engine interface and provides
// the Linux GDB/MI2 implementation for stepping, register/RFLAGS inspection,
// stack reads, and target memory inspection.
//
// It intentionally contains zero UI or rendering imports so debugging logic
// stays pure Go and testable without a display server.
package debug

import (
	"context"
	"errors"
)

// ErrNotActive is returned when a stepping, continue, or memory read operation
// is attempted while no debug session is running.
var ErrNotActive = errors.New("debug session not active")

// RegisterEntry captures one x86-64 register's current value and whether it
// changed relative to the previous stopped snapshot.
type RegisterEntry struct {
	Name    string
	Value   uint64
	Changed bool
}

// FlagEntry captures one decoded architectural status flag bit from RFLAGS
// along with whether it flipped since the previous stopped snapshot.
type FlagEntry struct {
	Name    string
	Bit     uint
	Set     bool
	Changed bool
}

// StackSlot captures one 8-byte little-endian qword on the stack at a byte
// offset relative to RSP.
type StackSlot struct {
	Offset  int
	Address uint64
	Value   uint64
}

// Snapshot is an immutable view of target execution and CPU state captured
// whenever the debugger stops or the debugged program exits.
type Snapshot struct {
	Running    bool
	Exited     bool
	ExitCode   int
	Line       int // 1-based source line (0 if unavailable)
	RIP        uint64
	RSP        uint64
	RBP        uint64
	Registers  []RegisterEntry
	Flags      []FlagEntry
	Stack      []StackSlot
	StopReason string
	TargetOut  string
}

// LaunchSpec specifies the compiled binary, primary source file, initial
// 1-based breakpoint line numbers, and optional inferior runtime arguments
// and working directory used to start a debug session.
type LaunchSpec struct {
	BinaryPath  string
	SourcePath  string
	Breakpoints []int
	Args        []string // optional command-line arguments passed to the debugged binary
	WorkDir     string   // optional working directory for the debugged binary
}

// Engine controls an interactive native debugger session. Platform-specific
// backends (such as Linux GDB/MI2 or future LLDB/WinDbg drivers) implement
// this interface without exposing debugger protocol details to callers.
type Engine interface {
	Available() bool
	Start(ctx context.Context, spec LaunchSpec) (Snapshot, error)
	StepInstruction() (Snapshot, error)
	NextInstruction() (Snapshot, error)
	Continue() (Snapshot, error)
	ReadMemory(addr uint64, length int) ([]byte, error)
	Stop()
}
