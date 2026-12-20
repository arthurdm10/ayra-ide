package debug

import (
	"bufio"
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
)

const (
	minReadMemoryLen = 1
	maxReadMemoryLen = 4096
	stackPreviewSize = 80 // top 10 qwords (10 * 8 bytes)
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

// gdbSession encapsulates one live GDB subprocess and separates command I/O
// serialization (opMu) from asynchronous termination (killMu/stdinMu) so
// Stop can kill a blocked Start/Continue/Step immediately without deadlocking.
type gdbSession struct {
	// opMu serializes MI2 command/response exchange and protects parser state.
	opMu     sync.Mutex
	token    int
	regNames []string
	prevRegs map[string]uint64
	prevFlag uint64
	hasPrev  bool

	cmd     *exec.Cmd
	stdout  *os.File
	scanner *bufio.Scanner

	stdinMu     sync.Mutex
	stdin       io.WriteCloser
	stdinClosed bool

	killMu   sync.Mutex
	reaping  bool
	stopped  atomic.Bool
	reapOnce sync.Once
}

func (s *gdbSession) writeMI(line string) error {
	s.stdinMu.Lock()
	defer s.stdinMu.Unlock()
	if s.stdinClosed || s.stdin == nil {
		return ErrNotActive
	}
	_, err := io.WriteString(s.stdin, line)
	return err
}

func (s *gdbSession) closeStdin(sendExit bool) {
	s.stdinMu.Lock()
	defer s.stdinMu.Unlock()
	if s.stdinClosed || s.stdin == nil {
		return
	}
	s.stdinClosed = true
	if sendExit {
		_, _ = io.WriteString(s.stdin, "-gdb-exit\n")
	}
	_ = s.stdin.Close()
}

// kill terminates the GDB process group without acquiring opMu so any goroutine
// blocked on scanner.Scan wakes up with EOF immediately.
func (s *gdbSession) kill() {
	s.stopped.Store(true)
	s.killMu.Lock()
	if !s.reaping {
		killProcessGroup(s.cmd)
	}
	s.killMu.Unlock()
	s.closeStdin(false)
}

// reapLocked waits for the GDB process exactly once and closes stdout.
// Callers must hold s.opMu so no scanner.Scan call is active concurrently.
func (s *gdbSession) reapLocked(graceful bool) {
	s.reapOnce.Do(func() {
		s.stopped.Store(true)
		s.closeStdin(graceful)

		s.killMu.Lock()
		if !s.reaping {
			killProcessGroup(s.cmd)
			s.reaping = true
		}
		s.killMu.Unlock()

		_ = s.cmd.Wait()
		if s.stdout != nil {
			_ = s.stdout.Close()
		}
	})
}

// close terminates the session immediately and waits until the child process
// has been reaped. Safe to call concurrently with blocked MI2 operations.
func (s *gdbSession) close() {
	s.kill()
	s.opMu.Lock()
	s.reapLocked(false)
	s.opMu.Unlock()
}

// GDBEngine implements Engine by driving GNU GDB over its MI3 machine
// interface. All exported methods are safe for concurrent use, and Stop can
// interrupt an in-flight Start, StepInstruction, NextInstruction, Continue,
// or ReadMemory call without deadlocking.
type GDBEngine struct {
	sessMu sync.Mutex
	sess   *gdbSession
}

var _ Engine = (*GDBEngine)(nil)

// NewGDBEngine constructs an idle GDB/MI2 engine ready to launch a session.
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
// settings and spec.Breakpoints, runs to the first stop (the first instruction
// via starti, or main for libc builds), and returns the initial CPU snapshot.
//
// The provided ctx bounds session startup; canceling ctx after Start returns
// does not terminate the running session (call Stop to end it).
func (e *GDBEngine) Start(ctx context.Context, spec LaunchSpec) (Snapshot, error) {
	if spec.BinaryPath == "" {
		return Snapshot{}, errors.New("binary path is empty")
	}
	if strings.ContainsAny(spec.WorkDir, "\x00\n\r") {
		return Snapshot{}, errors.New("working directory contains unsupported control character (NUL/CR/LF)")
	}
	var execArgsCmd string
	if len(spec.Args) > 0 {
		var err error
		execArgsCmd, err = formatExecArguments(spec.Args)
		if err != nil {
			return Snapshot{}, err
		}
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
	}

	// Terminate any previous session before spawning a fresh GDB process.
	e.Stop()

	cmd := exec.Command("gdb", "--interpreter=mi3", "--quiet", "--nx", "--", spec.BinaryPath)
	configureProcessGroup(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Snapshot{}, fmt.Errorf("gdb stdin pipe: %w", err)
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return Snapshot{}, fmt.Errorf("gdb stdout pipe: %w", err)
	}
	cmd.Stdout = pw
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = pr.Close()
		_ = pw.Close()
		return Snapshot{}, fmt.Errorf("start gdb: %w", err)
	}
	// Close the parent's copy of the write end so reading pr observes EOF as
	// soon as GDB (and its tracee) exits.
	_ = pw.Close()

	sc := bufio.NewScanner(pr)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	s := &gdbSession{
		cmd:      cmd,
		stdin:    stdin,
		stdout:   pr,
		scanner:  sc,
		prevRegs: make(map[string]uint64),
	}

	// Hold opMu during startup initialization and publish s so a concurrent
	// Stop() can interrupt startup without waiting on opMu.
	s.opMu.Lock()
	e.sessMu.Lock()
	prev := e.sess
	e.sess = s
	e.sessMu.Unlock()
	if prev != nil {
		prev.close()
	}

	var cancelDone chan struct{}
	var stopCancel func() bool
	if ctx != nil {
		cancelDone = make(chan struct{})
		stopCancel = context.AfterFunc(ctx, func() {
			defer close(cancelDone)
			s.kill()
		})
	}
	disarmCancel := func() {
		if stopCancel != nil && !stopCancel() {
			<-cancelDone
		}
	}

	fail := func(err error) (Snapshot, error) {
		disarmCancel()
		e.clearSession(s)
		s.reapLocked(false)
		s.opMu.Unlock()
		if ctx != nil && ctx.Err() != nil {
			return Snapshot{}, ctx.Err()
		}
		if s.stopped.Load() {
			return Snapshot{}, ErrNotActive
		}
		return Snapshot{}, err
	}

	// Drain initial GDB "(gdb)" prompt.
	if _, _, err := s.readUntilPrompt(); err != nil {
		return fail(fmt.Errorf("gdb startup: %w", err))
	}

	// Fetch register index-to-name table.
	regRes, _, err := s.command("-data-list-register-names")
	if err != nil {
		return fail(fmt.Errorf("list register names: %w", err))
	}
	s.regNames = parseQuotedList(regRes)

	for _, mi := range startupCommands(spec) {
		if _, _, err := s.command(mi); err != nil && !optionalStartup(mi) {
			return fail(fmt.Errorf("gdb setup %q: %w", mi, err))
		}
	}

	// A failed insert is skipped; breakpoint error reporting is a later task.
	for _, bp := range spec.Breakpoints {
		if bp.File != "" && bp.Line > 0 {
			_, _, _ = s.command(fmt.Sprintf("-break-insert --source %s --line %d", miQuote(bp.File), bp.Line))
		}
	}

	if spec.WorkDir != "" {
		if _, _, err := s.command("-environment-cd " + miQuote(spec.WorkDir)); err != nil {
			return fail(fmt.Errorf("set working directory: %w", err))
		}
	}
	if execArgsCmd != "" {
		if _, _, err := s.command("-gdb-set startup-with-shell off"); err != nil {
			return fail(fmt.Errorf("disable startup-with-shell: %w", err))
		}
		if _, _, err := s.command(execArgsCmd); err != nil {
			return fail(fmt.Errorf("set inferior arguments: %w", err))
		}
	}

	entry := entryCommands(spec)
	for _, mi := range entry[:len(entry)-1] {
		if _, _, err := s.command(mi); err != nil {
			return fail(fmt.Errorf("gdb entry %q: %w", mi, err))
		}
	}
	snap, exited, err := s.execAndWait(entry[len(entry)-1])
	if err != nil {
		return fail(err)
	}

	disarmCancel()
	if ctx != nil && ctx.Err() != nil {
		e.clearSession(s)
		s.reapLocked(false)
		s.opMu.Unlock()
		return Snapshot{}, ctx.Err()
	}
	if exited {
		e.clearSession(s)
		s.reapLocked(true)
	}
	s.opMu.Unlock()
	return snap, nil
}

// StepInstruction advances the target by a single machine instruction, stepping
// into function calls (-exec-step-instruction).
func (e *GDBEngine) StepInstruction() (Snapshot, error) {
	return e.runExec("-exec-step-instruction")
}

// NextInstruction advances the target by a single machine instruction, stepping
// over function calls (-exec-next-instruction).
func (e *GDBEngine) NextInstruction() (Snapshot, error) {
	return e.runExec("-exec-next-instruction")
}

// Continue resumes target execution until the next breakpoint, signal, or exit.
func (e *GDBEngine) Continue() (Snapshot, error) {
	return e.runExec("-exec-continue")
}

func (e *GDBEngine) runExec(mi string) (Snapshot, error) {
	s := e.currentSession()
	if s == nil {
		return Snapshot{}, ErrNotActive
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.stopped.Load() {
		return Snapshot{}, ErrNotActive
	}

	snap, exited, err := s.execAndWait(mi)
	if exited {
		e.clearSession(s)
		s.reapLocked(!s.stopped.Load())
	}
	return snap, err
}

// ReadMemory reads length bytes starting at addr from the stopped target's
// address space. Length must be within [1, 4096].
func (e *GDBEngine) ReadMemory(addr uint64, length int) ([]byte, error) {
	s := e.currentSession()
	if s == nil {
		return nil, ErrNotActive
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.stopped.Load() {
		return nil, ErrNotActive
	}
	if length < minReadMemoryLen || length > maxReadMemoryLen {
		return nil, fmt.Errorf("read memory length %d out of range [%d, %d]", length, minReadMemoryLen, maxReadMemoryLen)
	}

	memLine, _, err := s.command(fmt.Sprintf("-data-read-memory-bytes 0x%x %d", addr, length))
	if err != nil {
		return nil, fmt.Errorf("read memory at 0x%x: %w", addr, err)
	}
	hexData := extractField(memLine, "contents")
	if hexData == "" {
		return nil, fmt.Errorf("read memory at 0x%x: empty response", addr)
	}
	data, err := hex.DecodeString(hexData)
	if err != nil {
		return nil, fmt.Errorf("decode memory hex at 0x%x: %w", addr, err)
	}
	return data, nil
}

// Stop terminates the active GDB session (interrupting any blocked execution
// call) and reaps the child process so no zombie processes leak. Stop is
// idempotent.
func (e *GDBEngine) Stop() {
	e.sessMu.Lock()
	s := e.sess
	e.sess = nil
	e.sessMu.Unlock()
	if s == nil {
		return
	}
	s.close()
}

func (s *gdbSession) command(mi string) (resultLine string, targetOut string, err error) {
	s.token++
	tok := strconv.Itoa(s.token)
	if err := s.writeMI(fmt.Sprintf("%s%s\n", tok, mi)); err != nil {
		return "", "", err
	}
	lines, out, err := s.readUntilPrompt()
	if err != nil {
		return "", out, err
	}
	prefix := tok + "^"
	for _, l := range lines {
		if after, ok := strings.CutPrefix(l, prefix); ok {
			rest := "^" + after
			if strings.HasPrefix(after, "error") {
				msg := extractField(rest, "msg")
				if msg == "" {
					msg = fmt.Sprintf("gdb command %s failed: %s", mi, rest)
				}
				return rest, out, errors.New(msg)
			}
			return rest, out, nil
		}
	}
	return "", out, nil
}

func (s *gdbSession) execAndWait(mi string) (snap Snapshot, exited bool, err error) {
	s.token++
	tok := strconv.Itoa(s.token)
	if err := s.writeMI(fmt.Sprintf("%s%s\n", tok, mi)); err != nil {
		return Snapshot{}, false, err
	}

	var stoppedLine string
	var targetBuf strings.Builder
	errPrefix := tok + "^error"

	for s.scanner.Scan() {
		line := strings.TrimRight(s.scanner.Text(), "\r\n")
		if target, ok := strings.CutPrefix(line, "@"); ok {
			targetBuf.WriteString(unquoteMI(target))
			continue
		}
		if strings.HasPrefix(line, errPrefix) {
			s.drainPrompt()
			msg := extractField(line, "msg")
			if msg == "" {
				msg = fmt.Sprintf("gdb command %s failed: %s", mi, line)
			}
			return Snapshot{}, false, errors.New(msg)
		}
		if strings.HasPrefix(line, "*stopped") {
			stoppedLine = line
			s.drainPrompt()
			break
		}
	}
	if err := s.scanner.Err(); err != nil {
		return Snapshot{}, true, err
	}
	if stoppedLine == "" {
		if s.stopped.Load() {
			return Snapshot{}, true, ErrNotActive
		}
		return Snapshot{Exited: true, StopReason: "eof"}, true, nil
	}

	reason := stopReason(stoppedLine)
	snap = Snapshot{
		Running:    true,
		File:       extractField(stoppedLine, "fullname"),
		StopReason: reason,
		TargetOut:  targetBuf.String(),
	}

	if strings.HasPrefix(reason, "exited") {
		snap.Running = false
		snap.Exited = true
		if codeStr := extractField(stoppedLine, "exit-code"); codeStr != "" {
			// GDB MI encodes exit-code in octal (e.g. "017" -> 15).
			if v, err := strconv.ParseInt(codeStr, 0, 64); err == nil {
				snap.ExitCode = int(v)
			}
		}
		return snap, true, nil
	}

	if lineStr := extractField(stoppedLine, "line"); lineStr != "" {
		if n, err := strconv.Atoi(lineStr); err == nil {
			snap.Line = n
		}
	}

	// Read live GPRs, RIP, and RFLAGS.
	regLine, _, err := s.command("-data-list-register-values --skip-unavailable x")
	if err != nil {
		return Snapshot{}, false, fmt.Errorf("read registers: %w", err)
	}
	raw := parseRegisterValues(regLine, s.regNames)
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

	// Read top 10 stack qwords (80 bytes) at $rsp.
	if snap.RSP != 0 {
		memLine, _, err := s.command(fmt.Sprintf("-data-read-memory-bytes $rsp %d", stackPreviewSize))
		if err == nil {
			if hexData := extractField(memLine, "contents"); hexData != "" {
				if rawBytes, err := hex.DecodeString(hexData); err == nil {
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
		}
	}

	return snap, false, nil
}

// startupCommands returns the MI commands that configure GDB before the
// inferior runs. Failures of the style and debuginfod settings are tolerated
// (see optionalStartup) because older GDB releases lack them.
func startupCommands(spec LaunchSpec) []string {
	flavor := "att"
	if spec.Syntax == "intel" {
		flavor = "intel"
	}
	cmds := []string{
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

func (s *gdbSession) drainPrompt() {
	for s.scanner.Scan() {
		if strings.TrimSpace(s.scanner.Text()) == "(gdb)" {
			return
		}
	}
}

func (s *gdbSession) readUntilPrompt() (lines []string, targetOut string, err error) {
	var out strings.Builder
	for s.scanner.Scan() {
		l := strings.TrimRight(s.scanner.Text(), "\r\n")
		if strings.TrimSpace(l) == "(gdb)" {
			return lines, out.String(), nil
		}
		if target, ok := strings.CutPrefix(l, "@"); ok {
			out.WriteString(unquoteMI(target))
			continue
		}
		lines = append(lines, l)
	}
	if err := s.scanner.Err(); err != nil {
		return lines, out.String(), err
	}
	return lines, out.String(), io.EOF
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

// miQuote formats s as a C-style double-quoted GDB/MI2 string argument.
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

// miExecArg formats a single argument for GDB's `-exec-arguments` command.
// Unlike MI2 C-string arguments such as `-environment-cd`, `-exec-arguments`
// delegates parsing to CLI `set args` / `gdb::buildargv`, where only `\\` and
// `\"` are unescaped inside double quotes (while `\t` stays literal). Control
// characters NUL, CR, and LF are rejected to prevent MI2 line injection and
// silent truncation.
func miExecArg(s string) (string, error) {
	if strings.ContainsAny(s, "\x00\n\r") {
		return "", errors.New("inferior argument contains unsupported control character (NUL/CR/LF)")
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := range len(s) {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

// formatExecArguments builds a `-exec-arguments` MI2 command string for args.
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
