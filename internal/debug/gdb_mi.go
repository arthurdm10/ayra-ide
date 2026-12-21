package debug

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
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
	stackPreviewSize = 80 // top 10 qwords (10 * 8 bytes)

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

	// gatherMu guards the register state: both the worker and an exec
	// command that GDB rejected gather snapshots.
	gatherMu sync.Mutex
	regNames []string
	prevRegs map[string]uint64
	prevFlag uint64
	hasPrev  bool
	lastStop string // the last *stopped record, reused to re-gather after a rejected command

	// bpMu serializes breakpoint updates; bpNums maps each breakpoint set in
	// GDB to its GDB number, for -break-delete.
	bpMu   sync.Mutex
	bpNums map[Breakpoint]string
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
	if strings.ContainsAny(spec.WorkDir, "\x00\n\r") {
		return nil, errors.New("working directory contains unsupported control character (NUL/CR/LF)")
	}
	var execArgsCmd string
	if len(spec.Args) > 0 {
		var err error
		execArgsCmd, err = formatExecArguments(spec.Args)
		if err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	e.Stop()

	cmd := exec.Command("gdb", "--interpreter=mi3", "--quiet", "--nx", "--", spec.BinaryPath)
	configureProcessGroup(cmd)
	var restoreShell string
	cmd.Env, restoreShell = pinShell(os.Environ())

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

	s := &gdbSession{
		cmd:      cmd,
		stdin:    stdin,
		stdout:   pr,
		conn:     newMIConn(pr, stdin),
		events:   make(chan Event, eventBuffer),
		dead:     make(chan struct{}),
		finished: make(chan struct{}),
		prevRegs: make(map[string]uint64),
		bpNums:   make(map[Breakpoint]string),
	}
	// Publish before the first command so a concurrent Stop can end startup.
	e.sessMu.Lock()
	prev := e.sess
	e.sess = s
	e.sessMu.Unlock()
	if prev != nil {
		prev.shutdown()
	}
	go e.runEvents(s)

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

	for _, mi := range startupCommands(spec) {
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
	if execArgsCmd != "" {
		// Start through the shell: with startup-with-shell off, GDB 12-16 split
		// the argument string on whitespace and ignore quotes. miExecArg quotes
		// for the shell.
		if err := run("-gdb-set startup-with-shell on"); err != nil {
			return fail(fmt.Errorf("enable startup-with-shell: %w", err))
		}
		if err := run(execArgsCmd); err != nil {
			return fail(fmt.Errorf("set inferior arguments: %w", err))
		}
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
	for {
		rec, ok := s.conn.next()
		if !ok {
			return
		}
		switch rec.Kind {
		case '~', '@', '&':
			s.emit(Event{Kind: EventOutput, Text: rec.Text})
		case '*':
			switch rec.Class {
			case "running":
				s.running.Store(true)
				s.emit(Event{Kind: EventRunning})
			case "stopped":
				if ev, ok := exitEvent(rec.Line); ok {
					s.ended.Store(true)
					s.running.Store(false)
					s.emit(ev)
					ctx, cancel := context.WithTimeout(context.Background(), stopWait)
					_, _ = s.conn.command(ctx, "-gdb-exit")
					cancel()
					return
				}
				s.publishStop(rec.Line)
			}
		}
	}
}

// teardown kills and reaps GDB, then closes the event channel. Reaping first
// means a closed channel guarantees no GDB child is left behind.
func (e *GDBEngine) teardown(s *gdbSession) {
	s.deadOnce.Do(func() { close(s.dead) })
	s.killMu.Lock()
	killProcessGroup(s.cmd) // the unreaped zombie still holds the pid, so this cannot hit a reused one
	s.reaping = true
	s.killMu.Unlock()
	_ = s.stdin.Close()
	_ = s.cmd.Wait()
	_ = s.stdout.Close()
	e.clearSession(s)

	s.emitMu.Lock()
	s.eventsClosed = true
	close(s.events)
	s.emitMu.Unlock()
	close(s.finished)
}

// publishStop gathers the CPU state for a *stopped record, marks the target
// stopped, and emits EventStopped. running is cleared only after the gather
// so a new exec command cannot resume the target mid-read.
func (s *gdbSession) publishStop(stoppedLine string) {
	snap, err := s.snapshot(stoppedLine)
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
	return e.runExec("-exec-step-instruction")
}

// NextInstruction advances the target by a single machine instruction, stepping
// over function calls (-exec-next-instruction).
func (e *GDBEngine) NextInstruction() error {
	return e.runExec("-exec-next-instruction")
}

// Continue resumes target execution until the next breakpoint, signal, or exit.
func (e *GDBEngine) Continue() error {
	return e.runExec("-exec-continue")
}

// runExec sends an execution command and returns once GDB accepted it; the
// resulting stop arrives as an event. If GDB rejects the command the target
// did not move, so its state is re-published as EventStopped for callers that
// already assumed it was running.
func (e *GDBEngine) runExec(mi string) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if !s.running.CompareAndSwap(false, true) {
		return ErrRunning
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	_, err := s.conn.command(ctx, mi)
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*MIError](err); ok && !s.ended.Load() {
		s.gatherMu.Lock()
		last := s.lastStop
		s.gatherMu.Unlock()
		s.publishStop(last)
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
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	_, err := s.conn.command(ctx, "-exec-interrupt")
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

// SetBreakpoints makes the session's breakpoints equal bps: it inserts the
// missing ones (-break-insert --source F --line N) and deletes the removed
// ones (-break-delete). It works while the target runs, as mi-async is on.
// Breakpoints with an empty File or a Line below 1 are ignored. Failures are
// returned joined, one "F:N: <gdb message>" each; the other changes still
// apply. It returns ErrNotActive with no session.
func (e *GDBEngine) SetBreakpoints(bps []Breakpoint) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	return s.setBreakpoints(context.Background(), bps)
}

// breakpointWarning formats joined breakpoint failures as output text with
// every line labeled, since each one names a different breakpoint.
func breakpointWarning(err error) string {
	return "breakpoint " + strings.ReplaceAll(err.Error(), "\n", "\nbreakpoint ") + "\n"
}

// setBreakpoints applies bps as SetBreakpoints describes, each command
// bounded by commandTimeout within ctx.
func (s *gdbSession) setBreakpoints(ctx context.Context, bps []Breakpoint) error {
	s.bpMu.Lock()
	defer s.bpMu.Unlock()

	run := func(mi string) (miRecord, error) {
		cctx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		return s.conn.command(cctx, mi)
	}
	var errs []error
	fail := func(bp Breakpoint, err error) {
		errs = append(errs, fmt.Errorf("%s:%d: %w", bp.File, bp.Line, err))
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
			continue
		}
		delete(s.bpNums, bp)
	}
	for _, bp := range bps {
		if _, set := s.bpNums[bp]; set || !want[bp] {
			continue
		}
		rec, err := run(fmt.Sprintf("-break-insert --source %s --line %d", miQuote(bp.File), bp.Line))
		if err != nil {
			fail(bp, err)
			continue
		}
		s.bpNums[bp] = extractField(rec.Line, "number")
	}
	return errors.Join(errs...)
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

func (s *gdbSession) readMemory(ctx context.Context, addrExpr string, length int) ([]byte, error) {
	rec, err := s.conn.command(ctx, fmt.Sprintf("-data-read-memory-bytes %s %d", addrExpr, length))
	if err != nil {
		return nil, err
	}
	hexData := extractField(rec.Line, "contents")
	if hexData == "" {
		return nil, errors.New("empty response")
	}
	data, err := hex.DecodeString(hexData)
	if err != nil {
		return nil, fmt.Errorf("decode memory hex: %w", err)
	}
	return data, nil
}

// snapshot reads registers, flags, and the top of the stack for the stop
// described by stoppedLine. On error the partial snapshot is still returned.
func (s *gdbSession) snapshot(stoppedLine string) (Snapshot, error) {
	s.gatherMu.Lock()
	defer s.gatherMu.Unlock()
	s.lastStop = stoppedLine

	snap := Snapshot{
		File:       extractField(stoppedLine, "fullname"),
		StopReason: stopReason(stoppedLine),
	}
	if snap.StopReason == "signal-received" {
		snap.Signal = extractField(stoppedLine, "signal-name")
	}
	if n, err := strconv.Atoi(extractField(stoppedLine, "line")); err == nil {
		snap.Line = n
	}

	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	// Read live GPRs, RIP, and RFLAGS.
	regRec, err := s.conn.command(ctx, "-data-list-register-values --skip-unavailable x")
	if err != nil {
		return snap, fmt.Errorf("read registers: %w", err)
	}
	raw := parseRegisterValues(regRec.Line, s.regNames)
	snap.Registers = make([]RegisterEntry, 0, len(displayRegOrder))
	for _, name := range displayRegOrder {
		val := raw[name]
		snap.Registers = append(snap.Registers, RegisterEntry{
			Name:    strings.ToUpper(name),
			Value:   val,
			Changed: s.hasPrev && s.prevRegs[name] != val,
		})
	}
	snap.RIP = raw["rip"]
	snap.RSP = raw["rsp"]
	snap.RBP = raw["rbp"]

	eflags := raw["eflags"]
	snap.Flags = make([]FlagEntry, 0, len(flagDefs))
	for _, fd := range flagDefs {
		isSet := ((eflags >> fd.bit) & 1) == 1
		wasSet := ((s.prevFlag >> fd.bit) & 1) == 1
		snap.Flags = append(snap.Flags, FlagEntry{
			Name:    fd.name,
			Bit:     fd.bit,
			Set:     isSet,
			Changed: s.hasPrev && isSet != wasSet,
		})
	}

	s.prevRegs = raw
	s.prevFlag = eflags
	s.hasPrev = true

	// Read top 10 stack qwords (80 bytes) at $rsp; a failure leaves Stack empty.
	if snap.RSP != 0 {
		if rawBytes, err := s.readMemory(ctx, "$rsp", stackPreviewSize); err == nil {
			snap.Stack = make([]StackSlot, 0, len(rawBytes)/8)
			for off := 0; off+8 <= len(rawBytes); off += 8 {
				snap.Stack = append(snap.Stack, StackSlot{
					Offset:  off,
					Address: snap.RSP + uint64(off),
					Value:   binary.LittleEndian.Uint64(rawBytes[off : off+8]),
				})
			}
		}
	}
	return snap, nil
}

// startupCommands returns the MI commands that configure GDB before the
// inferior runs. mi-async comes first so execution commands return at once
// and the target can be interrupted. Failures of the style and debuginfod
// settings are tolerated (see optionalStartup) because older GDB releases lack
// them.
func startupCommands(spec LaunchSpec) []string {
	flavor := "att"
	if spec.Syntax == "intel" {
		flavor = "intel"
	}
	cmds := []string{
		"-gdb-set mi-async on",
		"-gdb-set style enabled off",
		"-gdb-set debuginfod enabled off",
		"-gdb-set confirm off",
		"-gdb-set pagination off",
		"-gdb-set disassembly-flavor " + flavor,
	}
	if spec.TTY != "" {
		cmds = append(cmds, "-inferior-tty-set "+miQuote(spec.TTY))
	}
	return cmds
}

// pinShell returns environ with SHELL forced to /bin/sh, plus the console
// command that gives the debugged program its original SHELL back (empty when
// the original cannot be passed on a single CLI line).
//
// GDB starts the program through the SHELL of its own process, and miExecArg
// quotes arguments for POSIX sh only. Pinning keeps launches independent of
// the login shell (fish, nushell, or a wrapper that execs twice would break
// them). GDB copies its environment for the program at startup, so the program
// would otherwise see /bin/sh; the restore command undoes that.
func pinShell(environ []string) (env []string, restore string) {
	env = make([]string, 0, len(environ)+1)
	orig, found := "", false
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, "SHELL="); ok {
			orig, found = v, true
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "SHELL=/bin/sh")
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
	return strings.HasPrefix(mi, "-gdb-set style ") || strings.HasPrefix(mi, "-gdb-set debuginfod ")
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
		var b strings.Builder
		for i := 0; i < len(after); i++ {
			if after[i] == '\\' && i+1 < len(after) {
				i++
				switch after[i] {
				case 'n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				case 'r':
					b.WriteByte('\r')
				default:
					b.WriteByte(after[i])
				}
				continue
			}
			if after[i] == '"' {
				break
			}
			b.WriteByte(after[i])
		}
		return b.String()
	}
}

func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

func unquoteMI(s string) string {
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return strings.Trim(s, `"`)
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

// miExecArg quotes one argument for GDB's `-exec-arguments`, which stores its
// text verbatim as the inferior's argument string. The program is started
// through the shell (older GDBs cannot split quoted arguments any other way),
// so the argument is wrapped in POSIX single quotes, inside which nothing
// expands. Control characters NUL, CR, and LF are rejected to prevent MI line
// injection and silent truncation.
func miExecArg(s string) (string, error) {
	if strings.ContainsAny(s, "\x00\n\r") {
		return "", errors.New("inferior argument contains unsupported control character (NUL/CR/LF)")
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'", nil
}

// formatExecArguments builds a `-exec-arguments` MI command string for args.
func formatExecArguments(args []string) (string, error) {
	quoted := make([]string, len(args))
	for i, arg := range args {
		q, err := miExecArg(arg)
		if err != nil {
			return "", fmt.Errorf("arg %d: %w", i, err)
		}
		quoted[i] = q
	}
	return "-exec-arguments " + strings.Join(quoted, " "), nil
}
