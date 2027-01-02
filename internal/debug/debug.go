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
	"fmt"
)

// ErrNotActive is returned when a stepping, continue, memory read, or
// breakpoint operation is attempted while no debug session is running.
var ErrNotActive = errors.New("debug session not active")

// ErrRunning is returned when a step, continue, or memory read is requested
// while the target is executing; callers must wait for EventStopped or call
// Interrupt first.
var ErrRunning = errors.New("target is running")

// ErrMayCall is returned by CheckExpr for an expression that calls a function of
// the program, or that may do so with a GDB that cannot be told not to.
var ErrMayCall = errors.New("the expression may call a function of the program")

// ErrMidInstruction is returned when an address breakpoint or RunToAddress
// targets an address that does not begin a disassembled machine instruction.
var ErrMidInstruction = errors.New("address is not an instruction start")

// ErrWatchpointLimit is returned when inserting or enabling a hardware
// watchpoint exceeds the x86-64 DR0–DR3 debug-register limit.
var ErrWatchpointLimit = errors.New("hardware watchpoint limit reached")

// ErrNoHistory is returned when a reverse execution command is issued while
// recording is disabled or already parked at the start of recorded history.
var ErrNoHistory = errors.New("no recorded reverse-execution history")

// ErrRecordUnsupported is returned when GDB process recording encounters an
// instruction it cannot log (such as certain VEX/FMA/AVX-512 opcodes) and
// degrades to read-only stop history.
var ErrRecordUnsupported = errors.New("process record does not support instruction")

// ErrReplayReadOnly is returned by every register, flag, memory, SIMD-lane
// and instruction-pointer write during an rr replay. rr drops such writes
// while GDB reports success, so the engine refuses them itself.
var ErrReplayReadOnly = errors.New("an rr replay is read-only: registers, flags, memory and the instruction pointer cannot be changed")

// ErrReplayEnd is returned by a forward execution command issued at the end
// of an rr recording, where running on would end the session.
var ErrReplayEnd = errors.New("end of the recording: step backward, or restart to replay it from the start")

// ErrRecordedExit is returned by a forward execution command issued at a
// recorded program's exit system call. GDB refuses to run it while recording,
// and trying can leave the session stuck.
var ErrRecordedExit = errors.New("the program is about to exit: step backward to look at the run, or turn Rec off and Continue to let it finish")

// ErrMachineReset is returned by every command that would run a machine after a
// triple fault has reset its CPU. Registers and memory can still be read.
var ErrMachineReset = errors.New("the CPU has reset after a triple fault: restart to boot again")

// WatchKind selects which memory access triggers a hardware watchpoint.
type WatchKind uint8

// Hardware watchpoint trigger modes matching GDB's -break-watch flags.
const (
	WatchWrite  WatchKind = iota // write (-break-watch)
	WatchRead                    // read (-break-watch -r)
	WatchAccess                  // read or write (-break-watch -a)
)

// WatchpointSpec describes a user-requested typed hardware watchpoint.
type WatchpointSpec struct {
	Expr  string    // symbol, hex address, register, or pre-cast C expression
	Width int       // 1, 2, 4, or 8 bytes
	Kind  WatchKind // write, read, or read/write
	// Guard makes this the guard of a stack slot, which stands in for the fields
	// above. It is zero for an ordinary watchpoint.
	Guard StackGuard
}

// Watchpoint represents one active hardware watchpoint installed in the target.
type Watchpoint struct {
	ID      int
	Spec    WatchpointSpec
	Wrapped string // sanitized C width-cast expression sent to GDB
	GDBNum  string // GDB breakpoint/watchpoint number

	// What lookAtGuard last found, for a guard.
	seen uint64
	hits int
}

// EventKind identifies what an Event reports.
type EventKind uint8

// Event kinds delivered on the channel returned by Engine.Start.
const (
	EventRunning EventKind = iota + 1 // the target resumed execution
	EventStopped                      // the target stopped; Event.Snapshot holds the CPU state
	EventExited                       // the target process ended; the channel closes next
	EventOutput                       // debugger console/log/target text to show verbatim
	EventTrace                        // a trace breakpoint was reached; Event.Trace holds the values
	// EventBreakpointsDeleted reports breakpoints of SetBreakpoints and
	// SetAddressBreakpoints that a console command, such as delete or clear,
	// removed: Event.Breakpoints and Event.BreakpointAddrs. It also says when
	// watchpoints were removed: Event.WatchpointsDeleted.
	EventBreakpointsDeleted
)

// Event is one asynchronous notification from a debug session. Execution
// control is event-driven so a long-running Continue never blocks a caller and
// can be interrupted.
type Event struct {
	Kind     EventKind
	Snapshot Snapshot // EventStopped
	ExitCode int      // EventExited; -1 when killed by a signal
	Text     string   // EventOutput: debugger stream text; EventExited: signal name, if any
	Trace    TraceHit // EventTrace

	Breakpoints     []Breakpoint // EventBreakpointsDeleted, in no particular order
	BreakpointAddrs []uint64     // EventBreakpointsDeleted
	// WatchpointsDeleted says that Engine.Watchpoints has fewer than before
	// (EventBreakpointsDeleted).
	WatchpointsDeleted bool
}

// MaxTraceValues is the most expressions one trace breakpoint can evaluate.
const MaxTraceValues = 8

// TraceHit is one pass over a trace breakpoint. Values are read just before the
// line runs, in the order of Breakpoint.TraceExprs. There are fewer of them than
// expressions when the memory the next one reads is not accessible; the program
// then pauses, and the EventStopped follows. Passes made while running backward
// with the engine's own commands are not reported.
type TraceHit struct {
	ID     uint32 // Breakpoint.TraceID
	Values []uint64
	// Err is GDB's reason when an expression cannot be evaluated at all, such as
	// an unknown name. There are no Values then, the program pauses, and it would
	// again at every pass.
	Err string
}

// RegisterEntry captures one x86-64 register's current value and whether it
// changed relative to the previous stopped snapshot. Symbol, Class and Chain say
// what Value points at, as in StackSlot. They are empty for RIP, which always
// points at the current instruction.
type RegisterEntry struct {
	Name      string
	Value     uint64
	PrevValue uint64 // previous stop's value when Changed is true
	Changed   bool
	Symbol    string
	Class     string
	Chain     []TelescopeHop // read-only: copies of a snapshot share it
}

// FlagEntry captures one decoded architectural status flag bit from RFLAGS
// along with whether it flipped since the previous stopped snapshot.
type FlagEntry struct {
	Name    string
	Bit     uint
	Set     bool
	Changed bool
}

// FlagReason explains how the just-executed instruction modified a status flag.
type FlagReason struct {
	Flag    string
	Changed bool
	Set     bool
	Insn    string
	Reason  string
}

// TelescopeHop is one dereferenced step in the chain of a stack slot or register.
type TelescopeHop struct {
	Address uint64
	Class   string // "code", "stack", "heap", "rodata", "data", "vdso", "mapped", ""
	Symbol  string
	ASCII   string
	Cut     bool // the text at Address goes on after ASCII
}

// StackSlot captures one little-endian word of Snapshot.WordSize bytes on the
// stack at a byte offset relative to RSP.
type StackSlot struct {
	Offset  int
	Address uint64
	Value   uint64
	Symbol  string         // nearest ELF symbol (e.g. "_start+0x12" or "helper"), "" if none
	Class   string         // pointer classification from VMMap
	Chain   []TelescopeHop // 1–2 dereference hops when Value points to readable memory
}

// SIMDRegister captures one vector register's raw little-endian bytes and
// whether any byte changed since the previous stopped snapshot. PrevBytes
// holds the prior stop's bytes when Changed is true and a prior snapshot
// existed.
type SIMDRegister struct {
	Name      string
	Width     int // 16 (XMM), 32 (YMM), or 64 (ZMM)
	Bytes     []byte
	PrevBytes []byte
	Changed   bool
}

// MemoryRegion holds a contiguous address read with per-byte validity so
// unreadable holes between mapped pages render explicitly.
type MemoryRegion struct {
	Address uint64
	Data    []byte // length == requested byte count
	Valid   []bool // Valid[i] is true iff Address+i was readable
}

// BranchInfo describes a conditional jump at RIP and whether it will be taken
// under the current RFLAGS / RCX state.
type BranchInfo struct {
	Mnemonic  string // lowercase mnemonic (e.g. "jne", "jge")
	Target    string // operand text from disassembly
	Condition string // architectural predicate (e.g. "ZF == 0", "SF == OF")
	FlagState string // current flag/register values (e.g. "ZF=1", "SF=0, OF=0")
	Taken     bool
}

// SyscallEvent captures a runtime syscall-entry or syscall-return stop reported
// by GDB catchpoints.
type SyscallEvent struct {
	Phase  string    // "entry" or "return"
	Number int       // Linux x86-64 syscall number
	Name   string    // GDB-supplied syscall name (may be empty)
	Args   [6]uint64 // rdi, rsi, rdx, r10, r8, r9
	RetVal int64     // signed rax
	Errno  string    // Linux errno name when Phase == "return" and RetVal < 0
}

// SyscallCall is the system call the program makes next, or, at a syscall-entry
// stop, the one it just made. It holds what the call takes without saying what
// that means: lang.DescribeSyscall does. Treat it as read-only.
type SyscallCall struct {
	Number int
	Args   [6]uint64 // rdi, rsi, rdx, r10, r8, r9
	// Mem holds the first bytes at each argument that is a mapped address, up to
	// 64 and fewer where the readable memory ends. It is nil for the others.
	Mem [6][]byte
}

// CrashInfo explains a fatal signal stop using $_siginfo, /proc/<pid>/maps,
// and the faulting disassembled instruction. A replay session must not read
// $_siginfo (that disables reverse execution), so it derives Code and FaultAddr
// from the instruction and registers, and leaves them 0 when those do not
// settle them.
type CrashInfo struct {
	Signal    string
	Code      int
	CodeName  string
	FaultAddr uint64
	Insn      string
	Mapping   string
	Summary   string
	Hint      string
}

// DisasmLine captures one disassembled machine instruction at Address.
type DisasmLine struct {
	Address uint64
	Bytes   []byte // raw instruction bytes decoded from GDB opcodes
	Opcodes string // space-separated hex bytes (e.g. "48 31 c0")
	Func    string // enclosing ELF symbol/label name, if known
	Offset  uint64 // byte offset from Func
	Text    string // instruction text in active disassembly flavor
	File    string // source fullname when available (mode 5)
	Line    int    // 1-based source line when available (mode 5)
}

// StepOutMethod identifies how StepOut will return to the caller from the
// current stop, or why StepOut is disabled.
type StepOutMethod uint8

// StepOutMethod values describe how StepOut returns to the caller.
const (
	StepOutDisabled StepOutMethod = iota
	StepOutFinish                 // GDB -exec-finish (frame unwinds cleanly)
	StepOutShadow                 // shadow call stack temp breakpoint at ReturnAddr
)

// StepOutState reports StepOut availability and rationale for the current stop.
type StepOutState struct {
	Method     StepOutMethod
	Reason     string // explanation when Disabled, or short label ("unwind" / "shadow stack")
	ReturnAddr uint64 // expected caller return address when enabled
	entryRSP   uint64 // for StepOutShadow, where the return address is on the stack
}

// StackPreviewSlots is how many slots a Snapshot's Stack has when no call frame
// reaches further up. Output with a fixed size, such as exports, stops there.
const StackPreviewSlots = 16

// Snapshot is an immutable view of the CPU state captured whenever the target
// stops.
type Snapshot struct {
	Line      int    // 1-based source line (0 if unavailable)
	File      string // frame fullname; "" when the stop has no source
	RIP       uint64
	RSP       uint64
	RBP       uint64
	Registers []RegisterEntry
	Flags     []FlagEntry
	SIMD      []SIMDRegister
	FPControl []ControlRegister // MXCSR, FCW, FSW; empty when GDB reported none of them
	// Machine is what an emulated CPU adds to the registers; nil in every other
	// session, and when it could not be read, which FramesReason then says. With
	// it, RIP and RSP are addresses, the segment base included, while Registers
	// holds the offsets that are in the registers.
	Machine *MachineState
	// WordSize is the size of a Stack slot in bytes, 0 meaning 8.
	WordSize int
	// Stack runs from rsp up: StackPreviewSlots slots, or as many as it takes to
	// cover Frames, up to 64. Only the first StackPreviewSlots have a Chain.
	Stack []StackSlot
	// Frames are the function calls on the stack, the current one first, as far
	// as they could be proven. FramesReason says why there are no more; it is ""
	// at the program's entry point, at main and where the callers are not the
	// program's own code. Treat the frames as read-only: the engine compares the
	// next stop with them.
	Frames          []CallFrame
	FramesReason    string
	Disasm          []DisasmLine // instruction window around RIP
	DisasmFlavor    string       // "intel" or "att"
	BreakpointAddrs []uint64     // sorted active breakpoint addresses (source + address BPs)
	StepOut         StepOutState
	Branch          *BranchInfo   // non-nil when stopped on a conditional jump
	Syscall         *SyscallEvent // non-nil on syscall-entry / syscall-return stops
	Crash           *CrashInfo    // non-nil on fatal signals (SIGSEGV/SIGFPE/SIGILL/SIGBUS/SIGABRT)
	StopReason      string        // "entry" for the initial stop, "replay-end" at the end of an rr recording, "cpu-reset" where a machine reset after a triple fault, "record-stopped" where Rec had to stop the program, otherwise GDB's reason
	Signal          string        // e.g. "SIGINT" when reason is signal-received; "" otherwise
	CurrentInsn     string        // disassembled instruction text at RIP
	PreviousInsn    string        // instruction executed prior to this stop (when available)
	FlagReasons     []FlagReason  // plain-language explanations for changed flags
	Record          RecordStatus
	VMMap           []ProcMap
	// LoadBias is the runtime address minus the file address of the debugged
	// binary. It means nothing unless LoadBiasKnown, which stays false when the
	// file is not readable ELF or a PIE's entry point could not be found.
	LoadBias      uint64
	LoadBiasKnown bool
	ABI           ABIReport // System V ABI findings observed at this stop
	// SyscallCall is set when the current instruction is `syscall`, with or
	// without a catchpoint, and on syscall-entry stops. It is nil on
	// syscall-return stops, and for calls through int 0x80, whose arguments are
	// in other registers.
	SyscallCall *SyscallCall
	// Breakpoint is the source breakpoint the debugger named for this stop, as
	// it was set; nil when it named none. Where several share an address only
	// one is named. Treat it as read-only.
	Breakpoint *Breakpoint
	// BreakpointsHere are all enabled source breakpoints bound to RIP, in no
	// particular order, whether or not their condition held.
	BreakpointsHere []Breakpoint
	// Backward is set when the program ran backward to this stop. GuardHit and
	// GuardsReleased then mean something else; see there.
	Backward bool
	// GuardHit is the change of a guarded stack slot at this stop, the first if
	// there were several; see its Unproven. StopReason need not say so: a breakpoint
	// can be at the same instruction. It is nil when the slot is known to be in use
	// for something else, though StopReason can then be "watchpoint-trigger".
	GuardHit *GuardHit
	// GuardsReleased are the guards removed at this stop because their function is
	// not running any more or, going backward, not yet.
	GuardsReleased []StackGuard
}

// ABIKind classifies a System V ABI violation found by the shadow call stack.
type ABIKind uint8

// ABIKind values.
const (
	ABIClobber        ABIKind = iota + 1 // a callee-saved register changed across a call
	ABIMisalignedCall                    // rsp was not 16-byte aligned at the call
)

// ABIViolation is one System V ABI finding tied to the call that caused it.
type ABIViolation struct {
	Kind     ABIKind
	CallAddr uint64 // address of the call instruction
	CallText string // its disassembly text, e.g. "call   0x401025 <helper>"
	Register string // ABIClobber: rbx, rbp, r12, r13, r14 or r15
	Before   uint64 // ABIClobber: value at the call
	After    uint64 // ABIClobber: value after the return
	RSP      uint64 // ABIMisalignedCall: rsp immediately before the call
	Message  string
}

// ABIReport is the ABI checker's verdict for one stop. Violations are the
// findings from the return (or crash) observed at that stop only, so a UI that
// logs them does not repeat earlier ones.
type ABIReport struct {
	Checked    bool           // false while the shadow call stack is invalid
	Reason     string         // why not checked, e.g. "shadow stack cleared by Continue"
	Violations []ABIViolation // findings from the return (or crash) observed at this stop
}

// Breakpoint is one source-line breakpoint, set at launch or through
// Engine.SetBreakpoints. It is comparable so engines can key state by it.
type Breakpoint struct {
	File        string // absolute path as compiled into the debug info
	Line        int    // 1-based source line
	Disabled    bool   // inserted but not armed (-d)
	Condition   string // GDB expression; "" stops every time
	IgnoreCount int    // hits to skip before the first stop (-i)
	LogMessage  string // non-empty: a logpoint that prints and keeps running
	// A non-zero TraceID makes this a trace: it reports the integer value of each
	// expression in TraceExprs as an EventTrace and keeps running. The
	// expressions, at most MaxTraceValues, are joined with newlines, which keeps
	// Breakpoint comparable. It excludes LogMessage.
	TraceID    uint32
	TraceExprs string
}

// BreakpointError is why SetBreakpoints could not set or remove one breakpoint.
type BreakpointError struct {
	Breakpoint Breakpoint
	Err        error
}

func (e *BreakpointError) Error() string {
	return fmt.Sprintf("%s:%d: %v", e.Breakpoint.File, e.Breakpoint.Line, e.Err)
}

// Unwrap returns the debugger's reason.
func (e *BreakpointError) Unwrap() error { return e.Err }

// LaunchSpec specifies the compiled binary, initial file:line breakpoints, and
// the optional runtime environment used to start a debug session.
type LaunchSpec struct {
	BinaryPath         string
	Breakpoints        []Breakpoint
	AddressBreakpoints []uint64 // optional initial address breakpoints, applied after entry stop
	Args               []string // optional command-line arguments passed to the debugged binary
	WorkDir            string   // optional working directory for the debugged binary
	TTY                string   // inferior terminal path for -inferior-tty-set; "" = GDB's own
	StdinPath          string   // absolute path of a file the program reads as stdin; "" = TTY
	Syntax             string   // "intel" or "att" for disassembly-flavor; "" = "att"
	StopAtMain         bool     // libc builds: temporary breakpoint at main + -exec-run instead of starti
	StopAtEntry        bool     // stop first at the ELF entry point, not in the loader of a dynamic program; ignored with StopAtMain or ReplayTrace
	RecordMaxInsns     int      // optional override for GDB `record full insn-number-max`; 0 = GDB default (200000)
	// ReplayTrace is an rr trace directory. When set, the engine serves it
	// with `rr replay` and attaches over the GDB remote protocol instead of
	// starting BinaryPath, which then only supplies symbols. Args, WorkDir,
	// StdinPath and RecordMaxInsns are ignored: the recording holds the run.
	ReplayTrace string
	// Machine boots BinaryPath, or the disk image built with it, in QEMU and
	// attaches over the GDB remote protocol. The session starts where the machine
	// starts the program. TTY is then the first serial port, and a machine without
	// one sends it as EventOutput. Args, WorkDir, StdinPath, StopAtMain and
	// RecordMaxInsns are ignored. It cannot be combined with ReplayTrace. The
	// folder of BinaryPath must be private: the engine puts a socket there.
	Machine *MachineSpec
	// InsnStart reports whether a file address starts an instruction. The engine
	// asks it when GDB finds no function there, as in a stripped binary; nil
	// refuses such addresses, except the ELF entry point. It may be called from
	// any goroutine and must not call back into the engine.
	InsnStart func(fileAddr uint64) bool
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
	// issued; the entry stop arrives as EventStopped. With ReplayTrace set it
	// attaches to an rr replay instead. The channel is closed
	// exactly once when the session ends (after EventExited, on Stop, or when
	// the debugger dies). ctx bounds startup only.
	Start(ctx context.Context, spec LaunchSpec) (<-chan Event, error)
	StepInstruction() error // ErrRunning while running, ErrNotActive with no session
	NextInstruction() error
	// StepOut returns to the current frame's caller via -exec-finish when frame
	// unwinding works, or via the single-step shadow call stack when unwinding
	// fails on frameless code. Returns an error when StepOut is unavailable.
	StepOut() error
	// RunToLocation sets a temporary breakpoint at bp and continues.
	RunToLocation(bp Breakpoint) error
	// RunToAddress validates addr is an instruction start, sets a temporary
	// breakpoint at *addr, and continues. Returns ErrMidInstruction otherwise.
	RunToAddress(addr uint64) error
	Continue() error
	// Interrupt is a no-op when already stopped. In an rr replay the stop
	// arrives at rr's next recorded event, which can be seconds later.
	Interrupt() error
	// EvalConsole executes a raw GDB console command via -interpreter-exec
	// console and refreshes the current stop snapshot when paused. While there
	// is a recording, a command that runs backward (reverse-continue, rsi)
	// fails like ReverseContinue, so that it cannot run past the start:
	// ErrNoHistory at the start, ErrRunning while the target runs.
	EvalConsole(cmd string) error
	ReadMemory(addr uint64, length int) ([]byte, error)
	// ReadMemoryRange reads length bytes starting at addr, preserving per-byte
	// Valid flags across unmapped gaps instead of failing the whole read.
	ReadMemoryRange(addr uint64, length int) (MemoryRegion, error)
	// EvalAddress evaluates a symbol or GDB address expression against the
	// stopped target.
	EvalAddress(expr string) (uint64, error)
	// CheckExpr reports why expr cannot be evaluated at the current stop, or
	// nil. Unlike EvalAddress, it never calls a function of the program: it
	// returns ErrMayCall instead. It does not refuse assignments.
	CheckExpr(expr string) error
	// SetBreakpoints makes the session's breakpoints equal bps, so the editor
	// can change them mid-session; it is allowed while the target runs. A
	// breakpoint that cannot be set or removed does not stop the others: the
	// failures come back joined, one *BreakpointError each, which reads
	// "file:line: reason".
	SetBreakpoints(bps []Breakpoint) error
	// BreakpointsAt is Snapshot.BreakpointsHere for addr as of now, for those
	// set since the snapshot was taken. It returns nil with no session.
	BreakpointsAt(addr uint64) []Breakpoint
	// SetAddressBreakpoints makes the session's instruction-address breakpoints
	// equal addrs. Every new address is validated against disassembled
	// instruction starts; mid-instruction addresses are refused with
	// ErrMidInstruction and never patched into the target.
	SetAddressBreakpoints(addrs []uint64) error
	// SetDisassemblyFlavor switches GDB's disassembly-flavor between "intel"
	// and "att" and re-publishes the current stop snapshot when paused.
	SetDisassemblyFlavor(syntax string) error
	// WriteRegister updates a general-purpose register (rax..r15) or eflags on
	// the stopped target and re-publishes the stop snapshot. Rejects rip/pc so
	// instruction-pointer changes always go through SetNextInstruction.
	// It, ToggleFlag, WriteMemory, SetNextInstruction and WriteSIMDLane fail
	// with ErrReplayReadOnly in an rr replay.
	WriteRegister(name string, value uint64) error
	// ToggleFlag flips one decoded architectural status flag bit (CF, PF, AF,
	// ZF, SF, DF, OF) in RFLAGS on the stopped target and re-publishes the stop
	// snapshot.
	ToggleFlag(name string) error
	// WriteMemory writes 1..64 bytes directly into the stopped target's address
	// space at addr (-data-write-memory-bytes).
	WriteMemory(addr uint64, data []byte) error
	// SetNextInstruction moves $pc to addr without resuming execution after
	// validating addr is an instruction start (ErrMidInstruction otherwise),
	// invalidating the shadow call stack and re-publishing the stop snapshot.
	SetNextInstruction(addr uint64) error
	// WriteSIMDLane writes one lane of a vector register (XMM/YMM/ZMM) on the
	// stopped target using the integer bit pattern for format and re-publishes
	// the stop snapshot.
	WriteSIMDLane(reg string, format string, lane int, value string) error
	// AddWatchpoint installs a typed hardware watchpoint, returning
	// ErrWatchpointLimit once all 4 x86-64 debug registers (DR0–DR3) are in use.
	// One with a Guard is removed by the engine when its function has returned
	// (Snapshot.GuardsReleased).
	AddWatchpoint(spec WatchpointSpec) (Watchpoint, error)
	// RemoveWatchpoint removes the active watchpoint with id.
	RemoveWatchpoint(id int) error
	// Watchpoints returns a snapshot of the session's active watchpoints.
	Watchpoints() []Watchpoint
	// SetSyscallCatch enables or disables persistent syscall catchpoints. It,
	// ContinueUntilSyscall and ContinueUntilExit fail with
	// errors.ErrUnsupported in an rr replay.
	SetSyscallCatch(enabled bool) error
	// ContinueUntilSyscall resumes execution until the next syscall entry/return.
	ContinueUntilSyscall() error
	// ContinueUntilExit resumes execution until the program is about to exit,
	// the last stop at which registers and memory are readable. That stop has a
	// Syscall with Phase "entry". A signal or a persistent syscall catchpoint
	// can stop it earlier. Fails with errors.ErrUnsupported where exits cannot
	// be caught.
	ContinueUntilExit() error
	// ContinueUntilCall sets temporary breakpoints at call instructions in the
	// current function and resumes execution.
	ContinueUntilCall() error
	// SetRecording enables or disables GDB `record full` execution logging for
	// live reverse stepping. An rr replay is already a complete recording and
	// returns an error.
	SetRecording(enabled bool) error
	// ReverseStepInstruction steps backward by one executed machine instruction
	// (-exec-step-instruction --reverse). Returns ErrNoHistory at history start.
	ReverseStepInstruction() error
	// ReverseNextInstruction steps backward over a call instruction
	// (-exec-next-instruction --reverse). Returns ErrNoHistory at history start.
	ReverseNextInstruction() error
	// ReverseContinue resumes execution backward until a breakpoint, signal, or
	// the start of recorded history (-exec-continue --reverse).
	ReverseContinue() error
	Stop() // idempotent; kills the debugger and closes the channel
}
