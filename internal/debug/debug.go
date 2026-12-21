// Package debug defines the headless debugger engine interface and provides
// the Linux GDB/MI3 implementation for stepping, register/RFLAGS inspection,
// stack reads, and target memory inspection.
//
// It intentionally contains zero UI or rendering imports so debugging logic
// stays pure Go and testable without a display server.
package debug

import (
	"context"
	"errors"
)

// ErrNotActive is returned when a stepping, continue, memory read, or
// breakpoint operation is attempted while no debug session is running.
var ErrNotActive = errors.New("debug session not active")

// ErrRunning is returned when a step, continue, or memory read is requested
// while the target is executing; callers must wait for EventStopped or call
// Interrupt first.
var ErrRunning = errors.New("target is running")

// EventKind identifies what an Event reports.
type EventKind uint8

// Event kinds delivered on the channel returned by Engine.Start.
const (
	EventRunning EventKind = iota + 1 // the target resumed execution
	EventStopped                      // the target stopped; Event.Snapshot holds the CPU state
	EventExited                       // the target process ended; the channel closes next
	EventOutput                       // debugger console/log/target text to show verbatim
)

// Event is one asynchronous notification from a debug session. Execution
// control is event-driven so a long-running Continue never blocks a caller and
// can be interrupted.
type Event struct {
	Kind     EventKind
	Snapshot Snapshot // EventStopped
	ExitCode int      // EventExited; -1 when killed by a signal
	Text     string   // EventOutput: debugger stream text; EventExited: signal name, if any
}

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

// Snapshot is an immutable view of the CPU state captured whenever the target
// stops.
type Snapshot struct {
	Line       int    // 1-based source line (0 if unavailable)
	File       string // frame fullname; "" when the stop has no source
	RIP        uint64
	RSP        uint64
	RBP        uint64
	Registers  []RegisterEntry
	Flags      []FlagEntry
	Stack      []StackSlot
	StopReason string // "entry" for the initial stop, otherwise GDB's reason
	Signal     string // e.g. "SIGINT" when reason is signal-received; "" otherwise
}

// Breakpoint is one source-line breakpoint, set at launch or through
// Engine.SetBreakpoints. It is comparable so engines can key state by it.
type Breakpoint struct {
	File string // absolute path as compiled into the debug info
	Line int    // 1-based source line
}

// LaunchSpec specifies the compiled binary, initial file:line breakpoints, and
// the optional runtime environment used to start a debug session.
type LaunchSpec struct {
	BinaryPath  string
	Breakpoints []Breakpoint
	Args        []string // optional command-line arguments passed to the debugged binary
	WorkDir     string   // optional working directory for the debugged binary
	TTY         string   // inferior terminal path for -inferior-tty-set; "" = GDB's own
	Syntax      string   // "intel" or "att" for disassembly-flavor; "" = "att"
	StopAtMain  bool     // libc builds: temporary breakpoint at main + -exec-run instead of starti
}

// Engine controls an interactive native debugger session. Platform-specific
// backends (such as Linux GDB/MI3 or future LLDB/WinDbg drivers) implement
// this interface without exposing debugger protocol details to callers.
//
// Execution commands only start the target moving; their outcome arrives on
// the session's event channel.
type Engine interface {
	Available() bool
	// Start returns once startup commands are done and the entry command is
	// issued; the entry stop arrives as EventStopped. The channel is closed
	// exactly once when the session ends (after EventExited, on Stop, or when
	// the debugger dies). ctx bounds startup only.
	Start(ctx context.Context, spec LaunchSpec) (<-chan Event, error)
	StepInstruction() error // ErrRunning while running, ErrNotActive with no session
	NextInstruction() error
	Continue() error
	Interrupt() error // nil no-op when already stopped
	ReadMemory(addr uint64, length int) ([]byte, error)
	// SetBreakpoints makes the session's breakpoints equal bps, so the editor
	// can change them mid-session; it is allowed while the target runs. A
	// breakpoint that cannot be set or removed does not stop the others: the
	// failures come back joined, one "file:line: reason" per breakpoint.
	SetBreakpoints(bps []Breakpoint) error
	Stop() // idempotent; kills the debugger and closes the channel
}
