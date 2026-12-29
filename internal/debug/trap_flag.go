package debug

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"
)

// runPastFlagInsn takes over from the resume command mi when the program is
// stopped on a pushf, popf or iretq, or on a repeated string instruction that mi
// steps over, and reports whether nothing is left for mi to do.
//
// Single-stepping one of these leaves the CPU's trap flag in the program, which
// then gets SIGTRAP after every instruction: pushf saves the flag, and after a
// popf or iretq Linux takes the flag of all later steps for the program's own,
// so clearing it does not last. They run to a temporary breakpoint instead,
// which also keeps a trap flag that the program set itself.
//
// In a replay or while GDB records, where GDB steps every instruction by itself,
// it takes over only the repeated string instruction.
func (s *gdbSession) runPastFlagInsn(mi string) (done bool) {
	step := mi == stepInsn || mi == nextInsn
	if !step && mi != "-exec-continue" {
		return false
	}
	insn := s.insnAtStop()
	var stop string
	switch {
	case mi == nextInsn && isRepString(insn.Bytes):
		stop, done = s.pastRepeat(insn)
	case s.replay || s.currentRecordStatus().Mode == RecordFull:
		return false
	default:
		stop, done = s.pastFlagInsn(insn, step)
	}
	if stop != "" {
		s.publishStop(stop, false)
	}
	return done
}

// pastFlagInsn runs the program past insn, the pushf, popf or iretq it is
// stopped on, with a single step when step is true and until the next stop
// otherwise. It returns the stop record that ends a step or interrupted the way
// there, "" when the program ended or still runs. done is false when insn is
// none of these or the program is to be resumed as usual from where it is now.
func (s *gdbSession) pastFlagInsn(insn DisasmLine, step bool) (stop string, done bool) {
	next, ok := s.addrAfterFlagInsn(insn)
	if !ok {
		return "", false
	}
	return s.pastInsn(insn, next, step)
}

// pastRepeat runs all repetitions of insn, the repeated string instruction the
// program is stopped on, with the results of pastFlagInsn for a step. done is
// false, which leaves one repetition to nexti, when what follows insn cannot
// hold a breakpoint.
func (s *gdbSession) pastRepeat(insn DisasmLine) (stop string, done bool) {
	next := insn.Address + uint64(len(insn.Bytes))
	if !s.readable(next) {
		return "", false
	}
	return s.pastInsn(insn, next, true)
}

// readable reports whether the byte at addr can be read.
func (s *gdbSession) readable(addr uint64) bool {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	_, err := s.readMemory(ctx, fmt.Sprintf("0x%x", addr), 1)
	return err == nil
}

// pastInsn is pastFlagInsn once next, the address that runs after insn, is known.
func (s *gdbSession) pastInsn(insn DisasmLine, next uint64, step bool) (stop string, done bool) {
	// GDB steps to leave a breakpoint, so the ones here have to be off.
	here, err := s.breakpointsAt(insn.Address)
	if err != nil || !step && len(here) == 0 {
		return "", false
	}
	stop, reached, err := s.runToTemp(next, here)
	if err != nil || reached && !step {
		return "", false // resume from wherever the program is now
	}
	if reached {
		_, frame, _ := strings.Cut(stop, "frame=")
		stop = `*stopped,reason="end-stepping-range",frame=` + frame
	}
	return stop, true
}

// isFlagInsn reports whether single-stepping mnemonic leaves the trap flag set.
func isFlagInsn(mnemonic string) bool {
	return strings.HasPrefix(mnemonic, "pushf") || strings.HasPrefix(mnemonic, "popf") || mnemonic == "iretq"
}

// addrAfterFlagInsn returns the address that runs after insn, or false when insn
// is not a pushf, popf or iretq or that address cannot hold a breakpoint.
func (s *gdbSession) addrAfterFlagInsn(insn DisasmLine) (uint64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	next := insn.Address + uint64(len(insn.Bytes))
	m := mnemonicOf(insn.Text)
	if !isFlagInsn(m) {
		return 0, false
	}
	if m == "iretq" {
		target, err := s.readMemory(ctx, "$rsp", 8)
		if err != nil || len(target) < 8 {
			return 0, false
		}
		next = binary.LittleEndian.Uint64(target)
	}
	return next, s.readable(next)
}

// runToTemp runs the program to a temporary breakpoint at addr while the
// breakpoints numbered off are disabled. It returns the stop record without
// publishing it, or "" when the program ended or the event worker publishes the
// stop. It waits as long as the program runs: a recorded repeat can take
// minutes, and Interrupt ends it. reached is false
// when something else stopped the program, such as a breakpoint of the user's
// at addr. After an error the program has not run.
func (s *gdbSession) runToTemp(addr uint64, off []string) (stop string, reached bool, err error) {
	run := func(mi string) (miRecord, error) {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()
		return s.conn.command(ctx, mi)
	}
	if len(off) > 0 {
		nums := strings.Join(off, " ")
		defer func() { _, _ = run("-break-enable " + nums) }()
		if _, err := run("-break-disable " + nums); err != nil {
			return "", false, err
		}
	}
	rec, err := run(fmt.Sprintf("-break-insert -t *0x%x", addr))
	if err != nil {
		return "", false, err
	}
	num := extractField(rec.Line, "number")
	defer func() {
		if !reached { // GDB deletes it when it is
			_, _ = run("-break-delete " + num)
		}
	}()

	stopped := make(chan string, 1)
	s.ownStop.Store(&stopped)
	if _, err := run("-exec-continue"); err != nil {
		s.ownStop.Store(nil)
		return "", false, err
	}
	select {
	case stop = <-stopped:
	case <-s.dead:
	}
	return stop, extractField(stop, "bkptno") == num, nil
}

// takeOwnStop hands a stop record to runToTemp and reports whether it was
// waiting for one; the caller must then not publish the stop.
func (s *gdbSession) takeOwnStop(line string) bool {
	ch := s.ownStop.Swap(nil)
	if ch == nil {
		return false
	}
	*ch <- line
	return true
}
