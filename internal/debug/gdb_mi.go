package debug

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

const (
	minReadMemoryLen = 1
	maxReadMemoryLen = 4096

	eventBuffer    = 64
	commandTimeout = 5 * time.Second // every MI command issued after startup
	stopWait       = 2 * time.Second // how long Stop waits for a session to wind down
)

var displayRegOrder = []string{
	"rax", "rbx", "rcx", "rdx",
	"rsi", "rdi", "rbp", "rsp",
	"r8", "r9", "r10", "r11",
	"r12", "r13", "r14", "r15",
	"rip",
}

var flagDefs = []struct {
	name string
	bit  uint
}{
	{"CF", 0},
	{"PF", 2},
	{"AF", 4},
	{"ZF", 6},
	{"SF", 7},
	{"DF", 10},
	{"OF", 11},
}

// gdbSession is one live GDB subprocess. Its event worker (runEvents) owns
// teardown: it is the only goroutine that reaps GDB and closes events, so the
// channel is closed exactly once and only after GDB has been reaped.
type gdbSession struct {
	cmd    *exec.Cmd
	stdin  io.Closer
	stdout *os.File
	conn   *miConn

	// launcher is the script the program starts through; nil in a replay. The
	// console's run needs it open for the whole session.
	launcher *os.File

	events   chan Event
	dead     chan struct{} // closed by kill; unblocks emitters and marks the session as going away
	deadOnce sync.Once
	finished chan struct{} // closed right after events

	// running is claimed by an exec command before it is sent, not when GDB
	// answers ^running: the worker may already have handled the matching
	// *stopped by then, and a late claim would wedge the flag at true.
	running atomic.Bool
	ended   atomic.Bool // the target exited; further commands fail with ErrNotActive

	emitMu       sync.RWMutex // excludes close(events) from in-flight emits
	eventsClosed bool

	killMu  sync.Mutex
	reaping bool // set before Wait so no later kill can hit a reused pid

	// editMu is held by whatever uses the stopped program and publishes the same
	// stop again: an edit (register, flag, SIMD lane, memory, PC), a console
	// command, a new disassembly flavor. A resume takes it to claim running, and so
	// waits for them. Interrupt does not need it.
	editMu sync.Mutex

	// gatherMu guards the register state and disassembly cache: both the worker
	// and an exec command that GDB rejected gather snapshots.
	gatherMu          sync.Mutex
	regNames          []string
	regNamesRefreshed bool
	prevRegs          map[string]uint64
	prevFlag          uint64
	prevSIMD          map[string][]byte
	hasPrev           bool
	lastBaseRegs      map[string]uint64
	lastBaseFlag      uint64
	lastBaseSIMD      map[string][]byte
	lastBaseHasPrev   bool
	lastStop          string // the last *stopped record, reused to re-gather after a rejected command
	flavor            string // "intel" or "att"
	knownInsns        map[uint64]DisasmLine
	lastDisasm        []DisasmLine
	lastRIP           uint64
	lastRSP           uint64
	lastCalleeSaved   [6]uint64 // callee-saved registers at the last stop, for the ABI checker
	shadow            shadowStack
	frames            frameMemory
	lastStepOut       StepOutState
	lastGuardHit      *GuardHit // of the last stop, which was at guardHitRIP
	guardHitRIP       uint64
	syms              *elfSymbols
	insnStart         func(fileAddr uint64) bool // LaunchSpec.InsnStart; may be nil
	pendingAddrBPs    []uint64
	addrBPsApplied    bool

	// bpMu serializes breakpoint updates; bpNums maps each source breakpoint set
	// in GDB to its GDB number, bpAddrs to the addresses it is bound to, and addrBPNums
	// maps each validated instruction-address breakpoint to its GDB number.
	bpMu            sync.Mutex
	bpNums          map[Breakpoint]string
	bpAddrs         map[Breakpoint][]uint64
	logpoints       map[string]Breakpoint // GDB number -> logpoint or trace, for failure recovery
	unreported      Event                 // breakpoints lockBPs removed since the last EventBreakpointsDeleted
	tracesOff       map[string]bool       // GDB numbers of the traces setTraces disabled
	addrBPNums      map[uint64]string
	watchpoints     []Watchpoint
	nextWatchID     int
	softWatches     string // GDB numbers that fitWatchpoints made software watchpoints
	syscallCatchNum string
	tempBPs         []string // set for one resume and deleted at the stop that ends it
	exitCatchNums   []string // those of tempBPs that ContinueUntilExit set

	exiting map[string]bool // threads let past their exit call, as "pid.thread"; only runEvents uses it

	// stopAtEntry is set until the first stop of a LaunchSpec.StopAtEntry session,
	// and entryBP is the breakpoint runToEntry then set. Only runEvents uses them.
	stopAtEntry bool
	entryBP     string

	// recordMu guards synchronous MI notify fields captured by onRecord before
	// command result waiters wake up, and the execution-recording state below.
	// Every critical section is a short field access that takes no other lock.
	recordMu      sync.Mutex
	lastCreatedBP string
	deletedBPs    []string // numbers that lockBPs has yet to take out of the tables
	inferiorPID   atomic.Int64
	sawWatchLimit atomic.Bool
	sawStop       atomic.Bool // GDB reported a stop since runExec or EvalConsole last sent a command
	// synthStop is set while a stop synthesized after a failed logpoint is the
	// latest one, so a real *stopped for the same pause is not published twice.
	synthStop atomic.Bool
	// ownStop receives the next stop record, which is then not published, while
	// runToTemp runs the program.
	ownStop atomic.Pointer[chan string]
	// counted is the counted step being run, or nil.
	counted atomic.Pointer[countedStep]

	recordMaxInsns  int // LaunchSpec.RecordMaxInsns; 0 selects GDB's default
	recordMode      RecordMode
	recordLogged    int
	recordMax       int
	recordMsg       string
	atHistoryStart  bool // reverse execution is parked at the oldest recorded instruction
	lastExecReverse bool // the in-flight or last exec command runs backward
	lastExecSingle  bool // the last exec was one forward instruction, so the stop's flag delta is that instruction's
	capturing       bool // handleRecord is collecting a command's console output
	captured        strings.Builder
	recordUnsupMsg  string // GDB's text for the last unrecordable instruction

	sawNoHistoryText atomic.Bool // start-of-history stream text seen (GDB 12–13 lack reason="no-history")
	sawRecordUnsup   atomic.Bool
	sawRecordExit    atomic.Bool  // GDB stopped at the recorded program's exit system call
	gdbVersion       atomic.Int64 // see gdbMajor; 0 until read

	lastInsnText string   // instruction at the previous stop; guarded by gatherMu
	lastInsnCall bool     // it is a call; guarded by gatherMu
	lastSnap     Snapshot // last gathered snapshot, replayed when GDB cannot be read; guarded by gatherMu

	// wedged is set when GDB cannot resume after it refused to record an
	// instruction (see publishRecordStop), so exec commands ask for a restart.
	wedged atomic.Bool

	// Replay sessions (LaunchSpec.ReplayTrace). replay and stopAtMain never
	// change. startRegs and startCond describe the start of the recording, written
	// by Start before it closes startKnown; atHistoryEnd is guarded by recordMu.
	replay       bool
	stopAtMain   bool
	startKnown   chan struct{}
	startRegs    map[string]uint64 // displayRegOrder names and "eflags"
	startCond    string            // GDB condition that holds only at the start
	startPos     replayPos         // of the first instruction; set with startRegs
	endPos       replayPos         // of the end, once a stop has asked for it; guarded by gatherMu
	startGuard   string            // GDB number of guardStart's breakpoint, "" if unset; guarded by bpMu
	atHistoryEnd bool

	// The process that serves the target, `rr replay` or QEMU; nil for a program
	// that GDB runs itself. startServer sets the first four.
	server       *exec.Cmd  // guarded by killMu until reaping
	serverPipes  []*os.File // read ends of its output, drained by serverIO
	serverIO     sync.WaitGroup
	serverGone   chan struct{}          // closed once it has closed its output
	serverReaped bool                   // guarded by killMu
	serverQuit   atomic.Bool            // it ended by itself, and runEvents has to say so
	serverLine   atomic.Pointer[string] // the last line QEMU wrote to stderr

	// Machine sessions (LaunchSpec.Machine). machineDir never changes.
	// machineStart is where the machine starts the program, and 0 once it has;
	// only runEvents uses it.
	machineDir   string // the build folder; "" for every other session
	machineStart uint64
	lines        lineTable   // of the binary, read at the start
	shutDown     atomic.Bool // the machine has reset or powered off
	saidLogpoint atomic.Bool // basedLogpointNote has been printed
	qmp          net.Conn    // QEMU's control protocol, set before server
	qmpReader    *bufio.Reader
	qmpLine      string // the part read of a line that was late
	qmpID        int    // of the last question
}

func (s *gdbSession) isDead() bool {
	select {
	case <-s.dead:
		return true
	default:
		return false
	}
}

// kill terminates GDB without waiting. Closing stdin unblocks a command whose
// write would otherwise block; the worker then sees EOF and tears down.
func (s *gdbSession) kill() {
	s.deadOnce.Do(func() { close(s.dead) })
	s.killMu.Lock()
	if !s.reaping {
		killProcessGroup(s.cmd)
		if !s.serverReaped {
			killProcessGroup(s.server)
		}
	}
	s.killMu.Unlock()
	_ = s.stdin.Close()
}

// shutdown kills the session and waits, bounded, for the worker to reap GDB
// and close the event channel.
func (s *gdbSession) shutdown() {
	s.kill()
	select {
	case <-s.finished:
	case <-time.After(stopWait):
	}
}

// emit delivers ev unless the session is being torn down.
func (s *gdbSession) emit(ev Event) {
	s.emitMu.RLock()
	defer s.emitMu.RUnlock()
	if s.eventsClosed {
		return
	}
	select {
	case s.events <- ev:
	case <-s.dead:
	}
}

// GDBEngine implements Engine by driving GNU GDB over its MI3 machine
// interface. All exported methods are safe for concurrent use; Stop ends a
// session in any state, including during Start.
type GDBEngine struct {
	sessMu sync.Mutex
	sess   *gdbSession
}

var _ Engine = (*GDBEngine)(nil)

// NewGDBEngine constructs an idle GDB/MI3 engine ready to launch a session.
func NewGDBEngine() *GDBEngine {
	return &GDBEngine{}
}

// Available reports whether gdb is installed on PATH.
func (*GDBEngine) Available() bool {
	_, err := exec.LookPath("gdb")
	return err == nil
}

func (e *GDBEngine) currentSession() *gdbSession {
	e.sessMu.Lock()
	s := e.sess
	e.sessMu.Unlock()
	return s
}

func (e *GDBEngine) clearSession(s *gdbSession) {
	e.sessMu.Lock()
	if e.sess == s {
		e.sess = nil
	}
	e.sessMu.Unlock()
}

// Start launches gdb in MI3 mode for spec.BinaryPath, applies the startup
// settings and spec.Breakpoints, and issues the entry command (starti, or a
// temporary breakpoint at main plus -exec-run for libc builds). The entry stop
// arrives on the returned channel as EventStopped.
//
// ctx bounds startup only; canceling it after Start returns does not end the
// session (call Stop). A previous session is stopped first.
func (e *GDBEngine) Start(ctx context.Context, spec LaunchSpec) (<-chan Event, error) {
	if spec.BinaryPath == "" {
		return nil, errors.New("binary path is empty")
	}
	// A relative path would be read against WorkDir once GDB runs there.
	abs, err := filepath.Abs(spec.BinaryPath)
	if err != nil {
		return nil, fmt.Errorf("resolve binary path: %w", err)
	}
	// Pin the directory: retargeting a symlink in it must not change what a
	// restart runs. The last component stays as typed, as argv[0] shows it.
	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return nil, fmt.Errorf("resolve binary path: %w", err)
	}
	spec.BinaryPath = filepath.Join(dir, filepath.Base(abs))
	replay := spec.ReplayTrace != ""
	if replay && spec.Machine != nil {
		return nil, errors.New("an rr recording cannot run on an emulated machine")
	}
	var rrPath, rrTTY string
	if replay {
		var err error
		if rrPath, err = findReplay(spec.ReplayTrace); err != nil {
			return nil, err
		}
		// The recording holds the run, and rr rather than GDB owns the output.
		rrTTY = spec.TTY
		spec.TTY, spec.WorkDir, spec.StdinPath, spec.Args, spec.RecordMaxInsns = "", "", "", nil, 0
	}
	var qemu, serial string
	var start uint64
	if spec.Machine != nil {
		if qemu, err = exec.LookPath(QEMU); err != nil {
			return nil, errors.New(QEMU + " not found on PATH")
		}
		if start, err = machineEntry(*spec.Machine, spec.BinaryPath); err != nil {
			return nil, err
		}
		serial = spec.TTY
		spec.TTY, spec.WorkDir, spec.StdinPath, spec.Args, spec.RecordMaxInsns = "", "", "", nil, 0
		spec.StopAtMain, spec.StopAtEntry = false, true
	}
	local := !replay && spec.Machine == nil // GDB runs the program itself
	if strings.ContainsAny(spec.WorkDir, "\x00\n\r") {
		return nil, errors.New("working directory contains unsupported control character (NUL/CR/LF)")
	}
	var script string
	if local {
		if script, err = launcherScript(spec.BinaryPath, spec.Args, spec.StdinPath); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	e.Stop()

	cmd := exec.Command("gdb", "--interpreter=mi3", "--quiet", "--nx", "--", spec.BinaryPath)
	configureProcessGroup(cmd)
	shell := "/bin/sh"
	var launcher *os.File
	if spec.Machine != nil {
		cmd.Dir = dir // where its socket is
	}
	if local {
		if launcher, shell, err = writeLauncher(script); err != nil {
			return nil, fmt.Errorf("write the program launcher: %w", err)
		}
	}
	// The session takes the launcher over; until then every return closes it.
	owned := false
	defer func() {
		if !owned {
			_ = launcher.Close()
		}
	}()
	var restoreShell string
	cmd.Env, restoreShell = pinShell(os.Environ(), shell)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("gdb stdin pipe: %w", err)
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("gdb stdout pipe: %w", err)
	}
	cmd.Stdout = pw
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = pr.Close()
		_ = pw.Close()
		return nil, fmt.Errorf("start gdb: %w", err)
	}
	// Close the parent's copy of the write end so reading pr observes EOF as
	// soon as GDB (and its tracee) exits.
	_ = pw.Close()

	flavor := "att"
	if spec.Syntax == "intel" {
		flavor = "intel"
	}
	s := &gdbSession{
		cmd:            cmd,
		launcher:       launcher,
		stdin:          stdin,
		stdout:         pr,
		conn:           newMIConn(pr, stdin),
		events:         make(chan Event, eventBuffer),
		dead:           make(chan struct{}),
		finished:       make(chan struct{}),
		prevRegs:       make(map[string]uint64),
		flavor:         flavor,
		knownInsns:     make(map[uint64]DisasmLine),
		shadow:         shadowStack{valid: true},
		frames:         frameMemory{budget: unwindBudget},
		syms:           loadELFSymbols(spec.BinaryPath),
		insnStart:      spec.InsnStart,
		pendingAddrBPs: slices.Clone(spec.AddressBreakpoints),
		bpNums:         make(map[Breakpoint]string),
		bpAddrs:        make(map[Breakpoint][]uint64),
		logpoints:      make(map[string]Breakpoint),
		tracesOff:      make(map[string]bool),
		addrBPNums:     make(map[uint64]string),

		recordMaxInsns: spec.RecordMaxInsns,
		recordMax:      defaultRecordMaxInsns,

		stopAtEntry: spec.StopAtEntry && !spec.StopAtMain && !replay,
	}
	if spec.RecordMaxInsns > 0 {
		s.recordMax = spec.RecordMaxInsns
	}
	if replay {
		s.replay, s.stopAtMain, s.startKnown = true, spec.StopAtMain, make(chan struct{})
		s.recordMode, s.recordMax = RecordReplay, 0
	}
	if spec.Machine != nil {
		s.machineDir, s.machineStart = dir, start
		s.lines = loadLineTable(spec.BinaryPath)
	}
	s.conn.setOnRecord(s.handleRecord)
	// Publish before the first command so a concurrent Stop can end startup.
	e.sessMu.Lock()
	prev := e.sess
	e.sess = s
	e.sessMu.Unlock()
	if prev != nil {
		prev.shutdown()
	}
	go e.runEvents(s)
	owned = true // teardown closes it

	fail := func(err error) (<-chan Event, error) {
		stopped := s.isDead()
		s.shutdown()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if stopped {
			return nil, ErrNotActive
		}
		return nil, err
	}
	run := func(mi string) error {
		_, err := s.conn.command(ctx, mi)
		return err
	}

	regRec, err := s.conn.command(ctx, "-data-list-register-names")
	if err != nil {
		return fail(fmt.Errorf("list register names: %w", err))
	}
	s.gatherMu.Lock()
	s.regNames = parseQuotedList(regRec.Line)
	s.gatherMu.Unlock()

	setup := startupCommands(spec)
	if local {
		// The launcher is only run when GDB starts the program through SHELL.
		setup = append(setup, "-gdb-set startup-with-shell on")
	} else {
		setup = append(setup, "-gdb-set sysroot /")
		restoreShell = "" // GDB does not start the program
	}
	for _, mi := range setup {
		if err := run(mi); err != nil && !optionalStartup(mi) {
			return fail(fmt.Errorf("gdb setup %q: %w", mi, err))
		}
	}

	if restoreShell != "" {
		if err := run(restoreShell); err != nil {
			return fail(fmt.Errorf("restore SHELL for the program: %w", err))
		}
	}

	// A bad breakpoint must not keep the program from starting.
	if err := s.setBreakpoints(ctx, spec.Breakpoints); err != nil {
		s.emit(Event{Kind: EventOutput, Text: breakpointWarning(err)})
	}

	if spec.WorkDir != "" {
		if err := run("-environment-cd " + miQuote(spec.WorkDir)); err != nil {
			return fail(fmt.Errorf("set working directory: %w", err))
		}
	}
	if replay {
		if err := s.attachReplay(ctx, rrPath, spec.ReplayTrace, rrTTY); err != nil {
			return fail(err)
		}
		return s.events, nil
	}
	if spec.Machine != nil {
		if err := s.attachMachine(ctx, qemu, spec, serial); err != nil {
			return fail(err)
		}
		return s.events, nil
	}

	entry := entryCommands(spec)
	for _, mi := range entry[:len(entry)-1] {
		if err := run(mi); err != nil {
			return fail(fmt.Errorf("gdb entry %q: %w", mi, err))
		}
	}
	s.running.Store(true)
	if err := run(entry[len(entry)-1]); err != nil {
		return fail(fmt.Errorf("gdb entry %q: %w", entry[len(entry)-1], err))
	}
	return s.events, nil
}

// runEvents turns GDB's asynchronous records into Events until the stream
// ends, then tears the session down.
func (e *GDBEngine) runEvents(s *gdbSession) {
	defer e.teardown(s)
	attachStop := s.replay // the first *stopped of a replay is the attach itself
	var trace traceReader
	var notice string // what GDB says about a signal that stops a machine, held until the stop
	for {
		rec, ok := s.conn.next()
		if !ok {
			s.reportServerExit()
			return
		}
		switch rec.Kind {
		case '~', '@', '&':
			if rec.Kind == '~' && trace.owns(rec.Text) {
				if hit, ok := trace.take(rec.Text); ok {
					s.emit(Event{Kind: EventTrace, Trace: hit})
				}
				continue
			}
			if rec.Kind == '&' {
				trace.drop() // the error that cut a row short, if there was one
			}
			if rec.Kind == '~' && s.machineDir != "" && (notice != "" || isSignalNotice(rec.Text)) {
				notice += rec.Text
				continue
			}
			s.emit(Event{Kind: EventOutput, Text: s.hideStartGuard(rec.Text)})
			if rec.Kind == '&' && !s.recoverSilentRefusal() {
				s.recoverFailedLogpoint(rec.Text)
			}
		case '^':
			if rec.Class == "error" {
				msg := extractField(rec.Line, "msg")
				if msg != "" {
					s.emit(Event{Kind: EventOutput, Text: msg + "\n"})
				}
				// mi-async reports an instruction it cannot record after ^running.
				byRecord := s.claimRecordStop()
				if s.running.Load() && !s.ended.Load() {
					s.gatherMu.Lock()
					last := s.lastStop
					s.gatherMu.Unlock()
					if s.counted.Load() != nil { // it has moved on since
						last = s.hereRecord(last)
					}
					switch {
					case last == "":
						s.running.Store(false)
					case byRecord:
						s.republishAfterRecordFailure()
					default:
						s.publishStop(last, true)
					}
				}
			}
		case '=':
			switch rec.Class {
			case "breakpoint-modified":
				s.handleBreakpointModified(rec.Line)
			case "breakpoint-deleted":
				s.reportDeletedBPs()
			}
		case '*':
			switch rec.Class {
			case "running":
				s.synthStop.Store(false)
				s.running.Store(true)
				// A counted step is one resume, however it is run.
				if c := s.counted.Load(); c == nil || !c.resumed.Swap(true) {
					s.emit(Event{Kind: EventRunning})
				}
			case "stopped":
				if notice != "" {
					c := s.counted.Load()
					if extractField(rec.Line, "signal-name") != "SIGINT" || c == nil || c.cancelled.Load() {
						s.emit(Event{Kind: EventOutput, Text: notice})
					} // else it is the interrupt of changeStops
					notice = ""
				}
				if attachStop {
					attachStop = false
					// The start position must be read before anyone can act.
					select {
					case <-s.startKnown:
					case <-s.dead:
						return
					}
					if s.stopAtMain {
						continue
					}
				}
				if ev, ok := exitEvent(rec.Line); ok {
					s.ended.Store(true)
					s.running.Store(false)
					s.emit(ev)
					ctx, cancel := context.WithTimeout(context.Background(), stopWait)
					_, _ = s.conn.command(ctx, "-gdb-exit")
					cancel()
					return
				}
				// Before anything that waits for a stop of its own takes it.
				if s.isShutdownStop(rec.Line) {
					if s.machineShutdown(rec.Line) {
						return
					}
					continue
				}
				if s.synthStop.Swap(false) {
					continue // already published as a logpoint-error stop
				}
				if s.passThreadExit(rec.Line) || s.takeOwnStop(rec.Line) {
					continue
				}
				line := rec.Line
				if extractField(line, "signal-name") == "0" && s.claimRecordStop() {
					line = recordStopLine(line)
				}
				if s.stopAtEntry {
					s.stopAtEntry = false
					if s.runToEntry(line) {
						continue
					}
				} else if s.atEntryBP(line) {
					_, frame, _ := strings.Cut(line, "frame=")
					line = `*stopped,signal-name="0",frame=` + frame // as starti reports it
				}
				s.publishStop(line, false)
			}
		}
	}
}

// atEntryBP reports whether line is the stop runToEntry asked for. A machine is
// known by the address too, and only once: GDB names a breakpoint of the user's
// there instead, and the program can come back.
func (s *gdbSession) atEntryBP(line string) bool {
	if s.machineStart != 0 {
		at, _ := parseHexUint64(extractField(line, "addr"))
		if at != s.machineStart {
			return false
		}
		s.machineStart = 0
		return true
	}
	return s.machineDir == "" && s.entryBP != "" && extractField(line, "bkptno") == s.entryBP
}

// runToEntry resumes a program that stoppedLine reports in the dynamic loader,
// to stop at its entry point. It reports false when the program is there
// already, as a static one is, or cannot be sent there.
func (s *gdbSession) runToEntry(stoppedLine string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	entry, err := s.machineStart, error(nil)
	if s.machineDir == "" {
		entry, err = readAuxvEntry(s.ensureInferiorPID(ctx))
	}
	if err == nil {
		if at, _ := parseHexUint64(extractField(stoppedLine, "addr")); at == entry {
			return false
		}
		var rec miRecord
		if rec, err = s.conn.command(ctx, fmt.Sprintf("-break-insert -t *0x%x", entry)); err == nil {
			s.entryBP = extractField(rec.Line, "number")
			if _, err = s.conn.command(ctx, "-exec-continue"); err == nil {
				return true
			}
		}
	}
	s.emit(Event{Kind: EventOutput, Text: fmt.Sprintf("stopped in the program loader, not at the entry point: %v\n", err)})
	return false
}

// recoverFailedLogpoint handles a GDB log-stream record that arrives while the
// target is believed to run. A logpoint whose argument fails to evaluate at
// hit time pauses the thread without any *stopped record, so the session
// would wait forever. If -thread-info shows the thread stopped, it publishes a
// "logpoint-error" stop at the logpoint so the user can inspect and Continue.
func (s *gdbSession) recoverFailedLogpoint(text string) {
	if !s.running.Load() || s.ended.Load() || s.counted.Load() != nil && s.ownStop.Load() == nil {
		return // between two batches of a counted step the thread is stopped anyway
	}
	s.lockBPs()
	n := len(s.logpoints)
	s.bpMu.Unlock()
	if n == 0 {
		return
	}
	info, err := s.threadInfo()
	if err != nil || s.conn.hasPendingStop() {
		return
	}
	line, ok := threadStopRecord(info, "logpoint-error", s.isLogpointAddr)
	if !ok || !s.running.Load() {
		return
	}
	addr, _ := parseHexUint64(extractField(line, "addr"))
	// GDB does not select the thread, and cannot read the registers of one that runs.
	if id := extractField(line, "thread-id"); id != extractField(info, "current-thread-id") {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		_, err := s.conn.command(ctx, "-thread-select "+id)
		cancel()
		if err != nil {
			return
		}
	}
	s.synthStop.Store(true)
	s.emit(Event{Kind: EventOutput, Text: "logpoint failed: " + strings.TrimSpace(text) + "; program paused at the logpoint\n"})
	s.reportFailedTraces(addr)
	if !s.takeOwnStop(line) {
		s.publishStop(line, false)
	}
}

// reportFailedTraces emits a hit for each trace at addr that GDB could not
// print. The error GDB logged does not say which logpoint on the line failed, so
// the expressions are evaluated again; a trace whose values can all be read is
// not the one.
func (s *gdbSession) reportFailedTraces(addr uint64) {
	var traces []Breakpoint
	s.lockBPs()
	for _, bp := range s.logpoints {
		if bp.TraceID != 0 && slices.Contains(s.bpAddrs[bp], addr) {
			traces = append(traces, bp)
		}
	}
	s.bpMu.Unlock()
	for _, bp := range traces {
		hit := TraceHit{ID: bp.TraceID}
		for expr := range strings.SplitSeq(bp.TraceExprs, "\n") {
			ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
			rec, err := s.conn.command(ctx, "-data-evaluate-expression "+miQuote(traceExpr(expr)))
			cancel()
			if err == nil {
				var v uint64
				if v, err = strconv.ParseUint(extractField(rec.Line, "value"), 0, 64); err == nil {
					hit.Values = append(hit.Values, v)
					continue
				}
			}
			if !strings.Contains(err.Error(), "Cannot access memory") {
				hit.Values, hit.Err = nil, err.Error()
			}
			s.emit(Event{Kind: EventTrace, Trace: hit})
			break
		}
	}
}

// isLogpointAddr reports whether addr matches a resolved enabled logpoint,
// or true when any enabled logpoint's address is not yet known.
func (s *gdbSession) isLogpointAddr(addr uint64) bool {
	s.lockBPs()
	defer s.bpMu.Unlock()
	if len(s.logpoints) == 0 {
		return false
	}
	anyUnknown := false
	for _, bp := range s.logpoints {
		at := s.bpAddrs[bp]
		if len(at) == 0 {
			anyUnknown = true
			continue
		}
		if slices.Contains(at, addr) {
			return true
		}
	}
	return anyUnknown
}

// threadInfo returns GDB's answer to -thread-info, which it gives even while the
// program runs.
func (s *gdbSession) threadInfo() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, "-thread-info")
	return rec.Line, err
}

// threadStopRecord builds a *stopped record with the given reason from a
// -thread-info result, for the stopped thread whose address at accepts (nil
// accepts all), GDB's current thread first. It reports false when there is none.
func threadStopRecord(threadInfo, reason string, at func(addr uint64) bool) (line string, ok bool) {
	list, _ := extractMIList(threadInfo, "threads")
	current := extractField(threadInfo, "current-thread-id")
	for _, thread := range extractMITuples(list) {
		_, frame, found := strings.Cut(thread, "frame=")
		tuples := extractMITuples(frame)
		if !found || len(tuples) == 0 || extractField(thread, "state") != "stopped" {
			continue
		}
		addr, _ := parseHexUint64(extractField(tuples[0], "addr"))
		if at != nil && !at(addr) {
			continue
		}
		id := extractField(thread, "id")
		if line == "" || id == current {
			line = fmt.Sprintf(`*stopped,reason="%s",frame={%s},thread-id="%s"`, reason, tuples[0], id)
		}
	}
	return line, line != ""
}

// teardown kills and reaps GDB, then closes the event channel. Reaping first
// means a closed channel guarantees no GDB child is left behind.
func (e *GDBEngine) teardown(s *gdbSession) {
	s.deadOnce.Do(func() { close(s.dead) })
	s.killMu.Lock()
	killProcessGroup(s.cmd) // the unreaped zombie still holds the pid, so this cannot hit a reused one
	if !s.serverReaped {
		killProcessGroup(s.server)
	}
	s.reaping = true
	s.killMu.Unlock()
	_ = s.stdin.Close()
	_ = s.cmd.Wait()
	_ = s.launcher.Close() // an error for a replay or a machine, which have none
	_ = s.stdout.Close()
	if s.server != nil {
		if !s.serverReaped {
			_ = s.server.Wait()
		}
		for _, f := range s.serverPipes {
			_ = f.Close()
		}
		if s.qmp != nil {
			_ = s.qmp.Close()
		}
		s.serverIO.Wait()
	}
	e.clearSession(s)

	s.emitMu.Lock()
	s.eventsClosed = true
	close(s.events)
	s.emitMu.Unlock()
	close(s.finished)
}

// publishStop gathers the CPU state for a *stopped record, marks the target
// stopped, and emits EventStopped. running is cleared only after the gather
// so a new exec command cannot resume the target mid-read. When preserveDelta
// is true (e.g. disassembly flavor switch or read-only console command),
// unchanged registers retain the previous step's Changed/PrevValue markers.
func (s *gdbSession) publishStop(stoppedLine string, preserveDelta bool) {
	s.publishStopAs(stoppedLine, preserveDelta, false)
}

// lockStopped locks editMu if the program is stopped, which it then stays until
// the caller unlocks it.
func (s *gdbSession) lockStopped() error {
	s.editMu.Lock()
	if s.running.Load() {
		s.editMu.Unlock()
		return ErrRunning
	}
	return nil
}

// republishEdit re-gathers the CPU state after a user edit (register, flag,
// SIMD lane, memory) while the target stays stopped. It reuses the original
// *stopped record so signal, syscall and crash context survive, and marks the
// snapshot "refresh" so the app does not log the stop again.
func (s *gdbSession) republishEdit(preserveDelta bool) {
	s.gatherMu.Lock()
	last := s.lastStop
	s.gatherMu.Unlock()
	if last == "" || s.running.Load() || s.ended.Load() {
		return
	}
	s.publishStopAs(last, preserveDelta, true)
}

// publishStopAs is publishStop with an option to report the stop as a
// "refresh" of the previous one rather than a new stop.
func (s *gdbSession) publishStopAs(stoppedLine string, preserveDelta, refresh bool) {
	s.abandonOwnStop()
	snap, err := s.snapshot(stoppedLine, preserveDelta)
	// By now GDB has said which of them the stop deleted.
	s.clearTempBPs(context.Background())
	if refresh {
		snap.StopReason = "refresh"
	}
	if err == nil {
		s.checkGuards(&snap, stoppedLine, preserveDelta || refresh)
	}

	// Apply initial address breakpoints after the entry stop's disassembly so
	// PIE addresses are relocated and validated against instruction starts.
	s.gatherMu.Lock()
	var pending []uint64
	if !s.addrBPsApplied {
		s.addrBPsApplied = true
		pending = s.pendingAddrBPs
		s.pendingAddrBPs = nil
	}
	s.gatherMu.Unlock()
	if len(pending) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		bpErr := s.setAddressBreakpoints(ctx, pending)
		cancel()
		if bpErr != nil {
			s.emit(Event{Kind: EventOutput, Text: breakpointWarning(bpErr)})
		}
		snap.BreakpointAddrs = s.breakpointAddrs()
	}

	s.running.Store(false)
	if err != nil {
		if s.isDead() {
			return
		}
		s.emit(Event{Kind: EventOutput, Text: fmt.Sprintf("read CPU state: %v\n", err)})
	}
	s.emit(Event{Kind: EventStopped, Snapshot: snap})
}

// exitEvent reports whether a *stopped record means the target process ended
// and builds the matching EventExited.
func exitEvent(stoppedLine string) (Event, bool) {
	reason := extractField(stoppedLine, "reason")
	if !strings.HasPrefix(reason, "exited") {
		return Event{}, false
	}
	ev := Event{Kind: EventExited}
	if reason == "exited-signalled" {
		ev.ExitCode = -1
		ev.Text = extractField(stoppedLine, "signal-name")
		return ev, true
	}
	// GDB MI encodes exit-code in octal (e.g. "017" -> 15).
	if v, err := strconv.ParseInt(extractField(stoppedLine, "exit-code"), 0, 64); err == nil {
		ev.ExitCode = int(v)
	}
	return ev, true
}

// StepInstruction advances the target by a single machine instruction, stepping
// into function calls (-exec-step-instruction).
func (e *GDBEngine) StepInstruction() error {
	return e.stepInstruction("-exec-step-instruction", false)
}

// stepInstruction arms the shadow stack for a call at the current stop, then
// issues mi. over is true when mi runs a called function to completion.
func (e *GDBEngine) stepInstruction(mi string, over bool) error {
	return e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		s.gatherMu.Lock()
		s.shadow.armBeforeStep(s.lastDisasm, s.lastRIP, s.lastRSP, s.lastCalleeSaved, over)
		s.gatherMu.Unlock()
		return mi, "", nil
	})
}

// NextInstruction advances the target by a single machine instruction, stepping
// over function calls and all repetitions of a string instruction. It sends
// -exec-next-instruction only for a call (see nextMI).
func (e *GDBEngine) NextInstruction() error {
	return e.stepInstruction("-exec-next-instruction", true)
}

// StepOut returns to the current frame's caller using -exec-finish when GDB
// can unwind, or a temporary breakpoint at the shadow call stack's verified
// return address for frameless callees.
func (e *GDBEngine) StepOut() error {
	return e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		s.gatherMu.Lock()
		st, rsp := s.lastStepOut, s.lastRSP
		if n := len(s.shadow.frames); n > 0 {
			s.shadow.frames[n-1].over = true
		}
		s.gatherMu.Unlock()

		switch st.Method {
		case StepOutFinish:
			insn := s.insnAtStop()
			if s.replay || !isFlagInsn(mnemonicOf(insn.Text)) {
				return "-exec-finish", "", nil
			}
			// GDB would single-step it. The condition skips returns of deeper calls.
			num, err := s.tempBreak(fmt.Sprintf("-c \"$rsp > 0x%x\" *0x%x", rsp, st.ReturnAddr))
			return "-exec-continue", num, err
		case StepOutShadow:
			// A deeper call of a recursive function returns there first.
			num, err := s.tempBreak(fmt.Sprintf("-c \"$rsp > 0x%x\" *0x%x", st.entryRSP, st.ReturnAddr))
			return "-exec-continue", num, err
		default:
			reason := st.Reason
			if reason == "" {
				reason = "no caller frame available"
			}
			return "", "", fmt.Errorf("step out unavailable: %s", reason)
		}
	})
}

// tempBreak sets a temporary breakpoint for StepOut and returns its number.
func (s *gdbSession) tempBreak(args string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, "-break-insert -t "+args)
	if err != nil {
		return "", fmt.Errorf("step out temporary breakpoint: %w", err)
	}
	return extractField(rec.Line, "number"), nil
}

// RunToLocation sets a temporary breakpoint at bp and resumes execution.
func (e *GDBEngine) RunToLocation(bp Breakpoint) error {
	if bp.File == "" || bp.Line < 1 {
		return errors.New("invalid run-to-cursor location")
	}
	return e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		rec, err := s.conn.command(ctx, fmt.Sprintf("-break-insert -t --source %s --line %d", miQuote(bp.File), bp.Line))
		cancel()
		if err != nil {
			return "", "", fmt.Errorf("run to %s:%d: %w", bp.File, bp.Line, err)
		}
		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by Run to Cursor")
		s.gatherMu.Unlock()
		return "-exec-continue", extractField(rec.Line, "number"), nil
	})
}

// RunToAddress validates addr is an instruction start, sets a temporary
// breakpoint there, and resumes execution.
func (e *GDBEngine) RunToAddress(addr uint64) error {
	return e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		ok, err := s.isInstructionStart(context.Background(), addr)
		if err != nil {
			return "", "", fmt.Errorf("0x%x: %w", addr, err)
		}
		if !ok {
			return "", "", fmt.Errorf("0x%x: %w", addr, ErrMidInstruction)
		}
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		rec, err := s.conn.command(ctx, fmt.Sprintf("-break-insert -t *0x%x", addr))
		cancel()
		if err != nil {
			return "", "", fmt.Errorf("run to 0x%x: %w", addr, err)
		}
		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by Run to Cursor")
		s.gatherMu.Unlock()
		return "-exec-continue", extractField(rec.Line, "number"), nil
	})
}

// Continue resumes target execution until the next breakpoint, signal, or exit.
func (e *GDBEngine) Continue() error {
	return e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by Continue")
		s.gatherMu.Unlock()
		return "-exec-continue", "", nil
	})
}

var errApplyRuns = errors.New("thread apply and frame apply cannot run the program: type the command without them")

var errReadsLines = errors.New("GDB would wait for more lines, which the console cannot send: put the command in a file and load it with source")

// Console commands after which GDB reads lines from its input, which is the MI
// connection, each as its full name and its shortest abbreviation. The scripts
// replayResolver reads spell these out in full, so it has its own words.
var (
	// blockCommands read a block whatever follows them.
	blockCommands = [][2]string{
		{"define", "def"}, {"document", "doc"}, {"commands", "com"}, {"actions", "ac"}, {"if", "if"}, {"while", "whi"},
	}
	// promptCommands read lines when nothing follows them.
	promptCommands = [][2]string{
		{"python", "py"}, {"python-interactive", "python-"}, {"pi", "pi"},
		{"guile", "gu"}, {"guile-repl", "guile-"}, {"gr", "gr"},
	}
	// reNoSource matches the arguments of compile when they hold no source.
	reNoSource = regexp.MustCompile(`^(?:(?:-r(?:a|aw)?|--|/\w*)(?:\s+|$))*$`)
)

// readsLines reports whether GDB, given cmd, would take the commands the engine
// sends next for lines of cmd, which leaves the session unusable. It reads only
// the text of cmd, so it misses user-defined aliases and what eval formats from
// its values.
func readsLines(cmd string) bool {
	inner, _ := innerCommand(strings.TrimSpace(cmd))
	word, rest := commandWord(inner)
	if after, ok := strings.CutPrefix(inner, "|"); ok {
		word, rest = "pipe", after
	}
	rest = strings.TrimSpace(rest)
	switch {
	case namesCommand(word, blockCommands...):
		return true
	case namesCommand(word, promptCommands...):
		return rest == ""
	case namesCommand(word, [2]string{"compile", "comp"}, [2]string{"expression", "expr"}):
		if sub, after := commandWord(rest); namesCommand(sub, [2]string{"code", "c"}, [2]string{"print", "p"}) {
			rest = strings.TrimSpace(after)
		}
		if _, after, ok := strings.Cut(rest, "--"); ok && strings.HasPrefix(rest, "-") { // options end at "--"
			rest = strings.TrimSpace(after)
		}
		return reNoSource.MatchString(rest)
	case namesCommand(word, [2]string{"with", "w"}): // the forms innerCommand keeps
		_, after, ok := strings.Cut(rest, "--")
		return ok && readsLines(after)
	case namesCommand(word, [2]string{"maintenance", "mai"}, [2]string{"mt", "mt"}): // "maintenance with"
		return readsLines(rest)
	case namesCommand(word, [2]string{"pipe", "pip"}):
		return readsLines(pipedCommand(rest))
	case namesCommand(word, [2]string{"eval", "ev"}):
		format, _, ok := splitFormat(rest)
		return ok && readsLines(format)
	case namesCommand(word, [2]string{"interpreter-exec", "inte"}):
		return slices.ContainsFunc(consoleArguments(rest), readsLines)
	}
	return false
}

// EvalConsole executes a raw GDB console command via -interpreter-exec console
// and refreshes the current stop snapshot when paused. While there is a
// recording, a command that runs backward gets the checks of ReverseContinue.
// A stepi or nexti is StepInstruction or NextInstruction, and a counted one is
// run by the engine (see countSteps), during which only "interrupt" is accepted.
// In an rr replay
// it refuses what replayRefusal does. No session runs the program through
// "thread apply" or "frame apply", which keep GDB's answer and the stop from it,
// and none sends GDB a command that reads further lines (see readsLines).
func (e *GDBEngine) EvalConsole(cmd string) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return errors.New("empty gdb command")
	}
	if strings.ContainsAny(trimmed, "\x00\r\n") {
		return errors.New("gdb command contains unsupported control character")
	}
	if readsLines(trimmed) {
		return errReadsLines
	}
	// GDB is stopped between the batches of a counted step, and a command that
	// resumed it would take over.
	if s.counted.Load() != nil {
		if trimmed == "interrupt" {
			return e.Interrupt()
		}
		return ErrRunning
	}
	if s.replay {
		s.gatherMu.Lock()
		names := s.regNames
		s.gatherMu.Unlock()
		isRegister := func(name string) bool { return slices.Contains(names, name) }
		atEnd := s.atReplayEnd()
		if err := replayRefusal(trimmed, atEnd, isRegister); err != nil {
			return err
		}
		if !s.running.Load() && s.conn != nil {
			var err error
			if trimmed, err = s.resolveReplayCommand(trimmed, atEnd, isRegister); err != nil {
				return err
			}
		}
	}
	if s.machineDir != "" {
		if handled, err := e.machineCommand(s, trimmed); handled {
			return err
		}
	}
	// Typed steps run like the buttons, which keep a pushf or popf from leaving
	// the trap flag set.
	handled, trimmed, err := e.typedStep(s, trimmed)
	if handled {
		return err
	}
	// A console command resumes in the foreground, where GDB reads no
	// -exec-interrupt until the program stops.
	inner, applied := innerCommand(trimmed)
	word, rest := commandWord(inner)
	if namesCommand(word, forwardCommands...) || namesCommand(word, startCommands...) || isReverseExec(inner) {
		if applied {
			return errApplyRuns
		}
		if !strings.HasSuffix(trimmed, "&") {
			trimmed += " &"
		}
	}
	if mode := s.currentRecordStatus().Mode; (mode == RecordFull || mode == RecordReplay) && isReverseExec(trimmed) {
		return e.runReverseExec("-interpreter-exec console " + miQuote(trimmed))
	}
	s.editMu.Lock()
	defer s.editMu.Unlock()
	if !s.running.Load() {
		s.clearRecordStop()
		s.dropStartGuard()
		if movesStack(word, rest) {
			s.gatherMu.Lock()
			s.frames.last = nil
			s.gatherMu.Unlock()
		}
		if err := s.setTraces(true); err != nil { // the command may resume the program
			return err
		}
		s.fitWatchpoints()
	}
	s.sawStop.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	rec, err := s.conn.command(ctx, "-interpreter-exec console "+miQuote(trimmed))
	cancel()
	if err != nil {
		return err
	}
	if rec.Class == "running" {
		s.recordMu.Lock()
		s.lastExecReverse, s.atHistoryStart, s.lastExecSingle = false, false, false
		s.recordMu.Unlock()
		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by GDB console")
		s.gatherMu.Unlock()
		return nil
	}
	if !s.running.Load() && !s.ended.Load() && !s.sawStop.Load() { // else that stop is the refresh
		s.gatherMu.Lock()
		last := s.lastStop
		s.gatherMu.Unlock()
		if last != "" {
			s.publishStop(last, true)
		}
	}
	return nil
}

// runExecWithPrep atomically claims the running state before invoking prep
// (which may insert temporary breakpoints or update shadow stack state). If
// prep or the execution command fails, shadow state is restored and any
// inserted temporary breakpoint is deleted.
func (e *GDBEngine) runExecWithPrep(prep func(s *gdbSession) (mi, tempBPNum string, err error)) error {
	return e.runExec(false, prep)
}

// runExec claims the target, lets prep choose the MI command and sends it.
// backward commands are the only ones allowed at the end of an rr recording.
func (e *GDBEngine) runExec(backward bool, prep func(s *gdbSession) (mi, tempBPNum string, err error)) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if s.wedged.Load() {
		return fmt.Errorf("%w: GDB cannot resume after the unrecordable instruction; restart the debug session", ErrRecordUnsupported)
	}
	if s.shutDown.Load() {
		return ErrMachineReset
	}
	s.editMu.Lock()
	claimed := s.running.CompareAndSwap(false, true)
	s.editMu.Unlock()
	if !claimed {
		return ErrRunning
	}
	if !backward && s.atReplayEnd() {
		s.running.Store(false)
		return ErrReplayEnd
	}
	if !backward && s.atRecordedExit() {
		s.running.Store(false)
		return ErrRecordedExit
	}
	s.dropStartGuard()
	if err := s.setTraces(!backward); err != nil {
		s.running.Store(false)
		return err
	}
	s.fitWatchpoints()
	s.gatherMu.Lock()
	savedShadow := s.shadow.clone()
	s.gatherMu.Unlock()
	s.recordMu.Lock()
	savedReverse, savedAtStart := s.lastExecReverse, s.atHistoryStart
	s.recordMu.Unlock()

	mi, tempBPNum, err := prep(s)
	if err != nil {
		s.gatherMu.Lock()
		s.shadow = savedShadow
		s.gatherMu.Unlock()
		s.running.Store(false)
		return err
	}
	if tempBPNum != "" {
		s.lockBPs()
		s.tempBPs = append(s.tempBPs, tempBPNum)
		s.bpMu.Unlock()
	}
	mi = s.nextMI(mi)

	s.sawWatchLimit.Store(false)
	s.clearRecordStop()
	s.recordMu.Lock()
	if !backward {
		s.lastExecReverse = false
		s.atHistoryStart = false
	}
	s.lastExecSingle = !backward && (mi == "-exec-step-instruction" || mi == "-exec-next-instruction")
	s.recordMu.Unlock()
	if !backward {
		if c := s.counted.Load(); c != nil {
			go s.countSteps(c)
			return nil
		}
		if s.machineDir != "" {
			c := &countedStep{done: make(chan struct{}), edits: make(chan liveEdit)}
			c.live.Store(mi == "-exec-continue")
			s.counted.Store(c)
			go s.driveMachine(c, mi)
			return nil
		}
		s.stopRecordingBeforeUnrecordable()
		if s.runPastFlagInsn(mi) {
			return nil
		}
	}
	s.sawStop.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	rec, err := s.conn.command(ctx, mi)
	cancel()
	// A user-defined command in place of GDB's runs nothing. A step of zero
	// instructions does not either, but GDB sends a stop for it.
	if err == nil && rec.Class == "done" && !s.sawStop.Load() {
		s.recordMu.Lock()
		s.lastExecReverse, s.atHistoryStart = savedReverse, savedAtStart
		s.recordMu.Unlock()
		s.gatherMu.Lock()
		s.shadow = savedShadow
		last := s.lastStop
		s.gatherMu.Unlock()
		s.publishStop(last, true)
	}
	if err == nil {
		return nil
	}
	_, isMI := errors.AsType[*MIError](err)
	s.recordMu.Lock()
	s.lastExecSingle = false
	if isMI { // it did not run; after a timeout it still may
		s.lastExecReverse, s.atHistoryStart = savedReverse, savedAtStart
	}
	s.recordMu.Unlock()
	if s.sawWatchLimit.Load() {
		s.lockBPs()
		used := len(s.watchpoints)
		s.bpMu.Unlock()
		err = watchpointLimitError(used)
	}
	byRecord := s.claimRecordStop()
	refused := isRecordUnsupportedMsg(err.Error())
	if refused {
		err = fmt.Errorf("%w: %w", ErrRecordUnsupported, err)
	}
	s.clearTempBPs(context.Background())
	s.gatherMu.Lock()
	s.shadow = savedShadow
	last := s.lastStop
	s.gatherMu.Unlock()
	if refused && !byRecord {
		return err // recoverSilentRefusal has claimed this refusal and publishes the stop
	}
	if isMI && !s.ended.Load() && last != "" {
		if byRecord {
			s.republishAfterRecordFailure()
		} else {
			s.publishStop(last, true)
		}
		return err
	}
	s.running.Store(false)
	return err
}

// Interrupt stops a running target (-exec-interrupt); the stop arrives as
// EventStopped with Signal "SIGINT". It is a no-op when the target is already
// stopped.
func (e *GDBEngine) Interrupt() error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if !s.running.Load() {
		return nil
	}
	// A counted step ends between two batches. Interrupting the stopped program
	// there would leave a SIGINT for the next resume.
	c := s.counted.Load()
	if c != nil {
		c.cancelled.Store(true)
		select {
		case <-c.done:
			return nil
		case <-s.dead:
			return nil
		case <-time.After(interruptGrace):
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	_, err := s.conn.command(ctx, "-exec-interrupt")
	for err == nil && c != nil && s.machineDir != "" {
		// QEMU ignores one that arrives while GDB looks at the condition of a
		// breakpoint.
		select {
		case <-c.done:
			return nil
		case <-s.dead:
			return nil
		case <-time.After(interruptGrace / 4):
			_, err = s.conn.command(ctx, "-exec-interrupt")
		}
	}
	if c != nil {
		return nil // the step ends after this batch in any case
	}
	return err
}

// ReadMemory reads length bytes starting at addr from the stopped target's
// address space. Length must be within [1, 4096].
func (e *GDBEngine) ReadMemory(addr uint64, length int) ([]byte, error) {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return nil, ErrNotActive
	}
	if s.running.Load() {
		return nil, ErrRunning
	}
	if length < minReadMemoryLen || length > maxReadMemoryLen {
		return nil, fmt.Errorf("read memory length %d out of range [%d, %d]", length, minReadMemoryLen, maxReadMemoryLen)
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	data, err := s.readMemory(ctx, fmt.Sprintf("0x%x", addr), length)
	if err != nil {
		return nil, fmt.Errorf("read memory at 0x%x: %w", addr, err)
	}
	return data, nil
}

// ReadMemoryRange reads length bytes starting at addr, preserving per-byte
// Valid flags across unmapped gaps. Unreadable addresses return an all-invalid
// MemoryRegion with nil error so hex inspectors can render `??` cleanly.
func (e *GDBEngine) ReadMemoryRange(addr uint64, length int) (MemoryRegion, error) {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return MemoryRegion{}, ErrNotActive
	}
	if s.running.Load() {
		return MemoryRegion{}, ErrRunning
	}
	if length < minReadMemoryLen || length > maxReadMemoryLen {
		return MemoryRegion{}, fmt.Errorf("read memory length %d out of range [%d, %d]", length, minReadMemoryLen, maxReadMemoryLen)
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, fmt.Sprintf("-data-read-memory-bytes 0x%x %d", addr, length))
	if err != nil {
		if miErr, ok := errors.AsType[*MIError](err); ok && isUnreadableMemoryMsg(miErr.Msg) {
			return MemoryRegion{
				Address: addr,
				Data:    make([]byte, length),
				Valid:   make([]bool, length),
			}, nil
		}
		return MemoryRegion{}, fmt.Errorf("read memory range at 0x%x: %w", addr, err)
	}
	return parseMemoryRegion(rec.Line, addr, length)
}

func isUnreadableMemoryMsg(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "unable to read memory") || strings.Contains(low, "cannot access memory")
}

// EvalAddress evaluates a symbol name or GDB address expression against the
// stopped target.
func (e *GDBEngine) EvalAddress(expr string) (uint64, error) {
	s, expr, err := e.stoppedExpr(expr)
	if err != nil {
		return 0, err
	}
	if addr, ok := s.syms.lookup(expr); ok {
		return addr, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, "-data-evaluate-expression "+miQuote("(unsigned long)("+expr+")"))
	if err != nil {
		return 0, err
	}
	valStr := strings.TrimSpace(extractField(rec.Line, "value"))
	v, err := strconv.ParseUint(valStr, 0, 64)
	if err != nil {
		return 0, fmt.Errorf("parse address %q: %w", valStr, err)
	}
	return v, nil
}

// stoppedExpr returns the session, which has to be stopped, and expr trimmed, or
// why expr cannot be sent to GDB.
func (e *GDBEngine) stoppedExpr(expr string) (*gdbSession, string, error) {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return nil, "", ErrNotActive
	}
	if s.running.Load() {
		return nil, "", ErrRunning
	}
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, "", errors.New("empty address expression")
	}
	if strings.ContainsAny(expr, "\x00\r\n") {
		return nil, "", errors.New("address expression contains unsupported control character")
	}
	return s, expr, nil
}

// CheckExpr evaluates expr as EvalAddress does, with may-call-functions off for
// this one command. A GDB without that setting evaluates only what cannot be a
// call: a call has parentheses, and a string can make GDB call malloc.
func (e *GDBEngine) CheckExpr(expr string) error {
	s, expr, err := e.stoppedExpr(expr)
	if err != nil {
		return err
	}
	if _, ok := s.syms.lookup(expr); ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	// A void call prints nothing, so the Console stays clean.
	_, err = s.conn.command(ctx, "-interpreter-exec console "+
		miQuote("with may-call-functions off -- call (void)(unsigned long)("+expr+")"))
	switch {
	case err == nil:
		return nil
	case strings.Contains(err.Error(), "may-call-functions is off"):
		return ErrMayCall
	case !strings.Contains(err.Error(), "Undefined set command"):
		return err
	case strings.ContainsAny(expr, `("`):
		return ErrMayCall
	}
	_, err = e.EvalAddress(expr)
	return err
}

// SetBreakpoints makes the session's breakpoints equal bps: it inserts the
// missing ones and deletes the removed ones (-break-delete). Breakpoint
// options are part of a breakpoint's identity, so a changed condition, skip
// count, enabled state or log message deletes and re-inserts it. A live
// session takes changes while the target runs, as mi-async is on; a replay
// refuses them ("target is running"), and the caller sends the set again at a
// stop.
// Breakpoints with an empty File or a Line below 1 are ignored. Failures are
// returned joined, one *BreakpointError each; the other changes still
// apply. It returns ErrNotActive with no session.
func (e *GDBEngine) SetBreakpoints(bps []Breakpoint) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	return s.changeStops(func() error { return s.setBreakpoints(context.Background(), bps) })
}

// BreakpointsAt implements Engine.
func (e *GDBEngine) BreakpointsAt(addr uint64) []Breakpoint {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return nil
	}
	return s.sourceBreakpointsAt(addr)
}

// breakpointWarning formats joined breakpoint failures as output text with
// every line labeled, since each one names a different breakpoint.
func breakpointWarning(err error) string {
	return "breakpoint " + strings.ReplaceAll(err.Error(), "\n", "\nbreakpoint ") + "\n"
}

// setBreakpoints applies bps as SetBreakpoints describes, each command
// bounded by commandTimeout within ctx.
func (s *gdbSession) setBreakpoints(ctx context.Context, bps []Breakpoint) error {
	s.lockBPs()
	defer s.bpMu.Unlock()

	run := func(mi string) (miRecord, error) {
		cctx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		return s.conn.command(cctx, mi)
	}
	var errs []error
	fail := func(bp Breakpoint, err error) {
		errs = append(errs, &BreakpointError{Breakpoint: bp, Err: err})
	}

	want := make(map[Breakpoint]bool, len(bps))
	for _, bp := range bps {
		if bp.File != "" && bp.Line > 0 {
			want[bp] = true
		}
	}
	for bp, num := range s.bpNums {
		if want[bp] {
			continue
		}
		if _, err := run("-break-delete " + num); err != nil {
			fail(bp, err)
			if !deleteDropped(err) {
				continue
			}
		}
		delete(s.bpNums, bp)
		delete(s.bpAddrs, bp)
		delete(s.logpoints, num)
		delete(s.tracesOff, num)
	}
	for _, bp := range bps {
		if _, set := s.bpNums[bp]; set || !want[bp] {
			continue
		}
		mi, err := breakInsertCommand(bp)
		if err != nil {
			fail(bp, err)
			continue
		}
		rec, err := run(mi)
		if err != nil {
			fail(bp, err)
			continue
		}
		num := extractField(rec.Line, "number")
		s.bpNums[bp] = num
		if (bp.LogMessage != "" || bp.TraceID != 0) && !bp.Disabled {
			s.logpoints[num] = bp
		}
		if at := boundAddrs(rec.Line); len(at) > 0 {
			s.bpAddrs[bp] = at
		}
	}
	return errors.Join(errs...)
}

// setTraces enables the traces, or disables them to run backward, where a pass
// is not a new one.
func (s *gdbSession) setTraces(on bool) error {
	s.lockBPs()
	defer s.bpMu.Unlock()
	mi := "-break-disable "
	if on {
		mi = "-break-enable "
	}
	for num, bp := range s.logpoints {
		if bp.TraceID == 0 || s.tracesOff[num] == !on {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		_, err := s.conn.command(ctx, mi+num)
		cancel()
		if err != nil {
			return fmt.Errorf("switch the trace: %w", err)
		}
		s.tracesOff[num] = !on
	}
	return nil
}

// deleteDropped reports that a failed -break-delete still removed the
// breakpoint from GDB's table, as happens when a replay refuses it because the
// program is running. It must then not count as set if it is wanted again.
func deleteDropped(err error) bool {
	return strings.Contains(err.Error(), "target is running")
}

// boundAddrRE does not match inside a condition or a log message, whose quotes
// GDB escapes.
var boundAddrRE = regexp.MustCompile(`,addr="(0x[0-9a-f]+)"`)

// boundAddrs returns the addresses in GDB's description of one breakpoint. A
// line of a file that two functions include has one in each.
func boundAddrs(line string) []uint64 {
	var out []uint64
	for _, m := range boundAddrRE.FindAllStringSubmatch(line, -1) {
		if addr, ok := parseHexUint64(m[1]); ok && addr != 0 {
			out = append(out, addr)
		}
	}
	return out
}

// lockBPs locks bpMu and takes the breakpoints that GDB has deleted by itself
// out of the tables. The reader cannot do that when it hears of one, because
// bpMu is held across commands.
func (s *gdbSession) lockBPs() {
	s.bpMu.Lock()
	s.recordMu.Lock()
	deleted := s.deletedBPs
	s.deletedBPs = nil
	s.recordMu.Unlock()
	for _, num := range deleted {
		is := func(n string) bool { return n == num }
		for bp, n := range s.bpNums {
			if n == num {
				s.unreported.Breakpoints = append(s.unreported.Breakpoints, bp)
				delete(s.bpNums, bp)
				delete(s.bpAddrs, bp)
			}
		}
		delete(s.logpoints, num)
		delete(s.tracesOff, num)
		for addr, n := range s.addrBPNums {
			if n == num {
				s.unreported.BreakpointAddrs = append(s.unreported.BreakpointAddrs, addr)
				delete(s.addrBPNums, addr)
			}
		}
		watches := len(s.watchpoints)
		s.watchpoints = slices.DeleteFunc(s.watchpoints, func(w Watchpoint) bool { return w.GDBNum == num })
		if len(s.watchpoints) < watches {
			s.unreported.WatchpointsDeleted = true
		}
		s.tempBPs = slices.DeleteFunc(s.tempBPs, is)
		if s.syscallCatchNum == num {
			s.syscallCatchNum = ""
		}
		if s.startGuard == num {
			s.startGuard = ""
		}
	}
}

// reportDeletedBPs emits what lockBPs has taken out of the tables. Only the
// worker calls it, once per deletion: other callers of lockBPs hold locks that
// an event must not wait under.
func (s *gdbSession) reportDeletedBPs() {
	s.lockBPs()
	ev := s.unreported
	s.unreported = Event{}
	s.bpMu.Unlock()
	if len(ev.Breakpoints)+len(ev.BreakpointAddrs) > 0 || ev.WatchpointsDeleted {
		ev.Kind = EventBreakpointsDeleted
		s.emit(ev)
	}
}

func (s *gdbSession) handleBreakpointModified(line string) {
	num := extractField(line, "number")
	at := boundAddrs(line)
	if num == "" || len(at) == 0 {
		return
	}
	s.lockBPs()
	for bp, n := range s.bpNums {
		if n == num {
			s.bpAddrs[bp] = at
			break
		}
	}
	s.bpMu.Unlock()
}

// breakpointByNum returns the source breakpoint GDB knows as num, or nil.
func (s *gdbSession) breakpointByNum(num string) *Breakpoint {
	if num == "" {
		return nil
	}
	s.lockBPs()
	defer s.bpMu.Unlock()
	for bp, n := range s.bpNums {
		if n == num {
			return &bp
		}
	}
	return nil
}

// sourceBreakpointsAt returns the enabled source breakpoints bound to addr, in no
// particular order.
func (s *gdbSession) sourceBreakpointsAt(addr uint64) []Breakpoint {
	s.lockBPs()
	defer s.bpMu.Unlock()
	var out []Breakpoint
	for bp, at := range s.bpAddrs {
		if !bp.Disabled && slices.Contains(at, addr) {
			out = append(out, bp)
		}
	}
	return out
}

func (s *gdbSession) breakpointAddrs() []uint64 {
	s.lockBPs()
	defer s.bpMu.Unlock()
	if len(s.bpAddrs) == 0 && len(s.addrBPNums) == 0 {
		return nil
	}
	seen := make(map[uint64]struct{}, len(s.bpAddrs)+len(s.addrBPNums))
	for bp, at := range s.bpAddrs {
		if bp.Disabled {
			continue
		}
		for _, addr := range at {
			seen[addr] = struct{}{}
		}
	}
	for addr := range s.addrBPNums {
		if addr != 0 {
			seen[addr] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]uint64, 0, len(seen))
	for addr := range seen {
		out = append(out, addr)
	}
	slices.Sort(out)
	return out
}

// SetAddressBreakpoints makes the session's instruction-address breakpoints
// equal addrs. Every new address is validated against disassembled instruction
// starts; mid-instruction addresses are rejected with ErrMidInstruction and
// never patched into the binary.
func (e *GDBEngine) SetAddressBreakpoints(addrs []uint64) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	return s.changeStops(func() error { return s.setAddressBreakpoints(context.Background(), addrs) })
}

func (s *gdbSession) setAddressBreakpoints(ctx context.Context, addrs []uint64) error {
	run := func(mi string) (miRecord, error) {
		cctx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		return s.conn.command(cctx, mi)
	}

	want := make(map[uint64]bool, len(addrs))
	for _, addr := range addrs {
		if addr != 0 {
			want[addr] = true
		}
	}

	var errs []error
	// Collect new addresses to validate before holding bpMu so isInstructionStart
	// can safely query s.gatherMu without nesting locks.
	var toAdd []uint64
	s.lockBPs()
	for _, addr := range addrs {
		if addr == 0 {
			continue
		}
		if _, set := s.addrBPNums[addr]; !set {
			toAdd = append(toAdd, addr)
		}
	}
	s.bpMu.Unlock()

	validAdd := make([]uint64, 0, len(toAdd))
	seenNew := make(map[uint64]bool, len(toAdd))
	for _, addr := range toAdd {
		if seenNew[addr] {
			continue
		}
		seenNew[addr] = true
		ok, err := s.isInstructionStart(ctx, addr)
		if err != nil {
			errs = append(errs, fmt.Errorf("0x%x: %w", addr, err))
			continue
		}
		if !ok {
			errs = append(errs, fmt.Errorf("0x%x: %w", addr, ErrMidInstruction))
			continue
		}
		validAdd = append(validAdd, addr)
	}

	s.lockBPs()
	defer s.bpMu.Unlock()

	for addr, num := range s.addrBPNums {
		if want[addr] {
			continue
		}
		if _, err := run("-break-delete " + num); err != nil {
			errs = append(errs, fmt.Errorf("0x%x: %w", addr, err))
			if !deleteDropped(err) {
				continue
			}
		}
		delete(s.addrBPNums, addr)
	}
	for _, addr := range validAdd {
		if _, set := s.addrBPNums[addr]; set {
			continue
		}
		rec, err := run(fmt.Sprintf("-break-insert *0x%x", addr))
		if err != nil {
			errs = append(errs, fmt.Errorf("0x%x: %w", addr, err))
			continue
		}
		s.addrBPNums[addr] = extractField(rec.Line, "number")
	}
	return errors.Join(errs...)
}

// handleRecord runs synchronously on miConn's reader goroutine before command
// waiters wake, capturing notify fields needed immediately after a command
// returns. It reports true when it consumed the record (captured `info record`
// console text) so the console does not echo it.
func (s *gdbSession) handleRecord(rec miRecord) bool {
	switch {
	case rec.Kind == '~' || rec.Kind == '&':
		s.noteRecordStop(rec.Text)
	case rec.Kind == '^' && rec.Class == "error":
		s.noteRecordStop(extractField(rec.Line, "msg"))
	case rec.Kind == '^' && rec.Class == "running":
		s.running.Store(true) // before the worker can see the stop that ends this run
	case rec.Kind == '*' && rec.Class == "stopped":
		s.sawStop.Store(true)
	}
	if rec.Kind == '~' || rec.Kind == '&' {
		if isNoHistoryMsg(rec.Text) {
			s.sawNoHistoryText.Store(true)
		}
		if isRecordGotoMsg(rec.Text) { // moved without an exec command
			s.recordMu.Lock()
			s.lastExecReverse, s.atHistoryStart, s.recordMsg = false, false, ""
			s.recordMu.Unlock()
		}
	}
	if rec.Kind == '~' || rec.Kind == '&' || rec.Kind == '@' && s.machineDir != "" {
		s.recordMu.Lock()
		capturing := s.capturing
		if capturing && rec.Kind != '&' { // errors reach the caller through the command
			s.captured.WriteString(rec.Text)
		}
		s.recordMu.Unlock()
		if capturing {
			return true
		}
	}
	if rec.Kind == '~' {
		return false
	}
	if rec.Kind == '&' && isWatchpointLimitMsg(rec.Text) {
		s.sawWatchLimit.Store(true)
		return false
	}
	if rec.Kind != '=' {
		return false
	}
	switch rec.Class {
	case "breakpoint-created":
		if num := extractField(rec.Line, "number"); num != "" {
			s.recordMu.Lock()
			s.lastCreatedBP = num
			s.recordMu.Unlock()
		}
	case "breakpoint-deleted": // by the console, or a temporary one that was hit
		s.recordMu.Lock()
		s.deletedBPs = append(s.deletedBPs, extractField(rec.Line, "id"))
		s.recordMu.Unlock()
	case "thread-group-started":
		if pidStr := extractField(rec.Line, "pid"); pidStr != "" {
			if pid, err := strconv.ParseInt(pidStr, 10, 64); err == nil && pid > 0 {
				s.inferiorPID.Store(pid)
			}
		}
	case "record-started":
		s.recordMu.Lock()
		s.recordMode = RecordFull
		s.recordMsg = ""
		s.atHistoryStart = false
		s.recordMu.Unlock()
	case "record-stopped":
		s.recordMu.Lock()
		if s.recordMode == RecordFull {
			s.recordMode = RecordOff
		}
		s.recordMu.Unlock()
	}
	return false
}

// SetDisassemblyFlavor switches GDB's disassembly-flavor between "intel" and
// "att". When the target is stopped, the current snapshot is re-published so
// callers immediately receive refreshed disassembly.
func (e *GDBEngine) SetDisassemblyFlavor(syntax string) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	flavor := "att"
	if strings.EqualFold(syntax, "intel") {
		flavor = "intel"
	}
	s.editMu.Lock()
	defer s.editMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	_, err := s.conn.command(ctx, "-gdb-set disassembly-flavor "+flavor)
	cancel()
	if err != nil {
		return fmt.Errorf("set disassembly-flavor %s: %w", flavor, err)
	}
	s.gatherMu.Lock()
	s.flavor = flavor
	last := s.lastStop
	s.gatherMu.Unlock()
	if !s.running.Load() && !s.ended.Load() && last != "" {
		s.publishStop(last, true)
	}
	return nil
}

const maxWriteMemoryLen = 64

var writableRegisters = map[string]bool{
	"rax": true, "rbx": true, "rcx": true, "rdx": true,
	"rsi": true, "rdi": true, "rbp": true, "rsp": true,
	"r8": true, "r9": true, "r10": true, "r11": true,
	"r12": true, "r13": true, "r14": true, "r15": true,
	"eflags": true,
}

// IsWritableRegister reports whether WriteRegister accepts name, so UIs offer
// edit controls only for registers the engine can change.
func IsWritableRegister(name string) bool {
	_, err := validateWritableRegister(name)
	return err == nil
}

func validateWritableRegister(name string) (string, error) {
	norm := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "$"))
	if norm == "" {
		return "", errors.New("register name is empty")
	}
	if norm == "rip" || norm == "pc" {
		return "", fmt.Errorf("register %q must be changed via Set Next Instruction", norm)
	}
	if !writableRegisters[norm] {
		return "", fmt.Errorf("register %q is not writable", name)
	}
	return norm, nil
}

func flagBitByName(name string) (uint, error) {
	if strings.ContainsAny(name, "\x00\r\n") {
		return 0, fmt.Errorf("unknown or non-toggleable flag %q", name)
	}
	norm := strings.ToUpper(strings.TrimSpace(name))
	for _, fd := range flagDefs {
		if fd.name == norm {
			return fd.bit, nil
		}
	}
	return 0, fmt.Errorf("unknown or non-toggleable flag %q", name)
}

func formatWriteMemoryBytes(addr uint64, data []byte) (string, error) {
	if len(data) < 1 || len(data) > maxWriteMemoryLen {
		return "", fmt.Errorf("write memory length %d out of range [1, %d]", len(data), maxWriteMemoryLen)
	}
	return fmt.Sprintf("-data-write-memory-bytes 0x%x %q", addr, hex.EncodeToString(data)), nil
}

// WriteRegister writes value to a general-purpose register (rax..r15) or eflags
// on the stopped target and re-publishes the stop snapshot with updated delta
// markers.
func (e *GDBEngine) WriteRegister(name string, value uint64) error {
	reg, err := validateWritableRegister(name)
	if err != nil {
		return err
	}
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if s.replay {
		return ErrReplayReadOnly
	}
	if err := s.lockStopped(); err != nil {
		return err
	}
	defer s.editMu.Unlock()
	expr := fmt.Sprintf("$%s=0x%x", reg, value)
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	_, err = s.conn.command(ctx, "-data-evaluate-expression "+miQuote(expr))
	cancel()
	if err != nil {
		return fmt.Errorf("write register %s: %w", strings.ToUpper(reg), err)
	}
	s.republishEdit(false)
	return nil
}

// ToggleFlag flips one of the 7 tracked architectural flags in RFLAGS on the
// stopped target and re-publishes the stop snapshot.
func (e *GDBEngine) ToggleFlag(name string) error {
	bit, err := flagBitByName(name)
	if err != nil {
		return err
	}
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if s.replay {
		return ErrReplayReadOnly
	}
	if err := s.lockStopped(); err != nil {
		return err
	}
	defer s.editMu.Unlock()
	s.gatherMu.Lock()
	cur := s.prevFlag
	hasPrev := s.hasPrev
	s.gatherMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	if !hasPrev {
		rec, qErr := s.conn.command(ctx, `-data-evaluate-expression "(unsigned long)$eflags"`)
		if qErr != nil {
			return fmt.Errorf("read eflags: %w", qErr)
		}
		v, pErr := strconv.ParseUint(strings.TrimSpace(extractField(rec.Line, "value")), 0, 64)
		if pErr != nil {
			return fmt.Errorf("parse eflags: %w", pErr)
		}
		cur = v
	}
	next := cur ^ (uint64(1) << bit)
	expr := fmt.Sprintf("$eflags=0x%x", next)
	if _, err := s.conn.command(ctx, "-data-evaluate-expression "+miQuote(expr)); err != nil {
		return fmt.Errorf("toggle flag %s: %w", strings.ToUpper(strings.TrimSpace(name)), err)
	}
	s.republishEdit(false)
	return nil
}

// WriteMemory writes 1..64 bytes to addr in the stopped target's address space.
func (e *GDBEngine) WriteMemory(addr uint64, data []byte) error {
	mi, err := formatWriteMemoryBytes(addr, data)
	if err != nil {
		return err
	}
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if s.replay {
		return ErrReplayReadOnly
	}
	if err := s.lockStopped(); err != nil {
		return err
	}
	defer s.editMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	_, err = s.conn.command(ctx, mi)
	cancel()
	if err != nil {
		return fmt.Errorf("write memory at 0x%x: %w", addr, err)
	}
	// The write may have changed code bytes or a stack slot: drop cached
	// instruction boundaries and refresh Stack/Disasm while preserving
	// register, flag, and SIMD deltas from the previous step.
	s.gatherMu.Lock()
	clear(s.knownInsns)
	s.frames.forgetCode()
	s.gatherMu.Unlock()
	s.republishEdit(true)
	return nil
}

// SetNextInstruction moves $pc to addr without resuming execution after
// verifying addr starts a machine instruction, invalidates the shadow call
// stack, and re-publishes the stop snapshot.
func (e *GDBEngine) SetNextInstruction(addr uint64) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if s.replay {
		return ErrReplayReadOnly
	}
	if err := s.lockStopped(); err != nil {
		return err
	}
	defer s.editMu.Unlock()
	ok, err := s.isInstructionStart(context.Background(), addr)
	if err != nil {
		return fmt.Errorf("0x%x: %w", addr, err)
	}
	if !ok {
		return fmt.Errorf("0x%x: %w", addr, ErrMidInstruction)
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	pc := addr
	s.gatherMu.Lock()
	m := s.lastSnap.Machine
	s.gatherMu.Unlock()
	if m != nil && m.Bits != 64 {
		if pc = m.codeOffset(addr); pc > uint64(m.Segments[0].Limit) {
			cancel()
			return fmt.Errorf("set next instruction 0x%x: outside the code segment", addr)
		}
	}
	_, err = s.conn.command(ctx, fmt.Sprintf("-gdb-set var $pc=0x%x", pc))
	cancel()
	if err != nil {
		return fmt.Errorf("set next instruction 0x%x: %w", addr, err)
	}
	s.gatherMu.Lock()
	s.shadow.invalidate("shadow stack cleared by Set Next Instruction")
	s.frames.last = nil
	s.gatherMu.Unlock()
	if !s.running.Load() && !s.ended.Load() {
		s.publishStopAs(`*stopped,reason="pc-changed"`, false, true)
	}
	return nil
}

// WriteSIMDLane writes one lane of an XMM/YMM/ZMM register using its integer
// bit representation and re-publishes the stop snapshot.
func (e *GDBEngine) WriteSIMDLane(reg, format string, lane int, value string) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if s.replay {
		return ErrReplayReadOnly
	}
	if err := s.lockStopped(); err != nil {
		return err
	}
	defer s.editMu.Unlock()
	norm := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(reg), "$"))
	width := 0
	s.gatherMu.Lock()
	if b, ok := s.prevSIMD[norm]; ok {
		width = len(b)
	}
	s.gatherMu.Unlock()
	if width == 0 {
		switch {
		case strings.HasPrefix(norm, "ZMM"):
			width = 64
		case strings.HasPrefix(norm, "YMM"):
			width = 32
		default:
			width = 16
		}
	}
	expr, err := EncodeSIMDLaneExpr(norm, width, SIMDFormat(format), lane, value)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	_, err = s.conn.command(ctx, "-data-evaluate-expression "+miQuote(expr))
	cancel()
	if err != nil {
		return fmt.Errorf("write SIMD lane %s: %w", expr, err)
	}
	s.republishEdit(false)
	return nil
}

// Stop ends the active session: it kills GDB and its target and waits up to
// two seconds for the event channel to close. Stop is idempotent and safe to
// call with no session.
func (e *GDBEngine) Stop() {
	e.sessMu.Lock()
	s := e.sess
	e.sess = nil
	e.sessMu.Unlock()
	if s != nil {
		s.shutdown()
	}
}

// ensureInferiorPID returns the debuggee's PID, asking GDB for it the first time
// the stop events have not already supplied it, or 0 when it is unknown or the
// session has no process.
func (s *gdbSession) ensureInferiorPID(ctx context.Context) int {
	if s.machineDir != "" {
		return 0 // QEMU says 1, which is init on this computer
	}
	if pid := int(s.inferiorPID.Load()); pid > 0 {
		return pid
	}
	if tgRec, tgErr := s.conn.command(ctx, "-list-thread-groups"); tgErr == nil {
		if pStr := extractField(tgRec.Line, "pid"); pStr != "" {
			if p, pErr := strconv.ParseInt(pStr, 10, 64); pErr == nil && p > 0 {
				s.inferiorPID.Store(p)
				return int(p)
			}
		}
	}
	return 0
}

// readMemory reads up to length bytes at addrExpr, and fewer when only the start
// can be read.
func (s *gdbSession) readMemory(ctx context.Context, addrExpr string, length int) ([]byte, error) {
	rec, err := s.conn.command(ctx, fmt.Sprintf("-data-read-memory-bytes %s %d", addrExpr, length))
	if err != nil {
		return nil, err
	}
	reg, err := parseMemoryRegion(rec.Line, 0, length)
	if err != nil {
		return nil, err
	}
	n := slices.Index(reg.Valid, false)
	switch n {
	case -1:
		n = length
	case 0: // GDB skips to the first address it can read
		return nil, errors.New("cannot access memory at this address")
	}
	return reg.Data[:n], nil
}

// snapshot reads registers, flags, and the top of the stack for the stop
// described by stoppedLine. On error the partial snapshot is still returned.
// When preserveDelta is true and registers/flags match the previous stop, the
// prior step's Changed/PrevValue highlights are kept and StopReason is set to
// "refresh".
func (s *gdbSession) snapshot(stoppedLine string, preserveDelta bool) (Snapshot, error) {
	s.gatherMu.Lock()
	defer s.gatherMu.Unlock()
	s.lastStop = stoppedLine

	snap := Snapshot{
		File:         extractField(stoppedLine, "fullname"),
		StopReason:   stopReason(stoppedLine),
		DisasmFlavor: s.flavor,
	}
	if snap.StopReason == "signal-received" {
		snap.Signal = extractField(stoppedLine, "signal-name")
	}
	if s.replay {
		snap.StopReason, snap.Signal = replayStopReason(stoppedLine)
	}
	if s.shutDown.Load() {
		snap.StopReason, snap.Signal = "cpu-reset", ""
	}
	if n, err := strconv.Atoi(extractField(stoppedLine, "line")); err == nil {
		snap.Line = n
	}

	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	// Refresh register names once after starti so target XML registers
	// (ymm0h..31h, xmm16..31, zmm0h..31h) become visible on AVX2/AVX-512 hosts.
	if !s.regNamesRefreshed {
		if rnRec, rnErr := s.conn.command(ctx, "-data-list-register-names"); rnErr == nil {
			if names := parseQuotedList(rnRec.Line); len(names) > 0 {
				s.regNames = names
				s.regNamesRefreshed = true
			}
		}
	}

	// Read live GPRs, RIP, RFLAGS and the FP control words.
	regRec, err := s.conn.command(ctx, scalarRegsCommand(s.regNames))
	if err != nil {
		return snap, fmt.Errorf("read registers: %w", err)
	}
	raw := parseRegisterValues(regRec.Line, s.regNames)
	eflags := raw["eflags"]
	machine, machineErr := s.readMachine(ctx, raw)

	baseRegs, baseFlag, baseSIMD, baseHasPrev := s.prevRegs, s.prevFlag, s.prevSIMD, s.hasPrev
	updatePrev := true
	if preserveDelta && s.hasPrev {
		stateChanged := eflags != s.prevFlag
		if !stateChanged {
			for _, name := range displayRegOrder {
				if raw[name] != s.prevRegs[name] {
					stateChanged = true
					break
				}
			}
		}
		if !stateChanged {
			baseRegs, baseFlag, baseSIMD, baseHasPrev = s.lastBaseRegs, s.lastBaseFlag, s.lastBaseSIMD, s.lastBaseHasPrev
			updatePrev = false
			snap.StopReason = "refresh"
		}
	}

	snap.Registers = make([]RegisterEntry, 0, len(displayRegOrder))
	for _, name := range displayRegOrder {
		val := raw[name]
		prev := baseRegs[name]
		snap.Registers = append(snap.Registers, RegisterEntry{
			Name:      strings.ToUpper(name),
			Value:     val,
			PrevValue: prev,
			Changed:   baseHasPrev && prev != val,
		})
	}
	snap.RIP = raw["rip"]
	snap.RSP = raw["rsp"]
	snap.RBP = raw["rbp"]
	if machine != nil {
		machine.Control = decodeMachineControl(raw, baseRegs, baseHasPrev)
		snap.Machine, snap.WordSize = machine, machine.Bits/8
		snap.RIP, snap.RSP = machine.codeAddr(snap.RIP), machine.stackAddr(snap.RSP)
	}
	snap.Syscall = parseSyscallEvent(stoppedLine, raw)

	if _, ok := s.syms.loadBias(); s.syms != nil && !ok {
		// A replay reports the recorded pid, which may now be another process.
		if !s.replay {
			entry, _ := readAuxvEntry(s.ensureInferiorPID(ctx)) // 0 on error, which applyBias ignores
			s.syms.applyBias(entry)
		}
		if _, ok := s.syms.loadBias(); ok {
			// The auxiliary vector answered.
		} else if snap.StopReason == "entry" && !s.syms.hasInterp {
			s.syms.applyBias(snap.RIP)
		} else if rec, eErr := s.conn.command(ctx, `-data-evaluate-expression "(unsigned long)&_start"`); eErr == nil {
			if entry, pErr := strconv.ParseUint(strings.TrimSpace(extractField(rec.Line, "value")), 0, 64); pErr == nil && entry != 0 {
				s.syms.applyBias(entry)
			}
		}
	}

	snap.LoadBias, snap.LoadBiasKnown = s.syms.loadBias()

	snap.Flags = make([]FlagEntry, 0, len(flagDefs))
	for _, fd := range flagDefs {
		isSet := ((eflags >> fd.bit) & 1) == 1
		wasSet := ((baseFlag >> fd.bit) & 1) == 1
		snap.Flags = append(snap.Flags, FlagEntry{
			Name:    fd.name,
			Bit:     fd.bit,
			Set:     isSet,
			Changed: baseHasPrev && isSet != wasSet,
		})
	}

	simdRegs, curSIMD := s.readSIMDRegisters(ctx)
	for i := range simdRegs {
		if prevBytes, ok := baseSIMD[simdRegs[i].Name]; ok && baseHasPrev && !bytes.Equal(prevBytes, simdRegs[i].Bytes) {
			simdRegs[i].Changed = true
			simdRegs[i].PrevBytes = bytes.Clone(prevBytes)
		}
	}
	snap.SIMD = simdRegs

	mxcsr, hasMXCSR := raw["mxcsr"]
	fctrl, hasFCW := raw["fctrl"]
	fstat, hasFSW := raw["fstat"]
	if hasMXCSR || hasFCW || hasFSW {
		prev := [3]uint64{baseRegs["mxcsr"], baseRegs["fctrl"], baseRegs["fstat"]}
		snap.FPControl = DecodeFPControl(mxcsr, fctrl, fstat, prev, baseHasPrev)
	}

	if updatePrev {
		s.lastBaseRegs = s.prevRegs
		s.lastBaseFlag = s.prevFlag
		s.lastBaseSIMD = s.prevSIMD
		s.lastBaseHasPrev = s.hasPrev
		s.prevRegs = raw
		s.prevFlag = eflags
		s.prevSIMD = curSIMD
		s.hasPrev = true
	}

	var maps []ProcMap
	if s.replay {
		maps = s.replayMaps(ctx) // the pid GDB reports is the recorded one
	} else {
		maps, _ = readProcMaps(s.ensureInferiorPID(ctx))
	}
	snap.VMMap = maps

	// Read top 16 stack qwords (128 bytes) at $rsp; a failure leaves Stack empty.
	// Pointer-looking values are classified and dereferenced through a per-stop
	// memo so slots and registers sharing a target cost one read.
	word := cmp.Or(snap.WordSize, 8)
	var stackBytes []byte
	if snap.RSP != 0 {
		at := "$rsp"
		if machine != nil {
			at = fmt.Sprintf("0x%x", snap.RSP)
		}
		stackBytes, _ = s.readMemory(ctx, at, StackPreviewSlots*word)
	}
	readMemo := stopMemory(snap.RSP, stackBytes, func(addr uint64, n int) ([]byte, error) {
		return s.readMemory(ctx, fmt.Sprintf("0x%x", addr), n)
	})
	if machine != nil && machine.Bits != 64 {
		snap.File, snap.Line = s.lines.lookup(snap.RIP)
		snap.Disasm = s.machineDisasm(ctx, snap.RIP, machine.Bits)
	} else {
		snap.Disasm = s.disassembleAround(ctx, snap.RIP)
	}
	// Before the shorter reads of the pointers, which it then answers too.
	if s.machineDir == "" { // the kernel that would answer is not Linux
		snap.SyscallCall = syscallCall(snap.Syscall, snap.insnBytes(), snap.RIP, raw, maps, readMemo)
	}
	if stackBytes != nil {
		snap.Stack = make([]StackSlot, 0, len(stackBytes)/word)
		for off := 0; off+word <= len(stackBytes); off += word {
			var wide [8]byte
			copy(wide[:], stackBytes[off:off+word])
			val := binary.LittleEndian.Uint64(wide[:])
			slot := StackSlot{
				Offset:  off,
				Address: snap.RSP + uint64(off),
				Value:   val,
				Symbol:  s.syms.resolve(val),
			}
			slot.Class, slot.Chain = TelescopePointer(val, maps, readMemo, s.syms.resolve)
			snap.Stack = append(snap.Stack, slot)
		}
	}
	for i := range snap.Registers {
		if r := &snap.Registers[i]; r.Name != "RIP" {
			r.Symbol = s.syms.resolve(r.Value)
			r.Class, r.Chain = TelescopePointer(r.Value, maps, readMemo, s.syms.resolve)
		}
	}
	snap.BreakpointAddrs = s.breakpointAddrs()
	snap.BreakpointsHere = s.sourceBreakpointsAt(snap.RIP)
	snap.Breakpoint = s.breakpointByNum(extractField(stoppedLine, "bkptno"))
	var currentInsn string
	var currentCall bool
	for _, dl := range snap.Disasm {
		if dl.Address == snap.RIP {
			currentInsn, currentCall = dl.Text, isCall(dl.Bytes)
			if br, ok := ExplainBranch(dl.Text, snap.Flags, snap.Registers); ok {
				snap.Branch = br
			}
			break
		}
	}
	snap.CurrentInsn = currentInsn
	s.recordMu.Lock()
	single := s.lastExecSingle
	if !preserveDelta {
		s.lastExecSingle = false
	}
	s.recordMu.Unlock()
	// Only a lone forward instruction owns the flag delta; after a reverse step,
	// Continue, Step Out, or a `next` over a call the delta spans other code.
	if !preserveDelta && single && !s.lastInsnCall {
		snap.PreviousInsn = s.lastInsnText
	}
	if !preserveDelta && snap.StopReason != "entry" && snap.PreviousInsn != "" {
		snap.FlagReasons = ExplainFlagChanges(snap.PreviousInsn, snap.Flags)
	}
	if !preserveDelta {
		s.lastInsnText, s.lastInsnCall = currentInsn, currentCall
	}
	s.noteReverseStop(&snap)
	s.noteReplayStop(ctx, &snap, stoppedLine, preserveDelta)
	if !preserveDelta {
		s.checkRecordCap(ctx)
	}
	snap.Record = s.currentRecordStatus()
	if isFatalSignal(snap.Signal) && s.replay {
		snap.Crash = replayCrash(&snap, raw) // never $_siginfo here
	} else if isFatalSignal(snap.Signal) && s.machineDir == "" {
		var siCode int
		if cRec, cErr := s.conn.command(ctx, `-data-evaluate-expression "(int)$_siginfo.si_code"`); cErr == nil {
			siCode, _ = strconv.Atoi(strings.TrimSpace(extractField(cRec.Line, "value")))
		}
		var faultAddr uint64
		if aRec, aErr := s.conn.command(ctx, `-data-evaluate-expression "(unsigned long)$_siginfo._sifields._sigfault.si_addr"`); aErr == nil {
			faultAddr, _ = strconv.ParseUint(strings.TrimSpace(extractField(aRec.Line, "value")), 0, 64)
		}
		snap.Crash = ExplainCrash(snap.Signal, siCode, faultAddr, snap.RIP, currentInsn, maps)
	}

	var frames []stackFrame
	if frRec, frErr := s.conn.command(ctx, "-stack-list-frames 0 1"); frErr == nil {
		frames = parseStackFrames(frRec.Line)
	}
	readQword := func(addr uint64) (uint64, bool) {
		rawBytes, rErr := s.readMemory(ctx, fmt.Sprintf("0x%x", addr), 8)
		if rErr != nil || len(rawBytes) < 8 {
			return 0, false
		}
		return binary.LittleEndian.Uint64(rawBytes[:8]), true
	}
	no64 := machine != nil && machine.Bits != 64
	if no64 {
		s.shadow.invalidate(machine.only64("calls are checked"))
	}
	if preserveDelta || no64 {
		// Report validity but no findings: a republish of the same stop would
		// report them twice, and the checks know only 64-bit code.
		snap.ABI = s.shadow.report(nil)
	} else {
		snap.ABI = s.shadow.onStop(snap.RIP, snap.RSP, calleeSavedValues(raw), readQword, isOutermostFrame(frames))
		if snap.Crash != nil {
			snap.ABI.Violations = append(snap.ABI.Violations, s.shadow.misalignedFrames()...)
		}
	}
	snap.StepOut = decideStepOut(frames, &s.shadow, readQword)
	if no64 {
		snap.StepOut = StepOutState{Reason: machine.only64("Step Out works")}
	}
	if s.machineDir == "" {
		s.unwind(ctx, &snap, preserveDelta)
	} else {
		snap.FramesReason = "call frames are not shown on an emulated machine"
		if machineErr != nil {
			snap.FramesReason = "shown as 64-bit code: " + machineErr.Error()
		}
	}

	s.lastDisasm = snap.Disasm
	if snap.File == "" && snap.Line == 0 {
		for _, dl := range snap.Disasm {
			if dl.Address == snap.RIP && dl.File != "" && dl.Line > 0 {
				snap.File = dl.File
				snap.Line = dl.Line
				break
			}
		}
	}
	s.lastRIP = snap.RIP
	s.lastRSP = snap.RSP
	s.lastCalleeSaved = calleeSavedValues(raw)
	s.lastStepOut = snap.StepOut
	s.lastSnap = snap
	return snap, nil
}

// insnBytes returns the bytes of the current instruction, or nil.
func (snap *Snapshot) insnBytes() []byte {
	if i := slices.IndexFunc(snap.Disasm, func(l DisasmLine) bool { return l.Address == snap.RIP }); i >= 0 {
		return snap.Disasm[i].Bytes
	}
	return nil
}

// AtCall reports whether the current instruction is a call.
func (snap *Snapshot) AtCall() bool { return isCall(snap.insnBytes()) }

// startupCommands returns the MI commands that configure GDB before the
// inferior runs. mi-async comes first so execution commands return at once
// and the target can be interrupted. raw-values keeps GDB from looking for a
// Python pretty-printer for each vector register: those lookups pile up, and
// every stop of a session takes longer than the last. Failures of settings that
// older GDB releases may lack are tolerated (see optionalStartup).
func startupCommands(spec LaunchSpec) []string {
	flavor := "att"
	if spec.Syntax == "intel" {
		flavor = "intel"
	}
	cmds := []string{
		"-gdb-set mi-async on",
		"-gdb-set style enabled off",
		"-gdb-set debuginfod enabled off",
		"-gdb-set print repeats 0",
		"-gdb-set print raw-values on",
		"-gdb-set confirm off",
		"-gdb-set pagination off",
		"-gdb-set disassembly-flavor " + flavor,
	}
	if spec.TTY != "" {
		cmds = append(cmds, "-inferior-tty-set "+miQuote(spec.TTY))
	}
	return cmds
}

// pinShell returns environ with SHELL forced to shell, plus the console command
// that gives the debugged program its original SHELL back (empty when the
// original cannot be passed on a single CLI line).
//
// GDB starts the program through the SHELL of its own process, which must be the
// session's launcher rather than the login shell. GDB copies its environment for
// the program at startup, so the program would otherwise see the pinned value;
// the restore command undoes that.
func pinShell(environ []string, shell string) (env []string, restore string) {
	env = make([]string, 0, len(environ)+1)
	orig, found := "", false
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, "SHELL="); ok {
			orig, found = v, true
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "SHELL="+shell)
	switch {
	case !found:
		restore = `-interpreter-exec console "unset environment SHELL"`
	case !strings.ContainsFunc(orig, unicode.IsControl):
		restore = "-interpreter-exec console " + miQuote("set environment SHELL="+orig)
	}
	return env, restore
}

// optionalStartup reports whether a failing startup command may be ignored.
func optionalStartup(mi string) bool {
	return strings.HasPrefix(mi, "-gdb-set style ") ||
		strings.HasPrefix(mi, "-gdb-set debuginfod ") ||
		strings.HasPrefix(mi, "-gdb-set print repeats ") ||
		strings.HasPrefix(mi, "-gdb-set print raw-values ")
}

// entryCommands returns the commands that start the inferior. All but the last
// only configure; the last resumes the inferior and is the one that produces
// the first *stopped record.
func entryCommands(spec LaunchSpec) []string {
	if spec.StopAtMain {
		return []string{"-break-insert -t main", "-exec-run"}
	}
	return []string{`-interpreter-exec console "starti"`}
}

// stopReason extracts the stop reason from a *stopped record. The initial
// starti stop is reported by GDB as a "signal 0" stop, which is mapped to
// "entry"; a record without a reason yields "".
func stopReason(line string) string {
	if extractField(line, "signal-name") == "0" {
		return "entry"
	}
	return extractField(line, "reason")
}

var (
	reQuoted  = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
	reRegPair = regexp.MustCompile(`\{number="(\d+)",value="([^"]+)"\}`)
)

func parseQuotedList(line string) []string {
	matches := reQuoted.FindAllStringSubmatch(line, -1)
	res := make([]string, 0, len(matches))
	for _, m := range matches {
		res = append(res, m[1])
	}
	return res
}

// scalarRegs are the registers a snapshot reads besides the SIMD pieces.
var scalarRegs = append(slices.Clone(displayRegOrder), "eflags", "mxcsr", "fctrl", "fstat", "fs_base", "gs_base")

// scalarRegsCommand returns the MI command that reads scalarRegs, given GDB's
// register names in number order. Without numbers GDB also formats every vector
// register, which takes several times as long as the rest of a stop.
func scalarRegsCommand(names []string) string {
	var cmd strings.Builder
	cmd.WriteString("-data-list-register-values --skip-unavailable x")
	for i, name := range names {
		if slices.Contains(scalarRegs, name) {
			cmd.WriteByte(' ')
			cmd.WriteString(strconv.Itoa(i))
		}
	}
	return cmd.String()
}

func parseRegisterValues(line string, names []string) map[string]uint64 {
	res := make(map[string]uint64)
	matches := reRegPair.FindAllStringSubmatch(line, -1)
	for _, m := range matches {
		idx, err := strconv.Atoi(m[1])
		if err != nil || idx < 0 || idx >= len(names) {
			continue
		}
		name := names[idx]
		if name == "" {
			continue
		}
		valStr := strings.TrimPrefix(m[2], "0x")
		if v, err := strconv.ParseUint(valStr, 16, 64); err == nil {
			res[name] = v
		}
	}
	return res
}

func extractField(line, key string) string {
	needle := key + `="`
	searchFrom := 0
	for {
		before, after, ok := strings.Cut(line[searchFrom:], needle)
		if !ok {
			return ""
		}
		matchStart := searchFrom + len(before)
		if matchStart > 0 && isIdentChar(line[matchStart-1]) {
			searchFrom = matchStart + len(needle)
			continue
		}
		return decodeMI(after)
	}
}

// decodeMI decodes the C string whose opening quote came just before s, up to
// its closing quote. GDB writes the bytes of a character outside ASCII one by
// one, some raw and some in octal, and knows \e, so strconv.Unquote does not do.
func decodeMI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s) && s[i] != '"'; i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		if isOctal(s[i]) {
			v := s[i] - '0'
			for n := 1; n < 3 && i+1 < len(s) && isOctal(s[i+1]); n++ {
				i++
				v = v<<3 | (s[i] - '0')
			}
			b.WriteByte(v)
			continue
		}
		if at := strings.IndexByte("abefnrtv", s[i]); at >= 0 {
			b.WriteByte("\a\b\x1b\f\n\r\t\v"[at])
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOctal(c byte) bool { return c >= '0' && c <= '7' }

func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

func unquoteMI(s string) string {
	return decodeMI(strings.TrimPrefix(s, `"`))
}

// miQuote formats s as a C-style double-quoted GDB/MI3 string argument.
func miQuote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := range len(s) {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}

const launcherHeader = `#!/bin/sh
case $2 in 'exec '*) ;; *) SHELL=/bin/sh; exec /bin/sh "$@" ;; esac
`

// launcherScript returns the text of the script GDB starts the program through.
// GDB quotes a program path only when it holds certain characters, so its own
// command line can run another file. The script ignores that line and runs this
// one, in which every word is single-quoted for POSIX sh. Only a NUL byte, which
// no path or argument can hold, is an error.
//
// GDB also runs its console's shell, pipe and make commands through SHELL, so
// anything but a program start ("-c" then "exec ...") is handed to /bin/sh.
func launcherScript(program string, args []string, stdinPath string) (string, error) {
	words := append([]string{program}, args...)
	if stdinPath != "" {
		words = append(words, stdinPath)
	}
	for i, w := range words {
		if strings.ContainsRune(w, 0) {
			return "", fmt.Errorf("cannot run the program: %q contains a NUL byte", w)
		}
		words[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
	}
	if stdinPath != "" {
		words[len(words)-1] = "<" + words[len(words)-1]
	}
	return launcherHeader + "exec " + strings.Join(words, " ") + "\n", nil
}
