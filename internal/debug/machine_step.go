package debug

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Resuming an emulated machine.
//
// GDB compares breakpoints with the instruction pointer, which is only an offset
// while CS has a base, as in most real-mode code. It then reports a breakpoint
// as a plain SIGTRAP, without looking at its condition, and runs into the same
// one again at the next resume. It cannot step over a call in 16 and 32-bit code
// either. So every forward resume goes through runMachine, which looks at each
// stop by its linear address and resumes until one is for the user. Where GDB
// does see a breakpoint, its own judgment stands.

const basedLogpointNote = "a logpoint or trace cannot report here: GDB does not see it while CS has a base"

// machinePos is where the CPU of a machine is.
type machinePos struct {
	pc    uint64 // linear
	based bool   // pc is not the offset in the instruction pointer
	// sp is the stack pointer less 1, in the width the stack uses, so that the top
	// of a segment, which is offset 0, compares as above everything else.
	sp     uint64
	halted bool // it waits for an interrupt, behind its hlt
}

func (s *gdbSession) machinePos() (machinePos, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	text, err := s.captureConsole(ctx, "monitor info registers")
	if err != nil {
		return machinePos{}, fmt.Errorf("read the CPU state: %w", err)
	}
	m, _, err := parseInfoRegisters(text)
	if err != nil {
		return machinePos{}, err
	}
	var regs [2]uint64
	for i, name := range []string{"$rip", "$rsp"} {
		rec, err := s.conn.command(ctx, "-data-evaluate-expression "+miQuote("(unsigned long)"+name))
		if err != nil {
			return machinePos{}, err
		}
		if regs[i], err = strconv.ParseUint(extractField(rec.Line, "value"), 0, 64); err != nil {
			return machinePos{}, fmt.Errorf("read %s: %w", name, err)
		}
	}
	width := ^uint64(0)
	switch {
	case m.Bits == 64:
	case m.Segments[1].Flags&descriptorBig != 0:
		width = 0xffffffff
	default:
		width = 0xffff
	}
	pc := m.codeAddr(regs[0])
	return machinePos{pc: pc, based: pc != regs[0], sp: (regs[1] - 1) & width, halted: strings.Contains(text, "HLT=1")}, nil
}

// need64 returns an error that names what when the machine is not in 64-bit code.
func (s *gdbSession) need64(what string) error {
	s.gatherMu.Lock()
	m := s.lastSnap.Machine
	s.gatherMu.Unlock()
	if m == nil || m.Bits == 64 {
		return nil
	}
	return errors.New(m.only64(what))
}

// notInMachine says that a machine has no what, which needs a Linux program.
func notInMachine(what string) error {
	return fmt.Errorf("%s: a machine has no Linux program to do that with: %w", what, errors.ErrUnsupported)
}

// stepsOver reports whether Next runs past insn as a whole. In a machine that
// includes int, which goes to the BIOS or a handler of the program's.
func (s *gdbSession) stepsOver(insn []byte) bool {
	if isCall(insn) || isRepString(insn) {
		return true
	}
	i := opcodeAt(insn)
	return s.machineDir != "" && i < len(insn) && (insn[i] == 0xcd || insn[i] == 0x9a) // int, far call
}

// isOut reports whether insn writes to a device. That can power the machine off,
// which QEMU does not report when the instruction is single-stepped.
func isOut(insn []byte) bool {
	i := opcodeAt(insn)
	return i < len(insn) && (insn[i] == 0xe6 || insn[i] == 0xe7 || insn[i] == 0xee || insn[i] == 0xef)
}

// callsNext reports whether insn is a call of the instruction after it, by which
// code finds its own address.
func callsNext(insn []byte) bool {
	i := opcodeAt(insn)
	return i+1 < len(insn) && insn[i] == 0xe8 && len(bytes.Trim(insn[i+1:], "\x00")) == 0
}

// driveMachine runs c, the resume command mi of a machine session, and publishes
// the one stop that ends it.
func (s *gdbSession) driveMachine(c *countedStep, mi string) {
	s.gatherMu.Lock()
	at := machinePos{pc: s.lastSnap.RIP}
	m, halted := s.lastSnap.Machine, s.prevFlag&(1<<9) == 0
	s.gatherMu.Unlock()
	at.based = m != nil && m.codeAddr(0) != 0
	insn := s.insnAtStop()
	if mi == stepInsn && halted && len(insn.Bytes) == 1 && insn.Bytes[0] == 0xf4 {
		s.emit(Event{Kind: EventOutput, Text: "hlt with interrupts off waits forever: use Pause to come back\n"})
	}
	line, publish := s.runMachine(c, mi, at, insn)
	close(c.done)
	if publish {
		s.publishStop(line, false)
	}
}

// pastPoint is the end of the instruction that Next runs past.
type pastPoint struct {
	addr uint64
	sp   uint64 // machinePos.sp before it
	num  string // the breakpoint at addr
}

// runMachine resumes the machine, which is at insn, with mi until a stop is for
// the user, and returns its record. It returns false when there is none to
// publish, as stepCounted does.
func (s *gdbSession) runMachine(c *countedStep, mi string, at machinePos, insn DisasmLine) (string, bool) {
	s.gatherMu.Lock()
	last := s.lastStop
	s.gatherMu.Unlock()
	run := func(mi string) (miRecord, error) {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()
		return s.conn.command(ctx, mi)
	}
	if mi == nextInsn && callsNext(insn.Bytes) {
		mi = stepInsn // it does not return to there
	}
	var past *pastPoint
	if mi == nextInsn && s.stepsOver(insn.Bytes) {
		pos, err := s.machinePos()
		if err != nil {
			return s.resumeFailed(err, last)
		}
		if isRepString(insn.Bytes) { // each repetition would stop at a breakpoint on it
			restore, err := s.disableAt(at.pc)
			if err != nil {
				return s.resumeFailed(err, last)
			}
			defer restore()
		}
		past = &pastPoint{addr: insn.Address + uint64(len(insn.Bytes)), sp: pos.sp}
		// Not a temporary one: GDB would delete it in a deeper call of a recursive
		// function, where it does not count.
		rec, err := run(fmt.Sprintf("-break-insert *0x%x", past.addr))
		if err != nil {
			return s.resumeFailed(err, last)
		}
		past.num = extractField(rec.Line, "number")
		defer func() { _, _ = run("-break-delete " + past.num) }()
		mi = "-exec-continue"
	}
	if mi == "-exec-continue" && c.edits != nil {
		c.live.Store(true) // for Next, which has been a step until here
	}
	judged := true // the breakpoints at at.pc: the user has seen the machine there
	for {
		stop, stepped, err := s.resumeMachine(mi, at, judged)
		if err != nil {
			return s.resumeFailed(err, last)
		}
		if stop == "" {
			return last, !s.ended.Load() && !s.isDead() && s.counted.Load() == c
		}
		// Only Pause is the user's. Others are of changeStops, maybe late ones.
		interrupted := extractField(stop, "signal-name") == "SIGINT" && !c.cancelled.Load()
		if interrupted {
			from := at.pc
			if at, err = s.machinePos(); err != nil {
				return s.resumeFailed(err, stop)
			}
			if stepped {
				judged = judged && at.pc == from
			} else {
				// GDB goes past a breakpoint by itself when its condition is false or
				// it only logs. That takes far longer than the machine needs to reach
				// it, so a machine found there is on its way past, unless it idles.
				// In a fast loop this can be wrong, see docs/tech-debt.md.
				judged = !at.based && !at.halted && s.hasBreakpointAt(at.pc)
			}
			c.makeEdits(true)
			if mi != "-exec-continue" && at.pc != from {
				return asStop(stop, `reason="end-stepping-range"`), true
			}
			continue
		}
		if mi != "-exec-continue" {
			return stop, true
		}
		line, pos, err := s.judgeStop(stop, past)
		if err != nil {
			return s.resumeFailed(err, stop)
		}
		if line != "" {
			return line, true
		}
		if c.cancelled.Load() {
			return asStop(stop, `reason="signal-received",signal-name="SIGINT"`), true
		}
		if !stepped { // else a breakpoint set here would count as judged
			c.makeEdits(false)
		}
		at, judged = pos, true
	}
}

// asStop returns the stop record line with other reasons.
func asStop(line, reason string) string {
	_, frame, _ := strings.Cut(line, "frame=")
	return "*stopped," + reason + ",frame=" + frame
}

// disableAt disables the breakpoints at addr until restore is called.
func (s *gdbSession) disableAt(addr uint64) (restore func(), err error) {
	nums, err := s.breakpointsAt(addr)
	if err != nil || len(nums) == 0 {
		return func() {}, err
	}
	run := func(mi string) error {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()
		_, err := s.conn.command(ctx, mi+strings.Join(nums, " "))
		return err
	}
	restore = func() { _ = run("-break-enable ") }
	if err := run("-break-disable "); err != nil {
		restore()
		return nil, err
	}
	return restore, nil
}

// resumeMachine sends mi and returns the stop that ends it. If mi is to go on and
// a breakpoint at the machine's position was judged, it only makes the step past
// that one, and reports that. GDB would make it unseen: an interrupt would not
// tell whether the machine has come back there since, and GDB would run on if the
// step powers the machine off. A breakpoint that was not judged stops the machine
// at once.
func (s *gdbSession) resumeMachine(mi string, at machinePos, judged bool) (stop string, stepped bool, err error) {
	goOn := mi == "-exec-continue"
	if !goOn && !at.based {
		stop, err = s.stepBatch(mi)
		return stop, true, err
	}
	nums, err := s.breakpointsAt(at.pc)
	if err != nil {
		return "", false, err
	}
	switch {
	case len(nums) == 0:
	case !judged:
		if !at.based {
			mi = fmt.Sprintf("-exec-jump *0x%x", at.pc) // continuing would step past it
		}
	case at.based: // GDB does not see it
		restore, err := s.disableAt(at.pc)
		if err != nil {
			return "", false, err
		}
		defer restore()
		mi, goOn = stepInsn, false
	default:
		mi, goOn = stepInsn, false
	}
	stop, err = s.stepBatch(mi)
	return stop, !goOn, err
}

// judgeStop returns the record to publish for stop, or "" and where the machine
// is when it is to run on. past is what Next runs past, if anything.
func (s *gdbSession) judgeStop(stop string, past *pastPoint) (line string, pos machinePos, err error) {
	seen := extractField(stop, "reason") == "breakpoint-hit"
	switch {
	case seen:
		// Another breakpoint there is the user's.
		if past == nil || extractField(stop, "bkptno") != past.num {
			return stop, pos, nil
		}
	case extractField(stop, "reason") != "end-stepping-range" && extractField(stop, "signal-name") != "SIGTRAP":
		return stop, pos, nil
	}
	if pos, err = s.machinePos(); err != nil {
		return "", pos, err
	}
	// Where GDB sees breakpoints, it has judged one that a step leads to.
	if !seen && (pos.based || extractField(stop, "signal-name") == "SIGTRAP") {
		nums, err := s.breakpointsAt(pos.pc)
		if err != nil {
			return "", pos, err
		}
		if len(nums) == 0 && extractField(stop, "signal-name") == "SIGTRAP" {
			return stop, pos, nil
		}
		for _, num := range nums {
			if past != nil && num == past.num {
				continue
			}
			if rec, ok := s.unseenHit(num); ok {
				reason := fmt.Sprintf(`reason="breakpoint-hit",disp="%s",bkptno="%s"`, extractField(rec, "disp"), extractField(rec, "number"))
				return asStop(stop, reason), pos, nil
			}
		}
	}
	if past != nil && pos.pc == past.addr && pos.sp >= past.sp {
		return asStop(stop, `reason="end-stepping-range"`), pos, nil
	}
	return "", pos, nil
}

// unseenHit decides, as GDB does where it sees one, whether the breakpoint num,
// which the machine has reached, stops it. It returns GDB's description of it.
func (s *gdbSession) unseenHit(num string) (rec string, hit bool) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	num, _, _ = strings.Cut(num, ".") // one location of it
	info, err := s.conn.command(ctx, "-break-info "+num)
	if err != nil {
		return "", false // deleted since
	}
	if extractField(info.Line, "type") == "dprintf" {
		if !s.saidLogpoint.Swap(true) {
			s.emit(Event{Kind: EventOutput, Text: basedLogpointNote + "\n"})
		}
		return "", false
	}
	if cond := extractField(info.Line, "cond"); cond != "" {
		v, err := s.conn.command(ctx, "-data-evaluate-expression "+miQuote("("+cond+") != 0"))
		if err != nil {
			s.emit(Event{Kind: EventOutput, Text: fmt.Sprintf("Error in testing condition for breakpoint %s:\n%v\n", num, err)})
			return info.Line, true
		}
		if extractField(v.Line, "value") == "0" {
			return "", false
		}
	}
	if left, _ := strconv.Atoi(extractField(info.Line, "ignore")); left > 0 {
		_, _ = s.conn.command(ctx, fmt.Sprintf("-break-after %s %d", num, left-1))
		return "", false
	}
	return info.Line, true
}

// machineCommand handles the console command cmd if it runs the program in a
// way that a machine session cannot leave to GDB.
func (e *GDBEngine) machineCommand(s *gdbSession, cmd string) (handled bool, err error) {
	inner, _ := innerCommand(cmd)
	word, rest := commandWord(inner)
	if namesCommand(word, startCommands...) {
		return true, errors.New("GDB cannot boot the machine: restart the debug session")
	}
	if !namesCommand(word, forwardCommands...) && !isReverseExec(inner) {
		return false, nil
	}
	if s.shutDown.Load() {
		return true, ErrMachineReset
	}
	if _, count, ok := parseTypedStep(cmd); ok && count == "" {
		return false, nil // typedStep makes it the button
	}
	rest = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "&"))
	if inner == cmd && rest == "" && namesCommand(word, [2]string{"continue", "co"}, [2]string{"c", "c"}, [2]string{"fg", "fg"}) {
		return true, e.Continue()
	}
	err = s.need64(`"` + cmd + `" works`)
	return err != nil, err
}
