//go:build linux && rr

package debug

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/pty"
	"asm-ide/internal/toolchain"
)

const rrTimeout = 20 * time.Second

// rrProgram is read, two calls to helper, write "hi", exit(3).
const rrProgram = `.intel_syntax noprefix
.section .bss
buf: .skip 16
.section .data
.global counter
counter: .quad 0
msg: .ascii "hi\n"
.section .text
.global _start
_start:
    mov rax, 0              # entry
    mov rdi, 0
    lea rsi, [rip+buf]
    mov rdx, 16
    syscall
    mov r12, rax            # saved
    nop                     # aftersaved
    call helper             # call1
    call helper             # call2
    mov rax, 1              # aftercalls
    mov rdi, 1
    lea rsi, [rip+msg]
    mov rdx, 3
    syscall                 # write
    mov rax, 60
    mov rdi, 3
    syscall
helper:
    push rbx
    mov rbx, 7              # inhelper
    add qword ptr [rip+counter], 1
    pop rbx                 # popped
    ret
`

const rrCrashProgram = `.intel_syntax noprefix
.section .text
.global _start
_start:
    mov rbx, 5
    call helper             # call1
    mov rax, 60
    syscall
helper:
    mov rbx, 7              # inhelper
    mov qword ptr [0x10], 1 # fault
    ret
`

// lineOf returns the 1-based line of src that ends with the marker comment.
func lineOf(t *testing.T, src, marker string) int {
	t.Helper()
	for i, l := range strings.Split(src, "\n") {
		if strings.HasSuffix(l, "# "+marker) {
			return i + 1
		}
	}
	t.Fatalf("no line marked %q", marker)
	return 0
}

// rrFixture builds src, records one run of it with rr and returns an engine and
// the spec that replays the recording. It never skips.
func rrFixture(t *testing.T, src, stdin string, libc bool) (*GDBEngine, LaunchSpec) {
	t.Helper()
	br, err := toolchain.GASBackend{}.Build(t.Context(), toolchain.BuildRequest{Source: src, LinkLibc: libc})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	if err != nil {
		t.Fatalf("rr tests need as, ld and gcc: %v", err)
	}
	trace := filepath.Join(t.TempDir(), "trace")
	rec := exec.Command("rr", "record", "-o", trace, br.BinaryPath)
	rec.Stdin = strings.NewReader(stdin)
	// The program's own status (non-zero exit, fatal signal) is not a failure.
	out, recErr := rec.CombinedOutput()
	if _, err := os.Stat(filepath.Join(trace, "version")); err != nil {
		t.Fatalf("rr tests need rr on PATH (run make rr-test): rr record: %v\n%s", recErr, out)
	}
	eng := NewGDBEngine()
	t.Cleanup(eng.Stop)
	return eng, LaunchSpec{BinaryPath: br.BinaryPath, ReplayTrace: trace, Syntax: "intel"}
}

func rrStart(t *testing.T, eng *GDBEngine, spec LaunchSpec) (<-chan Event, Snapshot) {
	t.Helper()
	ch, err := eng.Start(t.Context(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return ch, waitEvent(t, ch, EventStopped, rrTimeout).Snapshot
}

// rrDo runs an execution command and returns the stop it produces.
func rrDo(t *testing.T, ch <-chan Event, cmd func() error) Snapshot {
	t.Helper()
	if err := cmd(); err != nil {
		t.Fatalf("command: %v", err)
	}
	return waitEvent(t, ch, EventStopped, rrTimeout).Snapshot
}

// stepTo runs cmd until the stop is on line.
func stepTo(t *testing.T, ch <-chan Event, cmd func() error, line int) Snapshot {
	t.Helper()
	for range 40 {
		if snap := rrDo(t, ch, cmd); snap.Line == line {
			return snap
		}
	}
	t.Fatalf("line %d not reached", line)
	return Snapshot{}
}

func reg(t *testing.T, snap Snapshot, name string) uint64 {
	t.Helper()
	r, ok := regValue(snap, name)
	if !ok {
		t.Fatalf("no register %s", name)
	}
	return r.Value
}

// counterAddr is the address of the program's counter symbol.
func counterAddr(t *testing.T, eng *GDBEngine) uint64 {
	t.Helper()
	addr, err := eng.EvalAddress("&counter")
	if err != nil {
		t.Fatalf("address of counter: %v", err)
	}
	return addr
}

func wantAt(t *testing.T, snap Snapshot, reason string, line int) {
	t.Helper()
	if snap.StopReason != reason || snap.Line != line {
		t.Fatalf("stop = %q at line %d, want %q at line %d", snap.StopReason, snap.Line, reason, line)
	}
}

func TestRRReplayEntryAndReverseAcrossCall(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, snap := rrStart(t, eng, spec)
	wantAt(t, snap, "entry", lineOf(t, rrProgram, "entry"))
	if snap.Record.Mode != RecordReplay || !snap.Record.AtHistoryStart || snap.Record.Max != 0 || snap.Record.Logged != 0 {
		t.Fatalf("entry record status = %+v", snap.Record)
	}
	if err := eng.ReverseStepInstruction(); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("reverse at entry = %v, want ErrNoHistory", err)
	}
	// A republish is not a new stop, and the start stays parked.
	if err := eng.SetDisassemblyFlavor("att"); err != nil {
		t.Fatalf("flavor: %v", err)
	}
	if re := waitEvent(t, ch, EventStopped, rrTimeout).Snapshot; re.StopReason != "refresh" || !re.Record.AtHistoryStart || re.Record.Message != "" {
		t.Fatalf("republish at entry = %q %+v", re.StopReason, re.Record)
	}

	after := stepTo(t, ch, eng.NextInstruction, lineOf(t, rrProgram, "aftersaved"))
	if got := reg(t, after, "R12"); got != 4 {
		t.Fatalf("r12 = %d, want 4", got)
	}
	before := stepTo(t, ch, eng.NextInstruction, lineOf(t, rrProgram, "call1"))
	if got := reg(t, before, "R12"); got != 4 {
		t.Fatalf("r12 = %d, want 4", got)
	}
	rrDo(t, ch, eng.NextInstruction) // over call1
	back := rrDo(t, ch, eng.ReverseNextInstruction)
	if back.Line != before.Line || back.RSP != before.RSP || reg(t, back, "RBX") != reg(t, before, "RBX") {
		t.Fatalf("reverse next: line %d rsp %#x rbx %d, want line %d rsp %#x rbx %d",
			back.Line, back.RSP, reg(t, back, "RBX"), before.Line, before.RSP, reg(t, before, "RBX"))
	}
	back = rrDo(t, ch, eng.ReverseStepInstruction) // back to aftersaved
	if got := reg(t, back, "R12"); got != 4 || back.Line != after.Line {
		t.Fatalf("backward: r12 = %d at line %d, want 4 at %d", got, back.Line, after.Line)
	}
}

func TestRRReplayStartOfHistoryIsParked(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, entry := rrStart(t, eng, spec)
	rrDo(t, ch, eng.StepInstruction)
	snap := rrDo(t, ch, eng.ReverseStepInstruction)
	if snap.StopReason != "no-history" || !snap.Record.AtHistoryStart || snap.RIP != entry.RIP {
		t.Fatalf("stop = %q start=%v rip=%#x, want no-history at %#x", snap.StopReason, snap.Record.AtHistoryStart, snap.RIP, entry.RIP)
	}
	if err := eng.ReverseStepInstruction(); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("reverse while parked = %v, want ErrNoHistory", err)
	}
	for quiet := time.After(200 * time.Millisecond); ; {
		select {
		case ev, ok := <-ch:
			if !ok || ev.Kind == EventStopped || ev.Kind == EventExited {
				t.Fatalf("event after refused command: %+v (channel open: %v)", ev.Kind, ok)
			}
			continue
		case <-quiet:
		}
		break
	}
	if err := eng.StepInstruction(); err != nil {
		t.Fatalf("step after parking: %v", err)
	}
	for deadline := time.After(rrTimeout); ; {
		select {
		case ev, ok := <-ch:
			if !ok || ev.Kind == EventExited {
				t.Fatal("session exited")
			}
			if ev.Kind != EventStopped {
				continue
			}
			if ev.Snapshot.Record.AtHistoryStart || ev.Snapshot.Record.Message != "" {
				t.Fatalf("still parked after a forward step: %+v", ev.Snapshot.Record)
			}
		case <-deadline:
			t.Fatal("no stop after the step")
		}
		break
	}

	write := lineOf(t, rrProgram, "write")
	bp := Breakpoint{File: entry.File, Line: write}
	if err := eng.SetBreakpoints([]Breakpoint{bp}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	wantAt(t, rrDo(t, ch, eng.Continue), "breakpoint-hit", write)
	if err := eng.SetBreakpoints(nil); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	snap = rrDo(t, ch, eng.ReverseContinue)
	if snap.StopReason != "no-history" || !snap.Record.AtHistoryStart || snap.RIP != entry.RIP {
		t.Fatalf("reverse continue = %q %+v rip=%#x", snap.StopReason, snap.Record, snap.RIP)
	}
}

func TestRRReplayEndOfRecording(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, _ := rrStart(t, eng, spec)
	atEnd := func(snap Snapshot) {
		t.Helper()
		if snap.StopReason != "replay-end" || snap.Signal != "" || snap.Crash != nil || !snap.Record.AtHistoryEnd || snap.Record.Message != ErrReplayEnd.Error() {
			t.Fatalf("stop = %q signal %q crash %v record %+v, want the end of the recording", snap.StopReason, snap.Signal, snap.Crash, snap.Record)
		}
	}
	refused := func() {
		t.Helper()
		for name, cmd := range map[string]func() error{
			"Continue":          eng.Continue,
			"StepInstruction":   eng.StepInstruction,
			"NextInstruction":   eng.NextInstruction,
			"StepOut":           eng.StepOut,
			"ContinueUntilCall": eng.ContinueUntilCall,
			"RunToAddress":      func() error { return eng.RunToAddress(0x401000) },
			"RunToLocation":     func() error { return eng.RunToLocation(Breakpoint{File: "x.s", Line: 1}) },
		} {
			if err := cmd(); !errors.Is(err, ErrReplayEnd) {
				t.Fatalf("%s at the end = %v, want ErrReplayEnd", name, err)
			}
		}
	}
	atEnd(rrDo(t, ch, eng.Continue))
	refused()
	// A republish of the same stop must keep the session parked.
	if err := eng.SetDisassemblyFlavor("att"); err != nil {
		t.Fatalf("flavor: %v", err)
	}
	if snap := waitEvent(t, ch, EventStopped, rrTimeout).Snapshot; !snap.Record.AtHistoryEnd || snap.StopReason != "refresh" {
		t.Fatalf("republish unparked the end: %q %+v", snap.StopReason, snap.Record)
	}
	refused()

	snap := rrDo(t, ch, eng.ReverseStepInstruction)
	if snap.Record.AtHistoryEnd || snap.Record.Message != "" {
		t.Fatalf("still parked after a reverse step: %+v", snap.Record)
	}
	atEnd(rrDo(t, ch, eng.Continue))
}

func TestRRReplayIsReadOnly(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, entry := rrStart(t, eng, spec)
	counter := counterAddr(t, eng)
	for name, err := range map[string]error{
		"WriteRegister":      eng.WriteRegister("rbx", 5),
		"ToggleFlag":         eng.ToggleFlag("ZF"),
		"WriteMemory":        eng.WriteMemory(counter, []byte{1}),
		"SetNextInstruction": eng.SetNextInstruction(entry.RIP),
		"WriteSIMDLane":      eng.WriteSIMDLane("xmm0", "int32", 0, "1"),
	} {
		if !errors.Is(err, ErrReplayReadOnly) {
			t.Errorf("%s = %v, want ErrReplayReadOnly", name, err)
		}
	}
	for name, err := range map[string]error{
		"SetSyscallCatch":      eng.SetSyscallCatch(true),
		"ContinueUntilSyscall": eng.ContinueUntilSyscall(),
		"ContinueUntilExit":    eng.ContinueUntilExit(),
	} {
		if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "syscall catchpoints are not available in an rr replay") {
			t.Errorf("%s = %v, want ErrUnsupported", name, err)
		}
	}
	for _, on := range []bool{true, false} {
		if err := eng.SetRecording(on); err == nil {
			t.Errorf("SetRecording(%v) succeeded", on)
		}
	}
	snap := rrDo(t, ch, eng.StepInstruction) // mov rax, 0: does not write rbx
	if got := reg(t, snap, "RBX"); got != 0 {
		t.Fatalf("rbx = %d, want 0: the refused write went through", got)
	}
}

func TestRRReplayWatchpointBothDirections(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, _ := rrStart(t, eng, spec)
	if _, err := eng.AddWatchpoint(WatchpointSpec{Expr: "counter", Width: 8, Kind: WatchWrite}); err != nil {
		t.Fatalf("AddWatchpoint: %v", err)
	}
	inHelper := func(snap Snapshot) {
		t.Helper()
		lo, hi := lineOf(t, rrProgram, "inhelper"), lineOf(t, rrProgram, "popped")
		if snap.StopReason != "watchpoint-trigger" || snap.Line < lo || snap.Line > hi {
			t.Fatalf("stop = %q at line %d, want a watchpoint in helper", snap.StopReason, snap.Line)
		}
	}
	inHelper(rrDo(t, ch, eng.Continue))
	inHelper(rrDo(t, ch, eng.Continue))
	if snap := rrDo(t, ch, eng.Continue); snap.StopReason != "replay-end" {
		t.Fatalf("third continue = %q", snap.StopReason)
	}
	back := rrDo(t, ch, eng.ReverseContinue)
	inHelper(back)
	got, err := eng.ReadMemory(counterAddr(t, eng), 8)
	if err != nil || !bytes.Equal(got, []byte{1, 0, 0, 0, 0, 0, 0, 0}) {
		t.Fatalf("counter = %v, %v, want 1", got, err)
	}
}

func TestRRReplayVMMapComesFromGDB(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	_, snap := rrStart(t, eng, spec)
	has := func(f func(ProcMap) bool) bool { return slices.ContainsFunc(snap.VMMap, f) }
	if !has(func(m ProcMap) bool {
		return m.Perms == "r-xp" && filepath.Base(m.Path) == filepath.Base(spec.BinaryPath)
	}) {
		t.Errorf("no code mapping of the binary in %+v", snap.VMMap)
	}
	if !has(func(m ProcMap) bool { return m.Path == "[stack]" }) {
		t.Errorf("no [stack] mapping in %+v", snap.VMMap)
	}
	if len(snap.Stack) == 0 || ClassifyPointer(snap.Stack[0].Address, snap.VMMap) != "stack" {
		t.Errorf("first stack slot not classified as stack")
	}
}

func TestRRReplayStopAtMain(t *testing.T) {
	src := ".intel_syntax noprefix\n.text\n.global main\nmain:\n    mov eax, 7 # first\n    ret\n"
	eng, spec := rrFixture(t, src, "", true)
	spec.StopAtMain = true
	ch, snap := rrStart(t, eng, spec)
	wantAt(t, snap, "breakpoint-hit", lineOf(t, src, "first"))
	if snap.Record.Mode != RecordReplay || snap.Record.AtHistoryStart {
		t.Fatalf("record = %+v", snap.Record)
	}
	select {
	case ev := <-ch:
		if ev.Kind == EventStopped {
			t.Fatalf("second stop event: %q", ev.Snapshot.StopReason)
		}
	case <-time.After(300 * time.Millisecond):
	}
	// The recording starts in the dynamic loader.
	if snap = rrDo(t, ch, eng.ReverseContinue); snap.StopReason != "no-history" || !snap.Record.AtHistoryStart {
		t.Fatalf("reverse from main = %q %+v, want the start", snap.StopReason, snap.Record)
	}
}

func TestRRReplayOutputGoesToTTY(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatalf("pty: %v", err)
	}
	t.Cleanup(func() { _ = slave.Close(); _ = master.Close() })
	spec.TTY = slave.Name()
	ch, _ := rrStart(t, eng, spec)
	got := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(master).ReadString('\n')
		got <- line
	}()
	if snap := rrDo(t, ch, eng.Continue); snap.StopReason != "replay-end" {
		t.Fatalf("continue = %q, want replay-end", snap.StopReason)
	}
	select {
	case line := <-got:
		if strings.TrimRight(line, "\r\n") != "hi" {
			t.Fatalf("tty output = %q", line)
		}
	case <-time.After(rrTimeout):
		t.Fatal("no output on the tty")
	}
}

func TestRRReplayStopKillsServer(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, _ := rrStart(t, eng, spec)
	running := func() bool {
		cmdlines, _ := filepath.Glob("/proc/[0-9]*/cmdline")
		for _, f := range cmdlines {
			if raw, err := os.ReadFile(f); err == nil && bytes.Contains(raw, []byte(spec.ReplayTrace)) {
				return true
			}
		}
		return false
	}
	if !running() {
		t.Fatal("rr replay not running during the session")
	}
	eng.Stop()
	waitClosed(t, ch, rrTimeout)
	if running() {
		t.Fatal("a process still holds the trace directory")
	}
}

func TestRRReplayCrash(t *testing.T) {
	eng, spec := rrFixture(t, rrCrashProgram, "", false)
	ch, _ := rrStart(t, eng, spec)
	fault := rrDo(t, ch, eng.Continue)
	line := lineOf(t, rrCrashProgram, "fault")
	if fault.Signal != "SIGSEGV" || fault.Line != line || fault.Crash == nil || fault.Record.AtHistoryEnd {
		t.Fatalf("fault stop = %q line %d crash %v record %+v", fault.Signal, fault.Line, fault.Crash, fault.Record)
	}
	if fault.Crash.FaultAddr != 0 || fault.Crash.Code != 0 || !strings.Contains(fault.Crash.Summary, "does not report the fault address") {
		t.Fatalf("crash = %+v", fault.Crash)
	}
	// Ruling 14: the first reverse step answers with the same fault.
	snap := rrDo(t, ch, eng.ReverseStepInstruction)
	if snap.RIP != fault.RIP || snap.Signal != "SIGSEGV" {
		t.Fatalf("first reverse step = %#x %q", snap.RIP, snap.Signal)
	}
	snap = rrDo(t, ch, eng.ReverseStepInstruction)
	if snap.Signal != "" || snap.Line != lineOf(t, rrCrashProgram, "inhelper") {
		t.Fatalf("second reverse step = %q line %d", snap.Signal, snap.Line)
	}
	snap = rrDo(t, ch, eng.ReverseStepInstruction)
	if snap.Line != lineOf(t, rrCrashProgram, "call1") || reg(t, snap, "RBX") == 7 {
		t.Fatalf("third reverse step = line %d rbx %d", snap.Line, reg(t, snap, "RBX"))
	}
	stepTo(t, ch, eng.StepInstruction, line)
	if snap = rrDo(t, ch, eng.StepInstruction); snap.Signal != "SIGSEGV" { // the fault again
		t.Fatalf("step onto the fault = %q %q", snap.StopReason, snap.Signal)
	}
	snap = rrDo(t, ch, eng.StepInstruction)
	if snap.StopReason != "replay-end" || !snap.Record.AtHistoryEnd {
		t.Fatalf("step past the fault = %q %+v", snap.StopReason, snap.Record)
	}
	eng.Stop()

	eng2 := NewGDBEngine()
	t.Cleanup(eng2.Stop)
	ch, _ = rrStart(t, eng2, spec)
	rrDo(t, ch, eng2.Continue)
	// Continuing past the fault parks at the end instead of ending the session.
	if snap = rrDo(t, ch, eng2.Continue); snap.StopReason != "replay-end" || !snap.Record.AtHistoryEnd {
		t.Fatalf("continue past the fault = %q %+v", snap.StopReason, snap.Record)
	}
	select {
	case ev, open := <-ch:
		if !open || ev.Kind == EventExited {
			t.Fatalf("session ended: open=%v %+v", open, ev)
		}
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRRReplayMissingTrace(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	for _, dir := range []string{t.TempDir(), "relative/trace"} {
		spec.ReplayTrace = dir
		if _, err := eng.Start(t.Context(), spec); err == nil || !strings.Contains(err.Error(), "no rr recording at "+dir) {
			t.Errorf("Start(%q) = %v, want no rr recording", dir, err)
		}
	}
}

// A replay refuses breakpoint changes while the program runs, yet GDB drops a
// breakpoint it refused to delete. Wanting it again must insert it again.
func TestRRReplayBreakpointChangeWhileRunning(t *testing.T) {
	const src = `.intel_syntax noprefix
.section .text
.global _start
_start:
    nop
    mov ebx, 1              # before
    mov ecx, 2000000000
spin:
    dec ecx
    jnz spin
    mov eax, 60
    syscall
`
	eng, spec := rrFixture(t, src, "", false)
	ch, entry := rrStart(t, eng, spec)
	line := lineOf(t, src, "before")
	bps := []Breakpoint{{File: entry.File, Line: line}}
	for range 3 { // past the breakpoint's line
		rrDo(t, ch, eng.StepInstruction)
	}
	if err := eng.SetBreakpoints(bps); err != nil {
		t.Fatal(err)
	}
	if err := eng.Continue(); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, ch, EventRunning, rrTimeout)
	for _, want := range [][]Breakpoint{nil, bps} {
		if err := eng.SetBreakpoints(want); err == nil || !strings.Contains(err.Error(), "target is running") {
			t.Fatalf("SetBreakpoints(%v) while running = %v", want, err)
		}
	}
	waitEvent(t, ch, EventStopped, rrTimeout)
	if err := eng.SetBreakpoints(bps); err != nil {
		t.Fatalf("retry at the stop: %v", err)
	}
	rec, err := eng.currentSession().conn.command(t.Context(), "-break-list")
	if err != nil || strings.Count(rec.Line, "bkpt={") != 1 {
		t.Fatalf("GDB holds %q (%v), want the one breakpoint", rec.Line, err)
	}
	if snap := rrDo(t, ch, eng.ReverseContinue); snap.Line != line || snap.Breakpoint == nil {
		t.Fatalf("reverse continue stopped on line %d (%s, breakpoint %v), want the breakpoint on %d",
			snap.Line, snap.StopReason, snap.Breakpoint, line)
	}
}

// rrRunLog runs an execution command and returns the stop it produces with the
// Console lines that start with prefix, in order. It adds the trace rows that
// arrive meanwhile to traces, unless that is nil.
func rrRunLog(t *testing.T, ch <-chan Event, prefix string, traces *int, cmd func() error) (Snapshot, []string) {
	t.Helper()
	if err := cmd(); err != nil {
		t.Fatalf("command: %v", err)
	}
	var out strings.Builder
	for deadline := time.After(rrTimeout); ; {
		select {
		case ev, ok := <-ch:
			if !ok || ev.Kind == EventExited {
				t.Fatalf("session ended while running; output:\n%s", out.String())
			}
			if ev.Kind == EventOutput {
				out.WriteString(ev.Text)
			}
			if ev.Kind == EventTrace && traces != nil {
				*traces++
			}
			if ev.Kind != EventStopped {
				continue
			}
			var lines []string
			for l := range strings.Lines(out.String()) {
				if strings.HasPrefix(l, prefix) {
					lines = append(lines, strings.TrimSpace(l))
				}
			}
			return ev.Snapshot, lines
		case <-deadline:
			t.Fatalf("no stop; output:\n%s", out.String())
		}
	}
}

func wantRRStart(t *testing.T, snap, entry Snapshot) {
	t.Helper()
	if snap.StopReason != "no-history" || !snap.Record.AtHistoryStart || snap.RIP != entry.RIP {
		t.Fatalf("stop = %q start=%v rip=%#x, want no-history at %#x", snap.StopReason, snap.Record.AtHistoryStart, snap.RIP, entry.RIP)
	}
}

// Going backward, GDB steps off a breakpoint it does not stop at and resumes.
// When that step ends on the first instruction of the recording, rr dies on the
// resume, so these programs put the breakpoint on the second one.

const rrCountdown = `.intel_syntax noprefix
.text
.global _start
_start:
    mov rcx, 3              # first
again:
    dec rcx                 # second
    jnz again
    mov eax, 60
    xor edi, edi
    syscall
`

func TestRRLogPrintsBackwardToTheStart(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	bp := Breakpoint{File: entry.File, Line: lineOf(t, rrCountdown, "second"), LogMessage: "rcx={$rcx:d}"}
	if err := eng.SetBreakpoints([]Breakpoint{bp}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	for round := range 2 {
		snap, got := rrRunLog(t, ch, "rcx=", nil, eng.Continue)
		if want := []string{"rcx=3", "rcx=2", "rcx=1"}; snap.StopReason != "replay-end" || !slices.Equal(got, want) {
			t.Fatalf("round %d: forward = %q %v, want replay-end %v", round, snap.StopReason, got, want)
		}
		snap, got = rrRunLog(t, ch, "rcx=", nil, eng.ReverseContinue)
		if want := []string{"rcx=1", "rcx=2", "rcx=3"}; !slices.Equal(got, want) {
			t.Fatalf("round %d: backward = %v, want %v", round, got, want)
		}
		wantRRStart(t, snap, entry)
	}
}

func TestRRSkippedBreakpointBackwardToTheStart(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	bp := Breakpoint{File: entry.File, Line: lineOf(t, rrCountdown, "second"), IgnoreCount: 100}
	if err := eng.SetBreakpoints([]Breakpoint{bp}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	if snap := rrDo(t, ch, eng.Continue); snap.StopReason != "replay-end" {
		t.Fatalf("continue = %q", snap.StopReason)
	}
	snap, got := rrRunLog(t, ch, "", nil, eng.ReverseContinue)
	wantRRStart(t, snap, entry)
	if out := strings.Join(got, "\n"); !strings.Contains(out, "Reached start of recorded history") || strings.Contains(out, "Breakpoint ") {
		t.Fatalf("the Console names the engine's own breakpoint:\n%s", out)
	}
}

// rrLoopToEntry passes the address where the recording starts, with the same
// stack pointer, without being at the start.
const rrLoopToEntry = `.intel_syntax noprefix
.data
.global counter
counter: .quad 0
.text
.global _start
_start:
    inc qword ptr [counter] # first
    cmp qword ptr [counter], 3 # second
    jne _start
    mov eax, 60
    xor edi, edi
    syscall
`

func TestRRLogBackwardThroughLoopToEntry(t *testing.T) {
	eng, spec := rrFixture(t, rrLoopToEntry, "", false)
	ch, entry := rrStart(t, eng, spec)
	bp := Breakpoint{File: entry.File, Line: lineOf(t, rrLoopToEntry, "second"), LogMessage: "n={*(long*)&counter:d}"}
	if err := eng.SetBreakpoints([]Breakpoint{bp}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	if snap := rrDo(t, ch, eng.Continue); snap.StopReason != "replay-end" {
		t.Fatalf("continue = %q", snap.StopReason)
	}
	snap, got := rrRunLog(t, ch, "n=", nil, eng.ReverseContinue)
	if want := []string{"n=3", "n=2", "n=1"}; !slices.Equal(got, want) {
		t.Fatalf("backward = %v, want %v", got, want)
	}
	wantRRStart(t, snap, entry)
	if n, err := eng.ReadMemory(counterAddr(t, eng), 8); err != nil || !bytes.Equal(n, make([]byte, 8)) {
		t.Fatalf("counter at the start = %v, %v, want 0", n, err)
	}
}

func TestRRLaterPassOverEntryIsNotTheStart(t *testing.T) {
	eng, spec := rrFixture(t, rrLoopToEntry, "", false)
	ch, entry := rrStart(t, eng, spec)
	first := lineOf(t, rrLoopToEntry, "first")

	for range 4 { // inc, cmp, jne, inc
		rrDo(t, ch, eng.StepInstruction)
	}
	wantAt(t, rrDo(t, ch, eng.ReverseStepInstruction), "end-stepping-range", first)

	if err := eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: first}}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	for rrDo(t, ch, eng.Continue).StopReason != "replay-end" {
	}
	for _, want := range []byte{2, 1, 0} {
		snap := rrDo(t, ch, eng.ReverseContinue)
		n, err := eng.ReadMemory(counterAddr(t, eng), 1)
		if err != nil || n[0] != want || snap.Record.AtHistoryStart != (want == 0) {
			t.Fatalf("counter = %v (%v), at start = %v; want counter %d", n, err, snap.Record.AtHistoryStart, want)
		}
	}
	if err := eng.ReverseContinue(); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("reverse at the start = %v, want ErrNoHistory", err)
	}
}

func TestRRLogBackwardOverFirstCall(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    call f                  # first
    mov eax, 60             # aftercall
    xor edi, edi
    syscall
f:
    mov ebx, 7              # second
    ret
`
	eng, spec := rrFixture(t, src, "", false)
	ch, entry := rrStart(t, eng, spec)
	bp := Breakpoint{File: entry.File, Line: lineOf(t, src, "second"), LogMessage: "f"}
	if err := eng.SetBreakpoints([]Breakpoint{bp}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	if snap := rrDo(t, ch, eng.NextInstruction); snap.Line != lineOf(t, src, "aftercall") {
		t.Fatalf("next stopped at line %d", snap.Line)
	}
	snap, got := rrRunLog(t, ch, "f", nil, eng.ReverseNextInstruction)
	if !slices.Equal(got, []string{"f"}) {
		t.Fatalf("backward = %v, want [f]", got)
	}
	wantRRStart(t, snap, entry)
}

func TestRRUserBreakpointAtTheStart(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	bp := Breakpoint{File: entry.File, Line: lineOf(t, rrCountdown, "first")}
	if err := eng.SetBreakpoints([]Breakpoint{bp}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	if snap := rrDo(t, ch, eng.Continue); snap.StopReason != "replay-end" {
		t.Fatalf("continue = %q", snap.StopReason)
	}
	snap := rrDo(t, ch, eng.ReverseContinue)
	wantRRStart(t, snap, entry)
	if snap.Breakpoint == nil || *snap.Breakpoint != bp {
		t.Fatalf("breakpoint = %+v, want %+v", snap.Breakpoint, bp)
	}
}

func TestRRConsoleReverseContinueIsGuarded(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	second := lineOf(t, rrCountdown, "second")
	if err := eng.SetBreakpoints([]Breakpoint{
		{File: entry.File, Line: second, LogMessage: "rcx={$rcx:d}"},
		{File: entry.File, Line: second, TraceID: 1, TraceExprs: "$rcx"},
	}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	traces := 0
	rrRunLog(t, ch, "", &traces, eng.Continue)
	if traces != 3 {
		t.Fatalf("%d trace rows forward, want 3", traces)
	}
	traces = 0
	typed := func() error { return eng.EvalConsole("reverse-continue") }
	snap, got := rrRunLog(t, ch, "rcx=", &traces, typed)
	if want := []string{"rcx=1", "rcx=2", "rcx=3"}; !slices.Equal(got, want) || traces != 0 {
		t.Fatalf("backward = %v with %d trace rows, want %v and none", got, traces, want)
	}
	wantRRStart(t, snap, entry)
	if err := typed(); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("typed at the start = %v, want ErrNoHistory", err)
	}
}
