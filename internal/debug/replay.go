package debug

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/arch/x86/x86asm"
)

var (
	errReplaySyscalls = fmt.Errorf("syscall catchpoints are not available in an rr replay: %w", errors.ErrUnsupported)
	errReplayReverse  = errors.New("exec-direction cannot be set to reverse in an rr replay: use reverse-stepi, reverse-continue or the ← buttons")
	errReplaySiginfo  = errors.New("$_siginfo cannot be read in an rr replay: it holds wrong values, and reading it stops reverse stepping from working")
)

var (
	reSiginfo     = regexp.MustCompile(`\$_siginfo\b`)
	reSetReverse  = regexp.MustCompile(`\b(?:set|w|with)\s+exec-di\w*\s+r`)
	reConvenience = regexp.MustCompile(`^\$([A-Za-z_]\w*)$`)
	reIdentifier  = regexp.MustCompile(`^[A-Za-z_]\w*`)
)

// Console commands, each as its full name and its shortest abbreviation. An
// ambiguous one, which GDB refuses anyway, may match too.
var (
	forwardCommands = [][2]string{
		{"continue", "co"}, {"step", "s"}, {"stepi", "stepi"}, {"next", "n"}, {"nexti", "nexti"}, {"finish", "fin"},
		{"until", "u"}, {"advance", "adv"}, {"jump", "j"}, {"signal", "sig"},
		{"c", "c"}, {"fg", "fg"}, {"si", "si"}, {"ni", "ni"},
	}
	// startCommands start the program again.
	startCommands = [][2]string{{"run", "r"}, {"start", "start"}}
	// expressionCommands evaluate an expression.
	expressionCommands = [][2]string{
		{"print", "p"}, {"printf", "printf"}, {"inspect", "ins"}, {"call", "cal"},
		{"output", "ou"}, {"display", "disp"}, {"x", "x"},
	}
)

// namesCommand reports whether word names one of commands.
func namesCommand(word string, commands ...[2]string) bool {
	return slices.ContainsFunc(commands, func(c [2]string) bool {
		return strings.HasPrefix(c[0], word) && strings.HasPrefix(word, c[1])
	})
}

// replayRefusal returns why the console command cmd must not run in an rr
// replay, or nil. rr drops writes to the program while GDB reports success,
// reading $_siginfo breaks later reverse commands, and running on from the end
// of the recording ends the session. Going backward unnoticed can end it at the
// start. isRegister tells a register from a convenience variable, which GDB keeps
// to itself. It reads only the text of cmd; replayResolver finds what cmd runs.
func replayRefusal(cmd string, atEnd bool, isRegister func(string) bool) error {
	if reSiginfo.MatchString(cmd) {
		return errReplaySiginfo
	}
	if reSetReverse.MatchString(cmd) {
		return errReplayReverse
	}
	cmd, _ = innerCommand(cmd)
	word, rest := commandWord(cmd)
	forward := namesCommand(word, forwardCommands...)
	if atEnd && forward {
		return ErrReplayEnd
	}
	// Both write $rip.
	if namesCommand(word, [2]string{"jump", "j"}, [2]string{"return", "ret"}) {
		return ErrReplayReadOnly
	}
	expr, ok := consoleExpression(word, strings.TrimSpace(rest))
	if ok && writesProgram(expr, isRegister) {
		return fmt.Errorf("%w (GDB's own variables, such as $i, can be set)", ErrReplayReadOnly)
	}
	return nil
}

// consoleExpression returns the expression that the command word evaluates.
func consoleExpression(word, rest string) (string, bool) {
	if word == "set" {
		sub, after := commandWord(rest)
		if slices.Contains([]string{"var", "vari", "varia", "variab", "variabl", "variable"}, sub) {
			return strings.TrimSpace(after), true
		}
		// Otherwise it names a setting, unless it can only be an expression.
		if rest != "" && strings.ContainsRune("$*{(", rune(rest[0])) {
			return rest, true
		}
		name := reIdentifier.FindString(rest)
		tail := rest[len(name):]
		member := strings.HasPrefix(tail, "[") || strings.HasPrefix(tail, ".") || strings.HasPrefix(tail, "->")
		tail = strings.TrimSpace(tail)
		op, i := findAssignment(tail)
		return rest, name != "" && (member || op != "" && i == 0 && (op != "++" && op != "--" || tail == op))
	}
	if !namesCommand(word, expressionCommands...) {
		return "", false
	}
	if strings.HasPrefix(rest, "/") { // output format, which needs no space after it
		rest = strings.TrimLeft(rest[1:], "-0123456789abcdefghijklmnopqrstuvwxyz")
	} else if strings.HasPrefix(rest, "-") { // print options end at "--"
		if _, after, found := strings.Cut(rest, "-- "); found {
			rest = after
		}
	}
	return strings.TrimSpace(rest), true
}

// writesProgram reports whether expr assigns to anything but one convenience
// variable.
func writesProgram(expr string, isRegister func(string) bool) bool {
	op, i := findAssignment(expr)
	if op == "" {
		return false
	}
	left, right := strings.TrimSpace(expr[:i]), expr[i+len(op):]
	if next, _ := findAssignment(right); next != "" {
		return true
	}
	if left == "" && (op == "++" || op == "--") {
		left = strings.TrimSpace(right)
	}
	m := reConvenience.FindStringSubmatch(left)
	// pc, sp, fp and ps are registers that GDB does not list.
	return m == nil || isRegister(m[1]) || slices.Contains([]string{"pc", "sp", "fp", "ps"}, m[1])
}

// findAssignment returns the first operator in expr that writes, outside quoted
// text, and its index, or "".
func findAssignment(expr string) (string, int) {
	for i := 0; i < len(expr); i++ {
		if q := expr[i]; q == '"' || q == '\'' {
			for i++; i < len(expr) && expr[i] != q; i++ {
				if expr[i] == '\\' {
					i++
				}
			}
			continue
		}
		// Longest first, so that no comparison is read as an assignment.
		for _, op := range []string{"<<=", ">>=", "==", "!=", "<=", ">=", "<<", ">>", "->", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "="} {
			if !strings.HasPrefix(expr[i:], op) {
				continue
			}
			if !slices.Contains([]string{"==", "!=", "<=", ">=", "<<", ">>", "->"}, op) {
				return op, i
			}
			i += len(op) - 1
			break
		}
	}
	return "", 0
}

// rrReplayArgs returns the `rr` arguments that serve traceDir as a GDB remote
// target on a free port. tty receives the recorded program output; "" leaves it
// on rr's stdout.
func rrReplayArgs(traceDir, tty string) []string {
	args := []string{"replay", "-s", "0"}
	if tty != "" {
		args = append(args, "--tty", tty)
	}
	return append(args, traceDir)
}

var reRRDebugAddr = regexp.MustCompile(`target extended-remote (127\.0\.0\.1:\d+)`)

// parseRRDebugAddr extracts the server address from the launch line rr prints
// once it is listening.
func parseRRDebugAddr(stderrLine string) (addr string, ok bool) {
	m := reRRDebugAddr.FindStringSubmatch(stderrLine)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// replayStopReason is stopReason for an rr replay, where the attach stop has no
// reason, the end of the recording is reported as a SIGKILL, and "signal 0" is
// an interrupt rather than the entry stop.
func replayStopReason(stoppedLine string) (reason, signal string) {
	reason = extractField(stoppedLine, "reason")
	signal = extractField(stoppedLine, "signal-name")
	switch {
	case reason == "":
		return "entry", ""
	case signal == "SIGKILL":
		return "replay-end", ""
	case signal == "0":
		return "signal-received", ""
	}
	return reason, signal
}

var rePerms = regexp.MustCompile(`^[r-][w-][x-][ps]$`)

// parseInfoProcMappings parses the console output of `info proc mappings`, the
// only source of the replayed process's maps.
func parseInfoProcMappings(text string) []ProcMap {
	var out []ProcMap
	for line := range strings.SplitSeq(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || !rePerms.MatchString(fields[4]) {
			continue
		}
		start, err1 := strconv.ParseUint(fields[0], 0, 64)
		end, err2 := strconv.ParseUint(fields[1], 0, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out = append(out, ProcMap{Start: start, End: end, Perms: fields[4], Path: strings.Join(fields[5:], " ")})
	}
	return out
}

// findReplay checks that dir holds a finished rr recording and returns the rr
// executable.
func findReplay(dir string) (string, error) {
	if _, err := os.Stat(filepath.Join(dir, "version")); err != nil || !filepath.IsAbs(dir) {
		return "", fmt.Errorf("no rr recording at %s", dir)
	}
	path, err := exec.LookPath("rr")
	if err != nil {
		return "", errors.New("rr not found on PATH")
	}
	return path, nil
}

// attachReplay starts the replay server, attaches GDB to it and reads the
// start of the recording. The target counts as running until the first
// published stop, so no command can move it before that position is known.
func (s *gdbSession) attachReplay(ctx context.Context, rrPath, trace, tty string) error {
	addr, err := s.serveReplay(ctx, rrPath, trace, tty)
	if err != nil {
		return err
	}
	s.running.Store(true)
	if _, err := s.conn.command(ctx, "-target-select extended-remote "+addr); err != nil {
		return fmt.Errorf("attach to rr replay: %w", err)
	}
	if err := s.readStartState(ctx); err != nil {
		return fmt.Errorf("read the start of the recording: %w", err)
	}
	close(s.startKnown)
	if !s.stopAtMain {
		return nil
	}
	for _, mi := range []string{"-break-insert -t main", "-exec-continue"} {
		if _, err := s.conn.command(ctx, mi); err != nil {
			return fmt.Errorf("gdb entry %q: %w", mi, err)
		}
	}
	return nil
}

// readStartState sets startRegs to every general register and the flags, and
// startCond to a GDB condition that compares them: a program that jumps back to
// its entry point is there with the same $rip and $rsp without being at the start.
func (s *gdbSession) readStartState(ctx context.Context) error {
	s.startRegs = make(map[string]uint64)
	var cond []string
	for _, reg := range append(slices.Clone(displayRegOrder), "eflags") {
		expr := "(long)$" + reg
		if reg == "eflags" {
			expr = "$eflags & 0xffffffff" // GDB cannot cast it
		}
		rec, err := s.conn.command(ctx, "-data-evaluate-expression "+miQuote(expr))
		if err != nil {
			return err
		}
		v, err := strconv.ParseInt(extractField(rec.Line, "value"), 0, 64)
		if err != nil {
			return err
		}
		s.startRegs[reg] = uint64(v)
		cond = append(cond, fmt.Sprintf("(%s) == %d", expr, v))
	}
	s.startCond = strings.Join(cond, " && ")
	s.startPos = s.replayPosition(ctx)
	return nil
}

// replayPos is a place in a recording as rr counts it: the last recorded event
// that has happened and the conditional branches run since the program started.
// Instructions between two branches share one. The zero value means unknown.
type replayPos struct{ event, ticks uint64 }

var (
	reRRReply     = regexp.MustCompile(`received: "([0-9a-f]+)"`)
	reRRPosition  = regexp.MustCompile(`event: (\d+)\s+Current tick: (\d+)`)
	reRRExitEvent = regexp.MustCompile("global_time:(\\d+), event:`EXIT' .*ticks:(\\d+)")
)

// newReplayPos builds a position from the submatches of a regexp, nil for
// no match.
func newReplayPos(m []string) replayPos {
	if m == nil {
		return replayPos{}
	}
	event, err1 := strconv.ParseUint(m[1], 10, 64)
	ticks, err2 := strconv.ParseUint(m[2], 10, 64)
	if err1 != nil || err2 != nil {
		return replayPos{}
	}
	return replayPos{event, ticks}
}

// parseRRPosition reads rr's replies to when and when-ticks. hexName reports
// that rr did not find the commands because it wants their names in hex.
func parseRRPosition(reply string) (pos replayPos, hexName bool) {
	pos = newReplayPos(reRRPosition.FindStringSubmatch(reply))
	// rr 5.7 counts the event that comes next, and later versions the last one.
	if pos.event > 0 && strings.HasPrefix(reply, "Current event:") {
		pos.event--
	}
	return pos, strings.HasPrefix(reply, "Command '") && strings.Contains(reply, "' not found.")
}

// replayPosition asks rr where the replay is. It sends the packets that the
// when and when-ticks commands of `rr gdbinit` do, which need GDB's Python.
func (s *gdbSession) replayPosition(ctx context.Context) replayPos {
	// rr 5.7 wants the name in hex, which later versions die of, and those want a
	// thread behind it.
	for _, format := range []string{"%s:-1", "%x"} {
		var reply []byte
		for _, name := range []string{"when", "when-ticks"} {
			text, err := s.captureConsole(ctx, "maint packet qRRCmd:"+fmt.Sprintf(format, name))
			m := reRRReply.FindStringSubmatch(text)
			if err != nil || m == nil {
				return replayPos{}
			}
			b, _ := hex.DecodeString(m[1])
			reply = append(reply, b...)
		}
		if pos, hexName := parseRRPosition(string(reply)); !hexName {
			return pos
		}
	}
	return replayPos{}
}

// parseRRExit returns the position just before the exit in the output of rr dump.
func parseRRExit(dump string) replayPos {
	pos := newReplayPos(reRRExitEvent.FindStringSubmatch(dump))
	if pos.event > 0 {
		pos.event--
	}
	return pos
}

// recordingEnd returns the position at which rr reports the end of trace, just
// before the recorded exit of process pid: a child may exit after it. It is
// unknown when the recording was cut off.
func recordingEnd(ctx context.Context, rrPath, trace string, pid int) replayPos {
	out, err := exec.CommandContext(ctx, rrPath, "dump", "-t", strconv.Itoa(pid), trace).Output()
	if err != nil {
		return replayPos{}
	}
	return parseRRExit(string(out))
}

// atUnreportedEnd reports whether the replay is at the end of the recording
// although GDB did not say so. Call it holding gatherMu.
func (s *gdbSession) atUnreportedEnd(ctx context.Context) bool {
	if s.endPos == (replayPos{}) {
		s.endPos = recordingEnd(ctx, s.rr.Path, s.rr.Args[len(s.rr.Args)-1], s.ensureInferiorPID(ctx))
	}
	return s.endPos != replayPos{} && s.replayPosition(ctx) == s.endPos
}

// atRecordingStart reports whether snap is the start of the recording: it has
// the registers and flags of the start, and rr does not count it as a later
// pass. When rr does not say, it is not the start: GDB itself refuses to go back
// from there, while a stop wrongly taken for it cuts off the history before it.
// Call it holding gatherMu, once prevFlag is of the same stop.
func (s *gdbSession) atRecordingStart(ctx context.Context, snap *Snapshot) bool {
	for _, r := range snap.Registers {
		if r.Value != s.startRegs[strings.ToLower(r.Name)] {
			return false
		}
	}
	if s.prevFlag != s.startRegs["eflags"] {
		return false
	}
	// Coming back, rr may count the event that led to the start as still ahead.
	pos := s.replayPosition(ctx)
	return pos.event > 0 && pos.ticks == s.startPos.ticks && pos.event <= s.startPos.event
}

// guardStart makes a backward run stop at the start of the recording. GDB
// resumes by itself after a breakpoint that only prints or counts, by stepping
// back one instruction and continuing; rr 5.9 and 5.10 can die when that
// continues from the first instruction. The guard is set anew for each run
// because GDB names the oldest breakpoint at an address, which must be the
// user's.
func (s *gdbSession) guardStart() error {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, fmt.Sprintf("-break-insert -c %s *%#x", miQuote(s.startCond), s.startRegs["rip"]))
	if err != nil {
		return fmt.Errorf("guard the start of the recording: %w", err)
	}
	s.lockBPs()
	s.startGuard = extractField(rec.Line, "number")
	s.bpMu.Unlock()
	return nil
}

// hideStartGuard replaces the guard's name in the text of a stop at it: the user
// did not set that breakpoint.
func (s *gdbSession) hideStartGuard(text string) string {
	s.lockBPs()
	num := s.startGuard
	s.bpMu.Unlock()
	if num == "" {
		return text
	}
	return strings.Replace(text, "Breakpoint "+num+", ", "Reached start of recorded history\n", 1)
}

// dropStartGuard removes the guard of the last backward run, if it is set.
func (s *gdbSession) dropStartGuard() {
	s.lockBPs()
	num := s.startGuard
	s.startGuard = ""
	s.bpMu.Unlock()
	if num == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	// It fails only if the user deleted it in the GDB console.
	_, _ = s.conn.command(ctx, "-break-delete "+num)
}

// serveReplay starts `rr replay` in its own process group and returns the
// address it listens on. teardown kills and reaps it.
func (s *gdbSession) serveReplay(ctx context.Context, rrPath, trace, tty string) (string, error) {
	cmd := exec.Command(rrPath, rrReplayArgs(trace, tty)...)
	configureProcessGroup(cmd)
	errR, errW, err := os.Pipe()
	if err != nil {
		return "", fmt.Errorf("rr stderr pipe: %w", err)
	}
	pipes := []*os.File{errR}
	var outR, outW *os.File
	if tty == "" { // otherwise rr writes the program's output to the tty
		if outR, outW, err = os.Pipe(); err != nil {
			_ = errR.Close()
			_ = errW.Close()
			return "", fmt.Errorf("rr stdout pipe: %w", err)
		}
		cmd.Stdout = outW
		pipes = append(pipes, outR)
	}
	cmd.Stderr = errW

	ready := make(chan string, 1)
	exited := make(chan string, 1)
	// Starting under killMu means a concurrent Stop either sees rr or stops us
	// from starting it.
	s.killMu.Lock()
	if s.isDead() {
		err = ErrNotActive
	} else {
		err = cmd.Start()
	}
	// rr holds its own copies; ours would keep the pipes from reaching EOF
	// when it exits.
	_ = errW.Close()
	if outW != nil {
		_ = outW.Close()
	}
	if err != nil {
		s.killMu.Unlock()
		for _, f := range pipes {
			_ = f.Close()
		}
		return "", fmt.Errorf("start rr replay: %w", err)
	}
	s.rr, s.rrPipes = cmd, pipes
	s.rrIO.Go(func() { s.readReplayLog(errR, ready, exited) })
	if outR != nil {
		s.rrIO.Go(func() { _, _ = io.Copy(outputWriter{s}, outR) })
	}
	s.killMu.Unlock()

	select {
	case addr := <-ready:
		return addr, nil
	case text := <-exited:
		return "", fmt.Errorf("rr replay exited: %s", strings.TrimSpace(text))
	case <-ctx.Done():
		return "", ctx.Err()
	case <-s.dead:
		return "", ErrNotActive
	}
}

// readReplayLog forwards rr's stderr as output, sending the server address on
// ready once, or everything rr said on exited if it never listens.
func (s *gdbSession) readReplayLog(r io.Reader, ready, exited chan<- string) {
	var before strings.Builder
	listening := false
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text() + "\n"
		if listening {
			s.emit(Event{Kind: EventOutput, Text: line})
			continue
		}
		addr, ok := parseRRDebugAddr(line)
		if !ok {
			// It introduces the command line, which is consumed here.
			if strings.TrimSpace(line) == "Launch debugger with" {
				continue
			}
			before.WriteString(line)
			continue
		}
		listening = true
		ready <- addr // first: nothing reads events until Start returns
		if before.Len() > 0 {
			s.emit(Event{Kind: EventOutput, Text: before.String()})
		}
	}
	_, _ = io.Copy(io.Discard, r) // an over-long line must not block rr
	if !listening {
		exited <- before.String()
	}
}

// outputWriter emits what is written to it as EventOutput.
type outputWriter struct{ s *gdbSession }

func (w outputWriter) Write(p []byte) (int, error) {
	w.s.emit(Event{Kind: EventOutput, Text: string(p)})
	return len(p), nil
}

// replayMaps returns the replayed process's memory maps, nil if GDB cannot
// list them.
func (s *gdbSession) replayMaps(ctx context.Context) []ProcMap {
	text, err := s.captureConsole(ctx, "info proc mappings")
	if err != nil {
		return nil
	}
	return parseInfoProcMappings(text)
}

func (s *gdbSession) atReplayEnd() bool {
	s.recordMu.Lock()
	defer s.recordMu.Unlock()
	return s.atHistoryEnd
}

// noteReplayStop parks a replay at either end of its recording, where one more
// step would end the session. It reads the raw *stopped record, because a
// republished stop reports "refresh". Call it after noteReverseStop, holding
// gatherMu.
func (s *gdbSession) noteReplayStop(ctx context.Context, snap *Snapshot, stoppedLine string, republish bool) {
	if !s.replay {
		return
	}
	reason, _ := replayStopReason(stoppedLine)
	interrupted := extractField(stoppedLine, "signal-name") == "0"
	s.recordMu.Lock()
	backward, parked, wasAtEnd := s.lastExecReverse, s.atHistoryStart, s.atHistoryEnd
	s.recordMu.Unlock()
	// GDB does not always say a reverse command reached the start, so compare
	// the state too. A typed "run" is back there after what looks like an
	// interrupt.
	atStart := (backward || republish || interrupted) && s.atRecordingStart(ctx, snap) || backward && parked
	// An interrupt that takes effect at the end hides it, and so does a command
	// that does not move ("rsi 0").
	atEnd := reason == "replay-end" ||
		(interrupted || wasAtEnd && snap.Signal == "" && snap.RIP == s.lastRIP) && s.atUnreportedEnd(ctx)

	s.recordMu.Lock()
	defer s.recordMu.Unlock()
	s.atHistoryEnd = atEnd
	s.atHistoryStart = atStart || reason == "entry"
	switch {
	case s.atHistoryEnd:
		if !republish {
			snap.StopReason = "replay-end"
		}
		s.recordMsg = ErrReplayEnd.Error()
	case atStart && reason != "entry":
		snap.Signal = ""
		if !republish {
			snap.StopReason = "no-history"
		}
		s.recordMsg = "Reached start of recorded history"
	default:
		s.recordMsg = ""
	}
}

// replayCrash explains a fatal signal at the stop snap without $_siginfo, which
// in a replay holds wrong values and, once read, disables reverse execution.
// The fault address comes from the instruction and the registers instead, and
// is left out when they do not settle it. regs holds the registers by GDB name.
func replayCrash(snap *Snapshot, regs map[string]uint64) *CrashInfo {
	var code int
	var addr uint64
	known := false
	switch snap.Signal {
	case "SIGSEGV":
		code, addr, known = faultAddress(snap, regs)
	case "SIGFPE":
		if inst, ok := decodeAtRIP(snap); ok && (inst.Op == x86asm.DIV || inst.Op == x86asm.IDIV) {
			code, addr, known = fpeIntDiv, snap.RIP, true
		}
	case "SIGILL":
		addr, known = snap.RIP, true // Linux reports the instruction
	case "SIGABRT": // its text needs neither
		known = true
	}
	if known {
		return ExplainCrash(snap.Signal, code, addr, snap.RIP, snap.CurrentInsn, snap.VMMap)
	}
	return &CrashInfo{
		Signal:  snap.Signal,
		Insn:    strings.TrimSpace(snap.CurrentInsn),
		Summary: snap.Signal + " at this instruction (an rr replay does not report the fault address, and the instruction does not show it)",
		Hint:    "Step backward to see how the operands got their values.",
	}
}

// decodeAtRIP decodes the instruction at the stop, as decodeInsn does.
func decodeAtRIP(snap *Snapshot) (x86asm.Inst, bool) {
	i := slices.IndexFunc(snap.Disasm, func(l DisasmLine) bool { return l.Address == snap.RIP })
	if i < 0 {
		return x86asm.Inst{}, false
	}
	return decodeInsn(snap.Disasm[i].Bytes)
}

// decodeInsn decodes the instruction that code starts with. It refuses VEX and
// EVEX encodings, which x86asm does not decode reliably, and what x86asm does
// not know: for that it returns no error, only Op 0. code may be cut short.
func decodeInsn(code []byte) (inst x86asm.Inst, ok bool) {
	defer func() {
		if recover() != nil { // x86asm reads past the end of a cut VEX or EVEX prefix
			inst, ok = x86asm.Inst{}, false
		}
	}()
	inst, err := x86asm.Decode(code, 64)
	if err != nil || inst.Op == 0 || slices.ContainsFunc(inst.Prefix[:], func(p x86asm.Prefix) bool { return p.IsVEX() || p.IsEVEX() }) {
		return x86asm.Inst{}, false
	}
	return inst, true
}

// canonicalAddr reports whether the top bits of p repeat bit 47.
func canonicalAddr(p uint64) bool { return int64(p<<16)>>16 == int64(p) }

// memAccess is one memory operand, explicit or implied, of an instruction.
type memAccess struct {
	addr    uint64
	size    int
	write   bool // it certainly writes
	aligned bool // the address must be a multiple of size
}

// fault reports whether the access faults under maps, with the si_code and
// si_addr that Linux would report. A code of 0 means it cannot be told.
func (a memAccess) fault(maps []ProcMap) (code int, addr uint64, faults bool) {
	last := a.addr + uint64(a.size) - 1
	if a.aligned && a.addr%uint64(a.size) != 0 || !canonicalAddr(a.addr) || !canonicalAddr(last) {
		return siKernel, 0, true // the CPU faults before it looks up the page
	}
	// An access over a page boundary faults at the start of the bad page.
	for _, p := range []uint64{a.addr, max(a.addr, last&^(nullPageEnd-1))} {
		m, ok := findMapping(maps, p)
		if !ok {
			return segvMapErr, p, true
		}
		r, w, x := strings.ContainsRune(m.Perms, 'r'), strings.ContainsRune(m.Perms, 'w'), strings.ContainsRune(m.Perms, 'x')
		switch {
		case !r && !w && !x || a.write && !w:
			return segvAccErr, p, true
		case !r && !w: // execute-only pages may or may not be readable
			return 0, 0, true
		}
	}
	return 0, 0, false
}

// faultAddress returns the si_code and si_addr of a SIGSEGV at the stop. It is
// false unless exactly one memory access of the instruction faults under the
// memory maps.
func faultAddress(snap *Snapshot, regs map[string]uint64) (code int, addr uint64, ok bool) {
	if len(snap.VMMap) == 0 {
		return 0, 0, false
	}
	if !canonicalAddr(snap.RIP) {
		return siKernel, 0, true // the kernel reports no address for it
	}
	if m, mapped := findMapping(snap.VMMap, snap.RIP); !mapped {
		return segvMapErr, snap.RIP, true // the instruction could not be fetched
	} else if !strings.ContainsRune(m.Perms, 'x') {
		return segvAccErr, snap.RIP, true
	}
	inst, ok := decodeAtRIP(snap)
	if !ok {
		return 0, 0, false
	}
	accesses, ok := memAccesses(inst, snap.RIP, regs)
	if !ok {
		return 0, 0, false
	}
	found := 0
	for _, a := range accesses {
		if c, p, faults := a.fault(snap.VMMap); faults {
			found++
			code, addr = c, p
		}
	}
	if found != 1 || code == 0 {
		return 0, 0, false
	}
	return code, addr, true
}

// memAccesses lists the memory that inst reads and writes at the stop. It is
// false when one of them cannot be worked out. An instruction it knows nothing
// about has none.
func memAccesses(inst x86asm.Inst, rip uint64, regs map[string]uint64) ([]memAccess, bool) {
	// value returns the 64-bit register that holds r.
	value := func(r x86asm.Reg) (uint64, bool) {
		switch {
		case r >= x86asm.AX && r <= x86asm.R15W:
			r += x86asm.RAX - x86asm.AX
		case r >= x86asm.EAX && r <= x86asm.R15L:
			r += x86asm.RAX - x86asm.EAX
		}
		v, known := regs[strings.ToLower(r.String())]
		return v, known
	}
	// An address-size prefix cuts every address to 32 bits.
	mask := ^uint64(0)
	if inst.AddrSize == 32 {
		mask = 1<<32 - 1
	}
	stackSize := 8
	if inst.DataSize == 16 {
		stackSize = 2
	}
	// Only fs and gs have a base in 64-bit code.
	var segBase uint64
	for _, p := range inst.Prefix {
		var name string
		switch p & 0xff {
		case x86asm.PrefixFS:
			name = "fs_base"
		case x86asm.PrefixGS:
			name = "gs_base"
		default:
			continue
		}
		base, known := regs[name]
		if !known {
			return nil, false
		}
		segBase = base
	}

	var out []memAccess
	op := inst.Op.String()
	switch inst.Op {
	case x86asm.MOVSB, x86asm.MOVSW, x86asm.MOVSD, x86asm.MOVSQ, x86asm.CMPSB, x86asm.CMPSW, x86asm.CMPSD, x86asm.CMPSQ,
		x86asm.STOSB, x86asm.STOSW, x86asm.STOSD, x86asm.STOSQ, x86asm.SCASB, x86asm.SCASW, x86asm.SCASD, x86asm.SCASQ,
		x86asm.LODSB, x86asm.LODSW, x86asm.LODSD, x86asm.LODSQ:
		size := map[byte]int{'B': 1, 'W': 2, 'D': 4, 'Q': 8}[op[len(op)-1]]
		src := memAccess{addr: segBase + regs["rsi"]&mask, size: size}
		dst := memAccess{addr: regs["rdi"] & mask, size: size}
		switch op[:len(op)-1] {
		case "MOVS":
			dst.write = true
			return []memAccess{src, dst}, true
		case "CMPS":
			return []memAccess{src, dst}, true
		case "STOS":
			dst.write = true
			return []memAccess{dst}, true
		case "SCAS":
			return []memAccess{dst}, true
		}
		return []memAccess{src}, true
	case x86asm.PUSH, x86asm.PUSHF, x86asm.PUSHFQ, x86asm.CALL:
		out = append(out, memAccess{addr: regs["rsp"] - uint64(stackSize), size: stackSize, write: true})
	case x86asm.POP, x86asm.POPF, x86asm.POPFQ, x86asm.RET:
		out = append(out, memAccess{addr: regs["rsp"], size: stackSize})
	case x86asm.LEAVE:
		return []memAccess{{addr: regs["rbp"], size: stackSize}}, true
	case x86asm.LEA, x86asm.NOP, x86asm.PREFETCHNTA, x86asm.PREFETCHT0, x86asm.PREFETCHT1, x86asm.PREFETCHT2, x86asm.PREFETCHW:
		return nil, true
	case x86asm.LCALL, x86asm.LJMP, x86asm.LRET, x86asm.ENTER:
		return nil, false
	case x86asm.XLATB:
		return []memAccess{{addr: segBase + (regs["rbx"]+regs["rax"]&0xff)&mask, size: 1}}, true
	}

	for i, arg := range inst.Args {
		mem, isMem := arg.(x86asm.Mem)
		if !isMem {
			continue
		}
		size := inst.MemBytes
		// x86asm does not extend the sign of a displacement that has no base. The
		// address in a movabs (opcodes a0 to a3) has none.
		if mem.Base == 0 && mem.Disp>>32 == 0 && inst.Opcode>>26 != 0xa0>>2 {
			mem.Disp = int64(int32(mem.Disp))
		}
		addr := uint64(mem.Disp)
		switch inst.Op {
		case x86asm.PUSH, x86asm.POP, x86asm.CALL, x86asm.JMP:
			size = stackSize
		case x86asm.BT, x86asm.BTS, x86asm.BTR, x86asm.BTC:
			if bit, isReg := inst.Args[1].(x86asm.Reg); isReg {
				// The signed bit number reaches beyond the operand.
				v, known := value(bit)
				if !known {
					return nil, false
				}
				unused := 64 - inst.DataSize
				n := int64(v<<unused) >> unused
				size = inst.DataSize / 8
				addr += uint64(n >> bits.TrailingZeros(uint(inst.DataSize)) * int64(size))
			}
		}
		// pop computes an rsp-relative destination after moving rsp.
		if size == 0 ||
			inst.Op == x86asm.POP && (mem.Base == x86asm.RSP || mem.Base == x86asm.ESP) {
			return nil, false
		}
		for _, part := range []struct {
			reg   x86asm.Reg
			scale uint64
		}{{mem.Base, 1}, {mem.Index, uint64(mem.Scale)}} {
			switch part.reg {
			case 0:
				continue
			case x86asm.RIP, x86asm.EIP:
				addr += rip + uint64(inst.Len)
				continue
			}
			v, known := value(part.reg)
			if !known {
				return nil, false
			}
			addr += v * part.scale
		}
		out = append(out, memAccess{
			addr:  segBase + addr&mask,
			size:  size,
			write: i == 0 && writesFirstOperand(inst.Op),
			// Legacy SSE takes only aligned 16-byte operands, but for these.
			aligned: size == 16 && !slices.Contains([]x86asm.Op{x86asm.MOVUPS, x86asm.MOVUPD, x86asm.MOVDQU, x86asm.LDDQU,
				x86asm.PCMPESTRI, x86asm.PCMPESTRM, x86asm.PCMPISTRI, x86asm.PCMPISTRM}, inst.Op),
		})
	}
	return out, true
}

// writesFirstOperand reports whether op certainly writes a memory operand in
// first position. A write to a read-only page by an op missing here only leaves
// the address unknown.
func writesFirstOperand(op x86asm.Op) bool {
	if strings.HasPrefix(op.String(), "SET") {
		return true
	}
	switch op {
	case x86asm.MOV, x86asm.MOVNTI, x86asm.ADD, x86asm.SUB, x86asm.ADC, x86asm.SBB, x86asm.AND, x86asm.OR, x86asm.XOR,
		x86asm.INC, x86asm.DEC, x86asm.NEG, x86asm.NOT, x86asm.SHL, x86asm.SHR, x86asm.SAR, x86asm.ROL, x86asm.ROR,
		x86asm.XCHG, x86asm.XADD, x86asm.CMPXCHG, x86asm.POP, x86asm.MOVUPS, x86asm.MOVAPS, x86asm.MOVDQU,
		x86asm.MOVDQA, x86asm.MOVSD_XMM, x86asm.MOVSS, x86asm.MOVQ, x86asm.MOVD:
		return true
	}
	return false
}
