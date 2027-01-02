package debug

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// GDB's nexti takes any instruction that leaves a code address on top of the
// stack, such as a push before a ret used as a jump, for a call, and runs on; so
// the engine asks for it only where there is something to step over.
//
// A counted step typed in the GDB console ("stepi 100") is run by the engine
// rather than by GDB, so that an instruction which needs care gets it, as under
// a plain step, and Interrupt can end it: rr 5.9 lets GDB go on counting after
// one. To stay fast it asks GDB for as many instructions at once as cannot
// include such an instruction.

const (
	stepInsn = "-exec-step-instruction"
	nextInsn = "-exec-next-instruction"

	reverseNext = nextInsn + " --reverse"

	// replayStepBatch is how many instructions a replay steps between two
	// looks at Interrupt: about 15 ms of rr's time.
	replayStepBatch = 100
	// stepRunBytes is how far ahead stepRun disassembles.
	stepRunBytes = 128
	// interruptGrace is how long Interrupt waits for a counted step to end by
	// itself before it interrupts the program, as during a long "nexti" call.
	interruptGrace = 200 * time.Millisecond
)

// countedStep is a counted step in progress.
type countedStep struct {
	mi        string        // stepInsn or nextInsn
	n         int           // 0 for a resume of a machine session, see driveMachine
	cancelled atomic.Bool   // Interrupt was called
	resumed   atomic.Bool   // EventRunning has been sent
	done      chan struct{} // closed once nothing more is stepped

	// A machine session also uses these, see changeStops.
	live    atomic.Bool   // the machine runs freely, and edits are taken
	editors atomic.Int32  // changeStops calls in progress
	edits   chan liveEdit // unbuffered: one is taken only while its sender waits
}

var reCount = regexp.MustCompile(`^-?(\d+|0x[0-9a-f]+)$`)

// parseTypedStep splits the console command cmd into the MI command that steps
// once and the count expression, "" for one step. ok is false for anything but
// stepi and nexti.
func parseTypedStep(cmd string) (mi, count string, ok bool) {
	word, rest := commandWord(cmd)
	switch word {
	case "stepi", "si":
		mi = stepInsn
	case "nexti", "ni":
		mi = nextInsn
	default:
		return "", "", false
	}
	rest = strings.TrimSpace(rest)
	return mi, strings.TrimSpace(strings.TrimSuffix(rest, "&")), true
}

// typedStep runs the console command cmd if it is a stepi or nexti that the
// engine can run. Otherwise GDB is to run rest, which is cmd, or cmd with its
// count already evaluated so that GDB does not evaluate it again.
func (e *GDBEngine) typedStep(s *gdbSession, cmd string) (handled bool, rest string, err error) {
	mi, expr, ok := parseTypedStep(cmd)
	if !ok {
		return false, cmd, nil
	}
	plain := e.StepInstruction
	if mi == nextInsn {
		plain = e.NextInstruction
	}
	if expr == "" {
		return true, "", plain()
	}
	// While recording GDB steps every instruction itself and explains its own
	// refusals. An assignment must run once, so GDB gets it unread.
	if op, _ := findAssignment(expr); op != "" || s.currentRecordStatus().Mode == RecordFull {
		return false, cmd, nil
	}
	if s.running.Load() {
		return true, "", ErrRunning
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, "-data-evaluate-expression "+miQuote(expr))
	value := extractField(rec.Line, "value")
	if err != nil || !reCount.MatchString(value) {
		return false, cmd, nil // GDB says what is wrong with it
	}
	n, err := strconv.ParseInt(value, 0, 64)
	switch {
	case err != nil:
		return false, cmd, nil
	case n == 1:
		return true, "", plain()
	case n < 1 || n > math.MaxInt32: // GDB's own rules
		word, _ := commandWord(cmd)
		return false, word + " " + value, nil
	}
	return true, "", e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by GDB console")
		s.gatherMu.Unlock()
		s.counted.Store(&countedStep{mi: mi, n: int(n), done: make(chan struct{})})
		return fmt.Sprintf("%s %d", mi, n), "", nil
	})
}

// countSteps runs c and publishes the one stop that ends it.
func (s *gdbSession) countSteps(c *countedStep) {
	line, publish := s.stepCounted(c)
	close(c.done)
	if publish {
		s.publishStop(line, false)
	}
}

// stepCounted steps until the count is done, something else stops the program or
// Interrupt is called. It returns the stop record to publish, or false when
// there is none: the program ended, or the event worker published the stop.
func (s *gdbSession) stepCounted(c *countedStep) (string, bool) {
	s.gatherMu.Lock()
	pc, last := s.lastSnap.RIP, s.lastStop
	s.gatherMu.Unlock()
	runs := map[uint64]stepRun{}
	line, left := "", c.n
	for left > 0 && !c.cancelled.Load() {
		// A replay has no flag to leak, so a stepi there needs no look ahead.
		run := stepRun{n: replayStepBatch}
		next := c.mi == nextInsn
		if !s.replay || next {
			r, ok := runs[pc]
			if !ok {
				r = s.stepRun(pc, next)
				runs[pc] = r
			}
			run = r
		}
		var stop string
		var done bool
		var err error
		// Only a call or an unreadable instruction, each alone, needs nexti.
		mi := c.mi
		if run.n > 0 || len(run.first.Bytes) > 0 && !isCall(run.first.Bytes) {
			mi = stepInsn
		}
		if run.n == 0 {
			run.n = 1
			switch {
			case s.machineDir != "": // steps without the trap flag
				if next && s.stepsOver(run.first.Bytes) {
					var publish bool
					stop, publish = s.runMachine(c, nextInsn, machinePos{pc: pc}, run.first)
					if !publish {
						return "", false
					}
					done = true
				}
			case next && isRepString(run.first.Bytes):
				stop, done = s.pastRepeat(run.first)
			case !s.replay:
				stop, done = s.pastFlagInsn(run.first, true)
			}
		}
		run.n = min(run.n, left)
		if done && stop == "" {
			// The program ended, or still runs: the event worker reports
			// what it does next.
			s.counted.CompareAndSwap(c, nil)
			return "", false
		}
		if !done {
			stop, err = s.stepBatch(fmt.Sprintf("%s %d", mi, run.n))
		}
		if err != nil {
			return s.resumeFailed(err, last)
		}
		if stop == "" {
			// Nothing ran if the program is still there, as with a user-defined
			// command in place of GDB's.
			return last, !s.ended.Load() && !s.isDead() && s.counted.Load() == c
		}
		line, left = stop, left-run.n
		if extractField(stop, "reason") != "end-stepping-range" {
			return stop, true
		}
		pc, _ = parseHexUint64(extractField(stop, "addr"))
	}
	if line == "" {
		line = s.hereRecord(last)
	}
	if left > 0 { // only Interrupt leaves instructions over
		signal := "SIGINT"
		if s.replay {
			signal = "0" // as rr reports an interrupt
		}
		_, frame, _ := strings.Cut(line, "frame=")
		line = `*stopped,reason="signal-received",signal-name="` + signal + `",frame=` + frame
	}
	return line, true
}

// resumeFailed reports that the engine could not resume the program, and returns
// what stepCounted does then. last is the previous stop.
func (s *gdbSession) resumeFailed(err error, last string) (string, bool) {
	if s.sawWatchLimit.Load() {
		s.lockBPs()
		used := len(s.watchpoints)
		s.bpMu.Unlock()
		err = watchpointLimitError(used)
	}
	if errors.Is(err, ErrNotActive) || s.isDead() {
		return "", false
	}
	s.emit(Event{Kind: EventOutput, Text: err.Error() + "\n"})
	return s.hereRecord(last), true
}

// stepBatch sends the resume command mi and waits for the stop that ends it,
// without publishing it. It returns "" when there is no such stop, and
// ErrNotActive when the machine has powered off, which ends the session.
func (s *gdbSession) stepBatch(mi string) (string, error) {
	stopped := make(chan string, 1)
	s.ownStop.Store(&stopped)
	s.sawStop.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	rec, err := s.conn.command(ctx, mi)
	if err != nil || rec.Class == "done" && !s.sawStop.Load() {
		s.ownStop.Store(nil)
		return "", err
	}
	select { // no timeout: a nexti can cross a call that waits for input
	case stop := <-stopped:
		if stop != "" && s.machineOff() {
			s.quitServer()
			return "", ErrNotActive
		}
		return stop, nil
	case <-s.dead:
		return "", nil
	}
}

// hereRecord returns a stop record for where the program is now, or fallback
// when GDB does not say.
func (s *gdbSession) hereRecord(fallback string) string {
	info, err := s.threadInfo()
	if err != nil {
		return fallback
	}
	if line, ok := threadStopRecord(info, "end-stepping-range", nil); ok {
		return line
	}
	return fallback
}

// abandonOwnStop tells whoever waits for a stop record that the event worker is
// publishing the stop itself, which also ends a counted step.
func (s *gdbSession) abandonOwnStop() {
	s.counted.Store(nil)
	s.takeOwnStop("")
}

// stepRun is what a counted step can do from one address: step n instructions at
// once, or, when n is 0, give first its own care.
type stepRun struct {
	n     int
	first DisasmLine
}

// stepRun looks ahead of pc for the instructions that can be stepped together:
// those up to and including the first that moves control, but none that leaves
// the trap flag set, nor, under nexti (next), one to step over. An unreadable pc
// is left to a single step.
func (s *gdbSession) stepRun(pc uint64, next bool) stepRun {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	var insns []DisasmLine
	for _, size := range []uint64{stepRunBytes, 1} { // the longer range may leave the mapping
		rec, err := s.conn.command(ctx, fmt.Sprintf("-data-disassemble -s 0x%x -e 0x%x -- 2", pc, pc+size))
		if err == nil {
			insns = parseDisasm(rec.Line)
			break
		}
	}
	if len(insns) == 0 {
		return stepRun{}
	}
	run := stepRun{first: insns[0]}
	for _, insn := range insns {
		flags, moves := classifyInsn(insn.Bytes)
		if flags || next && s.stepsOver(insn.Bytes) {
			break
		}
		run.n++
		if moves || s.machineDir != "" && isOut(insn.Bytes) { // stepBatch then looks whether it ended the machine
			break
		}
	}
	return run
}

// classifyInsn reports whether the machine code insn saves or loads RFLAGS as a
// whole (pushf, popf, iret), and whether it can go anywhere but to the next
// instruction.
func classifyInsn(insn []byte) (flags, moves bool) {
	i := opcodeAt(insn)
	if i >= len(insn) {
		return false, true // unknown, so end the run here
	}
	switch op := insn[i]; {
	case op == 0x9c || op == 0x9d || op == 0xcf:
		return true, true
	case op >= 0x70 && op <= 0x7f, op >= 0xe0 && op <= 0xe3, op >= 0xca && op <= 0xcd,
		op == 0xc2, op == 0xc3, op == 0xe8, op == 0xe9, op == 0xeb, op == 0xf1:
		return false, true
	case op == 0xff && i+1 < len(insn): // indirect call and jmp
		reg := insn[i+1] >> 3 & 7
		return false, reg >= 2 && reg <= 5
	case op == 0x0f && i+1 < len(insn): // syscall, sysenter, jcc
		next := insn[i+1]
		return false, next == 0x05 || next == 0x34 || next >= 0x80 && next <= 0x8f
	}
	return false, false
}

// opcodeAt returns the index of the first byte of insn that is not a prefix.
func opcodeAt(insn []byte) int {
	i := 0
	for i < len(insn) && (strings.IndexByte("\x26\x2e\x36\x3e\x64\x65\x66\x67\xf0\xf2\xf3", insn[i]) >= 0 || insn[i]&0xf0 == 0x40) {
		i++
	}
	return i
}

// isCall reports whether insn is a call: relative, indirect or far.
func isCall(insn []byte) bool {
	i := opcodeAt(insn)
	if i >= len(insn) {
		return false
	}
	if insn[i] == 0xff && i+1 < len(insn) {
		reg := insn[i+1] >> 3 & 7
		return reg == 2 || reg == 3
	}
	return insn[i] == 0xe8
}

func isSyscall(insn []byte) bool {
	return bytes.Equal(insn[opcodeAt(insn):], []byte{0x0f, 0x05})
}

// isRepString reports whether insn is a string instruction with a repeat prefix.
// A single step runs one repetition of it, and so does GDB's nexti. Elsewhere the
// same prefix bytes mean something else, as in "pause" and "endbr64".
func isRepString(insn []byte) bool {
	i := opcodeAt(insn)
	if i >= len(insn) || bytes.IndexByte(insn[:i], 0xf2) < 0 && bytes.IndexByte(insn[:i], 0xf3) < 0 {
		return false
	}
	op := insn[i]
	return op >= 0x6c && op <= 0x6f || op >= 0xa4 && op <= 0xa7 || op >= 0xaa && op <= 0xaf
}

// nextMI returns the command for the resume command mi that was asked for: nexti,
// forward or backward, becomes stepi where there is nothing to step over.
func (s *gdbSession) nextMI(mi string) string {
	switch mi {
	case nextInsn:
		if code := s.insnAtStop().Bytes; len(code) > 0 && !s.stepsOver(code) {
			return stepInsn
		}
	case reverseNext:
		// Going back, there is a call to step over only if this is where it
		// returns to.
		if prev := s.insnBeforeStop(); len(prev) > 0 && !isCall(prev) {
			return reverseStep
		}
	}
	return mi
}

// insnBeforeStop returns the instruction that ends where the program is stopped,
// or nil when GDB cannot say.
func (s *gdbSession) insnBeforeStop() []byte {
	s.gatherMu.Lock()
	rip, listing := s.lastSnap.RIP, s.lastSnap.Disasm
	s.gatherMu.Unlock()
	before := func(l DisasmLine) bool { return l.Address+uint64(len(l.Bytes)) == rip }
	if i := slices.IndexFunc(listing, before); i >= 0 {
		return listing[i].Bytes
	}
	// The stop is at a label, so the listing starts there.
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	s.gatherMu.Lock()
	listing = s.insnsBefore(ctx, rip-1, rip)
	s.gatherMu.Unlock()
	if i := slices.IndexFunc(listing, before); i >= 0 {
		return listing[i].Bytes
	}
	return nil
}
