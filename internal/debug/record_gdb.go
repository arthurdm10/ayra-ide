package debug

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const readOnlySuffix = "live reverse stepping stopped — browsing read-only stop history"

// SetRecording enables or disables GDB `record full` execution recording.
// Enabling clears any previous log; disabling discards it.
func (e *GDBEngine) SetRecording(enabled bool) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if s.replay {
		return errors.New("an rr replay is already a complete recording")
	}
	if enabled && s.machineDir != "" {
		return errors.New("GDB cannot record a machine")
	}
	if s.wedged.Load() {
		return fmt.Errorf("%w: GDB cannot resume after the unrecordable instruction; restart the debug session", ErrRecordUnsupported)
	}
	if err := s.lockStopped(); err != nil {
		return err
	}
	defer s.editMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	if enabled {
		maxInsns := s.recordMaxInsns
		if maxInsns <= 0 {
			maxInsns = defaultRecordMaxInsns
		}
		if _, err := s.conn.command(ctx, fmt.Sprintf("-gdb-set record full insn-number-max %d", maxInsns)); err != nil {
			return fmt.Errorf("set record limit: %w", err)
		}
		if _, err := s.conn.command(ctx, `-interpreter-exec console "record full"`); err != nil {
			return fmt.Errorf("start recording: %w", err)
		}
		s.recordMu.Lock()
		s.recordMode = RecordFull
		s.recordMax = maxInsns
		s.recordLogged = 0
		s.recordMsg = ""
		s.atHistoryStart = false
		s.recordMu.Unlock()
		s.republishEdit(true)
		return nil
	}
	if _, err := s.conn.command(ctx, `-interpreter-exec console "record stop"`); err != nil {
		return fmt.Errorf("stop recording: %w", err)
	}
	s.recordMu.Lock()
	s.recordMode = RecordOff
	s.recordLogged = 0
	s.recordMsg = ""
	s.atHistoryStart = false
	s.recordMu.Unlock()
	s.republishEdit(true)
	return nil
}

// runReverseExec issues a --reverse execution command. GDB 18.1 steps
// *forward* when asked to go backward again after reporting no-history, so a
// parked session refuses with ErrNoHistory until a forward exec clears it.
func (e *GDBEngine) runReverseExec(mi string) error {
	return e.runExec(true, func(s *gdbSession) (string, string, error) {
		s.recordMu.Lock()
		mode := s.recordMode
		atStart := s.atHistoryStart
		s.recordMu.Unlock()
		if mode != RecordFull && mode != RecordReplay {
			return "", "", fmt.Errorf("%w: recording is not active", ErrNoHistory)
		}
		if atStart {
			return "", "", fmt.Errorf("%w: already at the start of recorded history", ErrNoHistory)
		}
		if s.replay && mi != reverseStep { // one step back is never followed by a resume
			if err := s.guardStart(); err != nil {
				return "", "", err
			}
		}
		s.sawNoHistoryText.Store(false)
		s.recordMu.Lock()
		s.lastExecReverse = true
		s.recordMu.Unlock()
		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by reverse execution")
		s.frames.last = nil
		s.gatherMu.Unlock()
		return mi, "", nil
	})
}

const reverseStep = "-exec-step-instruction --reverse"

// ReverseStepInstruction steps backward by one executed machine instruction.
func (e *GDBEngine) ReverseStepInstruction() error {
	return e.runReverseExec(reverseStep)
}

// ReverseNextInstruction steps backward over a call instruction.
func (e *GDBEngine) ReverseNextInstruction() error {
	return e.runReverseExec("-exec-next-instruction --reverse")
}

// ReverseContinue continues execution backward toward the start of recorded history.
func (e *GDBEngine) ReverseContinue() error {
	return e.runReverseExec("-exec-continue --reverse")
}

// isReverseExec reports whether the console command cmd runs the program
// backward, by itself or after a "with" prefix. It compares whole GDB command words, because a user-defined
// command with a similar name may not run at all. reverse-search does not: it
// searches the source.
func isReverseExec(cmd string) bool {
	cmd, applied := innerCommand(cmd)
	if applied { // GDB never reports that it ran
		return false
	}
	word, _ := commandWord(cmd)
	switch word {
	case "rc", "rn", "rni", "rs", "rsi":
		return true
	case "reverse-", "reverse-s": // ambiguous, so GDB refuses them
		return false
	}
	return strings.HasPrefix(word, "reverse-") &&
		slices.ContainsFunc([]string{"reverse-continue", "reverse-finish", "reverse-nexti", "reverse-stepi"},
			func(name string) bool { return strings.HasPrefix(name, word) })
}

var (
	reWithPrefix = regexp.MustCompile(`^(?:w|with)\s.*?--\s+`)
	// thread apply and frame apply, with their IDs and flags, and their shorthands.
	reApplyPrefix = regexp.MustCompile(`^(?:(?:t|th|thr|thre|threa|thread|f|fr|fra|fram|frame)\s+a\w*\s+(?:(?:all|level|[-$*.\d]\S*)\s+)+|(?:taas|tfaas|faas)\s+(?:-\S+\s+)*)`)
)

// innerCommand returns the command that cmd runs once its "with SETTING --",
// "thread apply" and "frame apply" prefixes are gone. applied reports one of
// the last two.
func innerCommand(cmd string) (inner string, applied bool) {
	for {
		if loc := reWithPrefix.FindStringIndex(cmd); loc != nil {
			cmd = cmd[loc[1]:]
		} else if loc := reApplyPrefix.FindStringIndex(cmd); loc != nil {
			cmd, applied = cmd[loc[1]:], true
		} else {
			return cmd, applied
		}
	}
}

// commandWord splits a console command after its first word, ending the word
// where GDB does: "p/x $rax" and "p$rax" are both the command p.
func commandWord(cmd string) (word, rest string) {
	if i := strings.IndexFunc(cmd, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_.", r)
	}); i >= 0 {
		return cmd[:i], cmd[i:]
	}
	return cmd, ""
}

// captureConsole runs console commands that have no MI form, in one round trip,
// and returns the text handleRecord captured while they were in flight. It
// captures only while it holds the connection, so that the output of other
// commands stays theirs.
func (s *gdbSession) captureConsole(ctx context.Context, cmds ...string) (string, error) {
	mi := "-interpreter-exec console"
	for _, cmd := range cmds {
		mi += " " + miQuote(cmd)
	}
	if err := s.conn.acquire(ctx); err != nil {
		return "", err
	}
	defer s.conn.release()
	s.recordMu.Lock()
	s.capturing = true
	s.captured.Reset()
	s.recordMu.Unlock()

	_, err := s.conn.send(ctx, mi)

	s.recordMu.Lock()
	s.capturing = false
	text := s.captured.String()
	s.captured.Reset()
	s.recordMu.Unlock()
	return text, err
}

// queryInfoRecord runs `info record` (a local GDB query, no ptrace) and parses
// its console text.
func (s *gdbSession) queryInfoRecord(ctx context.Context) (recordInfo, error) {
	text, err := s.captureConsole(ctx, "info record")
	if err != nil {
		return recordInfo{}, err
	}
	return parseInfoRecord(text), nil
}

// degradeRecording stops GDB's `record full` (best effort) and keeps the stop
// history browsable read-only with msg as the user-facing reason. Callers must
// not hold recordMu or bpMu.
func (s *gdbSession) degradeRecording(ctx context.Context, msg string) {
	_, _ = s.conn.command(ctx, `-interpreter-exec console "record stop"`)
	s.recordMu.Lock()
	s.recordMode = RecordReadOnly
	s.recordMsg = msg
	s.atHistoryStart = false
	s.recordMu.Unlock()
	s.fitWatchpoints() // the program may be about to resume unrecorded
}

// gdbMajor returns the major version of the running GDB, or 0 when it cannot be
// read. It asks GDB once per session.
func (s *gdbSession) gdbMajor(ctx context.Context) int {
	if v := s.gdbVersion.Load(); v != 0 {
		return int(v)
	}
	rec, err := s.conn.command(ctx, "-data-evaluate-expression $_gdb_major")
	if err != nil {
		return 0
	}
	v, _ := strconv.Atoi(extractField(rec.Line, "value"))
	s.gdbVersion.Store(int64(v))
	return v
}

// insnAtStop returns the instruction the next forward resume runs first.
func (s *gdbSession) insnAtStop() DisasmLine {
	s.gatherMu.Lock()
	defer s.gatherMu.Unlock()
	rip := s.lastSnap.RIP
	if i := slices.IndexFunc(s.lastSnap.Disasm, func(l DisasmLine) bool { return l.Address == rip }); i >= 0 {
		return s.lastSnap.Disasm[i]
	}
	return DisasmLine{}
}

// atRecordedExit reports whether the program is recording and stopped at the
// system call that ends it, which GDB does not run while recording.
func (s *gdbSession) atRecordedExit() bool {
	if s.currentRecordStatus().Mode != RecordFull || !bytes.Equal(s.insnAtStop().Bytes, []byte{0x0f, 0x05}) {
		return false
	}
	s.gatherMu.Lock()
	defer s.gatherMu.Unlock()
	return slices.ContainsFunc(s.lastSnap.Registers, func(r RegisterEntry) bool {
		return r.Name == "RAX" && (r.Value == 60 || r.Value == 231) // exit, exit_group
	})
}

// stopRecordingBeforeUnrecordable ends the recording before a forward resume
// from an instruction GDB cannot record, so it runs unrecorded. GDB's own
// refusal at that point can leave the session unable to resume at all. Stop
// history stays browsable.
func (s *gdbSession) stopRecordingBeforeUnrecordable() {
	if s.currentRecordStatus().Mode != RecordFull {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	insn := s.insnAtStop()
	if !recordRefuses(insn.Bytes, s.gdbMajor(ctx)) {
		return
	}
	if info, err := s.queryInfoRecord(ctx); err == nil && info.replay {
		return // GDB has already recorded it and only replays the log
	}
	msg := fmt.Sprintf("GDB cannot record %s (it does not support this instruction); recording stopped before it ran; %s", mnemonicOf(insn.Text), readOnlySuffix)
	s.degradeRecording(ctx, msg)
	s.emit(Event{Kind: EventOutput, Text: "[record] " + msg + "\n"})
}

// noteRecordStop remembers that text, printed by GDB, says that recording
// stopped the program. claimRecordStop acts on it.
func (s *gdbSession) noteRecordStop(text string) {
	if isRecordUnsupportedMsg(text) {
		s.recordMu.Lock()
		s.recordUnsupMsg = recordRefusalText(s.recordUnsupMsg, text)
		s.recordMu.Unlock()
		s.sawRecordUnsup.Store(true)
	}
	if isRecordExitMsg(text) {
		s.sawRecordExit.Store(true)
	}
}

// clearRecordStop forgets what earlier commands made GDB print, so that it is
// not taken for the outcome of the next resume.
func (s *gdbSession) clearRecordStop() {
	s.sawRecordUnsup.Store(false)
	s.sawRecordExit.Store(false)
	s.recordMu.Lock()
	s.recordUnsupMsg = ""
	s.recordMu.Unlock()
}

// claimRecordStop explains a stop that recording caused: it ends the recording
// after a refused instruction and keeps it at the program's exit. It reports
// false when recording did not cause the stop, or when another goroutine has
// already claimed it. Whoever claims it publishes the stop.
func (s *gdbSession) claimRecordStop() bool {
	var msg string
	switch {
	case s.sawRecordUnsup.Swap(false):
		msg = s.degradeUnsupported()
	case s.sawRecordExit.Swap(false):
		msg = ErrRecordedExit.Error()
	default:
		return false
	}
	s.emit(Event{Kind: EventOutput, Text: "[record] " + msg + "\n"})
	return true
}

// degradeUnsupported downgrades recording after GDB refused to log an
// instruction and returns the message shown to the user.
func (s *gdbSession) degradeUnsupported() string {
	s.recordMu.Lock()
	detail := s.recordUnsupMsg
	s.recordUnsupMsg = ""
	s.recordMu.Unlock()
	if strings.Contains(detail, recordFailedMsg) { // GDB gave no reason of its own
		detail = "GDB could not record this instruction, which may use an invalid address"
	}
	msg := fmt.Sprintf("%s; %s", strings.TrimSuffix(detail, "."), readOnlySuffix)
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	s.degradeRecording(ctx, msg)
	return msg
}

// currentRecordStatus snapshots the recording state for a published stop.
func (s *gdbSession) currentRecordStatus() RecordStatus {
	s.recordMu.Lock()
	defer s.recordMu.Unlock()
	return RecordStatus{
		Mode:           s.recordMode,
		Logged:         s.recordLogged,
		Max:            s.recordMax,
		AtHistoryStart: s.atHistoryStart,
		AtHistoryEnd:   s.atHistoryEnd,
		Message:        s.recordMsg,
	}
}

// noteReverseStop normalizes how GDB 12–18 report reaching the start of the
// log. Only a backward exec parks the session: the same reason="no-history" on
// a forward exec is the replay/live boundary and must not block reverse steps.
// Callers hold gatherMu (it guards lastRIP).
func (s *gdbSession) noteReverseStop(snap *Snapshot) {
	sawNoHist := s.sawNoHistoryText.Swap(false)
	s.recordMu.Lock()
	defer s.recordMu.Unlock()
	switch {
	case s.lastExecReverse && (snap.StopReason == "no-history" || sawNoHist ||
		(snap.StopReason == "" && s.lastRIP != 0 && snap.RIP == s.lastRIP)):
		snap.StopReason = "no-history"
		s.atHistoryStart = true
		s.recordMsg = "Reached start of recorded history"
	case !s.lastExecReverse && snap.StopReason == "no-history":
		s.atHistoryStart = false
	}
}

// checkRecordCap polls `info record` after a live stop. Under `confirm off`
// GDB wraps silently at the cap, so reaching it degrades to read-only history.
// Callers must not hold recordMu.
func (s *gdbSession) checkRecordCap(ctx context.Context) {
	s.recordMu.Lock()
	active := s.recordMode == RecordFull
	s.recordMu.Unlock()
	if !active {
		return
	}
	info, err := s.queryInfoRecord(ctx)
	if err != nil {
		return
	}
	s.recordMu.Lock()
	s.recordLogged = info.logged
	if info.max > 0 {
		s.recordMax = info.max
	}
	maxInsns := s.recordMax
	s.recordMu.Unlock()
	if info.atCap() {
		s.degradeRecording(ctx, fmt.Sprintf("Record cap reached (%d instructions); %s", maxInsns, readOnlySuffix))
	}
}

// recoverSilentRefusal handles a stop that recording caused and GDB reported
// only as text. That happens when GDB resumed the program by itself, as it does
// to step off a breakpoint, so the session would wait forever. It reports
// whether the text was about recording; the stop may still be left to a *stopped
// or ^error record, which GDB sends before it answers -thread-info.
func (s *gdbSession) recoverSilentRefusal() bool {
	if !s.sawRecordUnsup.Load() && !s.sawRecordExit.Load() || !s.running.Load() || s.ended.Load() {
		return false
	}
	info, err := s.threadInfo()
	if err != nil || s.conn.hasPendingResult() || !s.claimRecordStop() {
		return true
	}
	line, _ := threadStopRecord(info, "record-stopped", nil)
	s.publishRecordStop(info, line, false)
	return true
}

// republishAfterRecordFailure re-publishes the last stop after GDB refused to
// resume from it because of the recording.
func (s *gdbSession) republishAfterRecordFailure() {
	info, _ := s.threadInfo() // "" publishes the stop as usual
	s.gatherMu.Lock()
	last := s.lastStop
	s.gatherMu.Unlock()
	s.publishRecordStop(info, last, true)
}

// hasBreakpointAt reports whether an enabled breakpoint is at addr.
func (s *gdbSession) hasBreakpointAt(addr uint64) bool {
	nums, err := s.breakpointsAt(addr)
	if err != nil {
		return slices.Contains(s.breakpointAddrs(), addr)
	}
	return len(nums) > 0
}

// breakpointsAt returns the GDB numbers of the enabled breakpoints at addr. It
// asks GDB, because the engine does not know the breakpoints set in the GDB
// console.
func (s *gdbSession) breakpointsAt(addr uint64) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, "-break-list")
	if err != nil {
		return nil, err
	}
	var nums []string
	for _, m := range reEnabledBP.FindAllStringSubmatch(rec.Line, -1) {
		if a, ok := parseHexUint64(m[2]); ok && a == addr {
			nums = append(nums, m[1])
		}
	}
	return nums, nil
}

// reEnabledBP matches the number and address of an enabled breakpoint, or of one
// location of a breakpoint that has several ("2.1").
var reEnabledBP = regexp.MustCompile(`number="([0-9.]+)",(?:[a-z-]+="[^"]*",)*?enabled="y",addr="(0x[0-9a-f]+)"`)

// publishRecordStop publishes line as the stop that recording caused. info is
// the thread's state after it. GDB cannot always resume from there:
//   - GDB 16+ leaves the thread flagged running after refusing a VEX
//     instruction. Registers cannot be read either, so the last good snapshot is
//     replayed.
//   - No version can when an enabled breakpoint is on the instruction.
//
// The session is then flagged wedged, so later exec commands ask for a restart
// instead of hanging.
func (s *gdbSession) publishRecordStop(info, line string, preserveDelta bool) {
	unreadable := strings.Contains(info, `state="running"`) || line == ""
	addr, _ := parseHexUint64(extractField(info, "addr"))
	if unreadable || s.hasBreakpointAt(addr) {
		s.wedged.Store(true)
		s.emit(Event{Kind: EventOutput, Text: "GDB cannot resume this process after the unrecordable instruction; stop and restart the debug session to continue.\n"})
	}
	if !unreadable {
		s.publishStop(line, preserveDelta)
		return
	}
	s.abandonOwnStop()
	s.gatherMu.Lock()
	cached := s.lastSnap
	s.gatherMu.Unlock()
	cached.StopReason = "refresh"
	cached.Record = s.currentRecordStatus()
	s.running.Store(false)
	s.emit(Event{Kind: EventStopped, Snapshot: cached})
}
