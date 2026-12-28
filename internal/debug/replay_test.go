package debug

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRRReplayArgs(t *testing.T) {
	got, want := rrReplayArgs("/t/tr", "/dev/pts/3"), []string{"replay", "-s", "0", "--tty", "/dev/pts/3", "/t/tr"}
	assert.True(t, slices.Equal(got, want), "with tty = %q, want %q", got, want)
	got, want = rrReplayArgs("/t/tr", ""), []string{"replay", "-s", "0", "/t/tr"}
	assert.True(t, slices.Equal(got, want), "without tty = %q, want %q", got, want)
}

func TestParseRRDebugAddr(t *testing.T) {
	addr, ok := parseRRDebugAddr(`  'gdb' '-l' '10000' '-ex' 'set sysroot /' '-ex' 'target extended-remote 127.0.0.1:4316' '/t/traces/m-0/mmap_clone_4_m'`)
	assert.Equal(t, "127.0.0.1:4316", addr, "launch line = %q, %v", addr, ok)
	assert.True(t, ok, "launch line = %q, %v", addr, ok)
	for _, line := range []string{"Launch debugger with", "On Zen CPUs, rr will not work reliably unless you disable the hardware SpecLockMap optimization.", ""} {
		addr, ok := parseRRDebugAddr(line)
		assert.False(t, ok, "parseRRDebugAddr(%q) = %q, true", line, addr)
	}
}

func TestReplayStopReason(t *testing.T) {
	for _, tc := range []struct{ line, reason, signal string }{
		{`*stopped,frame={addr="0x0000000000401012",func="_start",args=[]},thread-id="1",stopped-threads="all"`, "entry", ""},
		{`*stopped,reason="signal-received",signal-name="SIGKILL",signal-meaning="Killed",frame={addr="0x0000000000401074",func="??",args=[]}`, "replay-end", ""},
		{`*stopped,reason="signal-received",signal-name="0",signal-meaning="Signal 0",frame={addr="0x0000000000401074"}`, "signal-received", ""},
		{`*stopped,reason="breakpoint-hit",disp="keep",bkptno="1",frame={addr="0x0000000000401000"}`, "breakpoint-hit", ""},
		{`*stopped,reason="signal-received",signal-name="SIGSEGV",signal-meaning="Segmentation fault",frame={addr="0x0000000000401000"}`, "signal-received", "SIGSEGV"},
	} {
		reason, signal := replayStopReason(tc.line)
		assert.Equal(t, tc.reason, reason, "replayStopReason(%q)", tc.line)
		assert.Equal(t, tc.signal, signal, "replayStopReason(%q)", tc.line)
	}
}

func TestParseInfoProcMappings(t *testing.T) {
	text := "process 3596\n" +
		"Mapped address spaces:\n\n" +
		"          Start Addr           End Addr       Size     Offset  Perms  objfile\n" +
		"  0x0000000000401000 0x0000000000402000 0x1000             0x1000             r-xp  /t/p \n" +
		"  0x0000000068000000 0x0000000068200000 0x200000           0x0                rwxp   \n" +
		"  0x0000000070000000 0x0000000070001000 0x1000             0x0                r-xp  /usr/lib/rr/librrpage.so \n" +
		"  0x00007ffd5c3f9000 0x00007ffd5c41a000 0x21000            0x0                rw-p  [stack] \n" +
		"  0xffffffffff600000 0xffffffffff601000 0x1000             0x0                --xp  [vsyscall] \n"
	got := parseInfoProcMappings(text)
	require.Len(t, got, 5, "got %d maps, want 5: %+v", len(got), got)
	assert.Equal(t, (ProcMap{Start: 0x401000, End: 0x402000, Perms: "r-xp", Path: "/t/p"}), got[0], "code row")
	assert.Equal(t, "rwxp", got[1].Perms, "file-less row")
	assert.Empty(t, got[1].Path, "file-less row")
	if assert.Equal(t, "[stack]", got[3].Path, "stack/vsyscall rows") {
		assert.Equal(t, uint64(0xffffffffff600000), got[4].Start, "stack/vsyscall rows")
	}
}

func TestReadReplayLogDropsOnlyTheLaunchIntroduction(t *testing.T) {
	const zen = "On Zen CPUs, rr will not work reliably unless you disable the hardware SpecLockMap optimization.\n"
	s := &gdbSession{events: make(chan Event, 8), dead: make(chan struct{})}
	ready := make(chan string, 1)
	s.readReplayLog(strings.NewReader(zen+"Launch debugger with\n"+
		"  'gdb' '-ex' 'target extended-remote 127.0.0.1:4316' '/t/m'\n"+"rr: later\n"), ready, nil)
	close(s.events)
	var out strings.Builder
	for ev := range s.events {
		out.WriteString(ev.Text)
	}
	got, want := out.String(), zen+"rr: later\n"
	assert.Equal(t, want, got)
	assert.Equal(t, "127.0.0.1:4316", <-ready)
}

func TestParseRRPosition(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		want        replayPos
		hexName     bool
	}{
		{"rr 5.8 and later", "Completed event: 15\nCurrent tick: 1500000000\n", replayPos{15, 1500000000}, false},
		{"rr 5.7 counts the event ahead", "Current event: 15\nCurrent tick: 0\n", replayPos{14, 0}, false},
		{"rr 5.7 without the name in hex", "Command '' not found.\nCommand '' not found.\n", replayPos{}, true},
		{"unknown wording", "Event 15, tick 3\n", replayPos{}, false},
		{"no event yet", "Current event: 0\nCurrent tick: 0\n", replayPos{}, false},
	} {
		pos, hexName := parseRRPosition(tc.reply)
		assert.Equal(t, tc.want, pos, tc.name)
		assert.Equal(t, tc.hexName, hexName, tc.name)
	}
}

func TestParseRRExit(t *testing.T) {
	const end = "{\n  real_time:45474.506329 global_time:16, event:`%s' (state:X) tid:2960676, ticks:3\n}\n"
	exit := strings.Replace(end, "%s", "EXIT", 1)
	assert.Equal(t, replayPos{15, 3}, parseRRExit(exit))
	assert.Zero(t, parseRRExit(strings.Replace(end, "%s", "SYSCALL: exit", 1)), "a recording that was cut off")
}

// The hex packet ends a replay with rr 5.8 and later.
func TestReplayPositionSendsHexOnlyWhenAsked(t *testing.T) {
	received := func(text string) string { return fmt.Sprintf(`~"received: \"%x\"\n"`, text) }
	for _, tc := range []struct {
		name    string
		replies []string
		want    replayPos
	}{
		{"unknown wording", []string{"Event 15\n", "Tick 3\n"}, replayPos{}},
		{"rr 5.7", []string{"Command '' not found.\n", "Command '' not found.\n", "Current event: 15\n", "Current tick: 3\n"}, replayPos{14, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, srv := newTestSession(t)
			got := make(chan replayPos, 1)
			go func() { got <- s.replayPosition(t.Context()) }()
			for i, reply := range tc.replies {
				cmd := srv.readCmd(t)
				assert.Equal(t, i >= 2, !strings.Contains(cmd, ":-1"), cmd)
				srv.send(t, received(reply), fmt.Sprintf("%d^done", i+1))
			}
			assert.Equal(t, tc.want, <-got)
		})
	}
}

func TestUnknownPositionIsNotTheRecordingStart(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start replayPos
		reply string
		want  bool
	}{
		{"known", replayPos{15, 0}, "Completed event: 15\nCurrent tick: 0\n", true},
		{"unknown now", replayPos{15, 0}, "?", false},
		{"unknown at the start", replayPos{}, "Completed event: 15\nCurrent tick: 0\n", false},
		{"never known", replayPos{}, "?", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, srv := newTestSession(t)
			s.startPos = tc.start
			got := make(chan bool, 1)
			go func() { got <- s.atRecordingStart(t.Context(), &Snapshot{}) }()
			for i := range 2 {
				srv.readCmd(t)
				srv.send(t, fmt.Sprintf(`~"received: \"%x\"\n"`, tc.reply), fmt.Sprintf("%d^done", i+1))
			}
			assert.Equal(t, tc.want, <-got)
		})
	}
}

// Text of the command that GDB is still running is not the captured command's.
func TestCaptureConsoleLeavesOtherOutputAlone(t *testing.T) {
	s, srv := newTestSession(t)
	typed := make(chan error, 1)
	go func() { _, err := s.conn.command(t.Context(), "-typed"); typed <- err }()
	srv.readCmd(t)
	captured := make(chan string, 1)
	go func() {
		text, err := s.captureConsole(t.Context(), "info proc mappings")
		assert.NoError(t, err)
		captured <- text
	}()
	time.Sleep(50 * time.Millisecond) // until it waits for its turn
	srv.send(t, `~"typed\n"`, "1^done")
	require.NoError(t, <-typed)
	srv.readCmd(t)
	srv.send(t, `~"maps\n"`, "2^done")
	assert.Equal(t, "maps\n", <-captured)
	assert.True(t, s.conn.hasPending(func(rec miRecord) bool { return rec.Text == "typed\n" }), "typed output is lost")
}

// newTestSession returns a session whose GDB is the test.
func newTestSession(t *testing.T) (*gdbSession, *miServer) {
	t.Helper()
	conn, srv := newTestMIConn(t)
	s := &gdbSession{conn: conn}
	conn.setOnRecord(s.handleRecord)
	return s, srv
}

func TestReplayRefusal(t *testing.T) {
	regs := []string{"rax", "rsp", "eax", "al", "rip", "xmm0", "fs_base", ""}
	const readOnly, siginfo, end, reverse, ok = "read-only", "$_siginfo", "end", "reverse", ""
	for _, tc := range []struct {
		cmd   string
		atEnd bool
		want  string
	}{
		{cmd: "set var $rax = 1", want: readOnly},
		{cmd: "set variable counter=1", want: readOnly},
		{cmd: "set var counter", want: ok},
		{cmd: "set $rax=1", want: readOnly},
		{cmd: "set $pc = 0x401000", want: readOnly},
		{cmd: "set $xmm0.v4_int32[0] = 1", want: readOnly},
		{cmd: "set *(int*)0x402000 = 1", want: readOnly},
		{cmd: "set {int}0x402000 = 1", want: readOnly},
		{cmd: "set (long)counter = 1", want: readOnly},
		{cmd: "set counter = 1", want: readOnly},
		{cmd: "set counter += 1", want: readOnly},
		{cmd: "set buf[0] = 1", want: readOnly},
		{cmd: "set counter++", want: readOnly},
		{cmd: "print $rax=1", want: readOnly},
		{cmd: "p$rax=1", want: readOnly},
		{cmd: "p/x $eax |= 1", want: readOnly},
		{cmd: "print $al <<= 2", want: readOnly},
		{cmd: "print $al >>= 2", want: readOnly},
		{cmd: "inspect counter = 2", want: readOnly},
		{cmd: "call counter = 2", want: readOnly},
		{cmd: "output $rax++", want: readOnly},
		{cmd: "output --$rax", want: readOnly},
		{cmd: "x/4xg $rsp = 1", want: readOnly},
		{cmd: "display $rax = 1", want: readOnly},
		{cmd: `printf "%d", $rax = 1`, want: readOnly},
		{cmd: "print *$p = 1", want: readOnly},
		{cmd: "print $p->x = 1", want: readOnly},
		{cmd: "print $x = $rax = 1", want: readOnly},

		{cmd: "p/x$rax=1", want: readOnly},
		{cmd: "x/4xg$rsp=1", want: readOnly},
		{cmd: "jump 7", want: readOnly},
		{cmd: "j *0x401000", want: readOnly},
		{cmd: "return", want: readOnly},
		{cmd: "ret 5", want: readOnly},
		{cmd: "conti", atEnd: true, want: end},
		{cmd: "ju 7", atEnd: true, want: end},

		{cmd: "print $rax == 1", want: ok},
		{cmd: "p $rax <= 1", want: ok},
		{cmd: "p $rax >= 1", want: ok},
		{cmd: "p $rax != 1", want: ok},
		{cmd: "p $rax << 1 >> 2", want: ok},
		{cmd: "print 'a' == '='", want: ok},
		{cmd: `printf "rax=%d\n", $rax`, want: ok},
		{cmd: "print -pretty -- $rax", want: ok},
		{cmd: "print - -1", want: ok},
		{cmd: "set $start = $rax", want: ok},
		{cmd: "set var $i = 0", want: ok},
		{cmd: "print $i++", want: ok},
		{cmd: "print $total += $rax", want: ok},
		{cmd: "set print pretty on", want: ok},
		{cmd: "set disassembly-flavor intel", want: ok},
		{cmd: "set args --level=2 ./in", want: ok},
		{cmd: "set environment A=b", want: ok},
		{cmd: "set listsize 20", want: ok},
		{cmd: "shell A=1 env", want: ok},
		{cmd: "echo a=1", want: ok},
		{cmd: "break *0x401000 if $rax = 1", want: ok},

		{cmd: "print $_siginfo", want: siginfo},
		{cmd: "p $_siginfo.si_signo", want: siginfo},
		{cmd: "ptype $_siginfo", want: siginfo},
		{cmd: "display $_siginfo", want: siginfo},

		{cmd: "thread apply all set $rax = 1", want: readOnly},
		{cmd: "t a 1 1.2 -q print $rax=1", want: readOnly},
		{cmd: "taas p $rax++", want: readOnly},
		{cmd: "frame apply level 0 -q p counter=1", want: readOnly},
		{cmd: "with print pretty on -- p $rax = 1", want: readOnly},
		{cmd: "thread apply all print $rax", want: ok},
		{cmd: "thread apply all -ascending bt", want: ok},
		{cmd: "with print pretty on -- p $rax", want: ok},
		{cmd: "thread apply all continue", atEnd: true, want: end},
		{cmd: "with width 0 -- stepi 5", atEnd: true, want: end},
		{cmd: "with width 0 -- stepi 5", want: ok},
		{cmd: "with width 0 -- rc", atEnd: true, want: ok},

		{cmd: "set exec-direction reverse", want: reverse},
		{cmd: "set  exec-dir rev", want: reverse},
		{cmd: "with exec-direction reverse -- stepi", want: reverse},
		{cmd: "set exec-direction forward", want: ok},
		{cmd: "show exec-direction", want: ok},

		{cmd: "stepi", want: ok},
		{cmd: "continue", want: ok},
		{cmd: "stepi", atEnd: true, want: end},
		{cmd: "si 3", atEnd: true, want: end},
		{cmd: "ni", atEnd: true, want: end},
		{cmd: "nexti", atEnd: true, want: end},
		{cmd: "step", atEnd: true, want: end},
		{cmd: "s", atEnd: true, want: end},
		{cmd: "next 2", atEnd: true, want: end},
		{cmd: "c", atEnd: true, want: end},
		{cmd: "continue 4", atEnd: true, want: end},
		{cmd: "fg", atEnd: true, want: end},
		{cmd: "finish", atEnd: true, want: end},
		{cmd: "until 7", atEnd: true, want: end},
		{cmd: "advance 7", atEnd: true, want: end},
		{cmd: "jump 7", atEnd: true, want: end},
		{cmd: "signal 0", atEnd: true, want: end},
		{cmd: "reverse-stepi", atEnd: true, want: ok},
		{cmd: "rc", atEnd: true, want: ok},
		{cmd: "info registers", atEnd: true, want: ok},
		{cmd: "set listsize 20", atEnd: true, want: ok},
	} {
		err := replayRefusal(tc.cmd, tc.atEnd, func(name string) bool { return slices.Contains(regs, name) })
		switch tc.want {
		case readOnly:
			assert.ErrorIs(t, err, ErrReplayReadOnly, "%q", tc.cmd)
		case end:
			assert.ErrorIs(t, err, ErrReplayEnd, "%q", tc.cmd)
		case reverse:
			assert.ErrorIs(t, err, errReplayReverse, "%q", tc.cmd)
		case siginfo:
			assert.ErrorIs(t, err, errReplaySiginfo, "%q", tc.cmd)
		default:
			assert.NoError(t, err, "%q", tc.cmd)
		}
	}
}

func TestEvalConsoleAppliesReplayRefusals(t *testing.T) {
	s := &gdbSession{replay: true, atHistoryEnd: true, regNames: []string{"rax"}, dead: make(chan struct{})}
	e := &GDBEngine{sess: s}
	require.ErrorIs(t, e.EvalConsole("set $rax = 1"), ErrReplayReadOnly)
	require.ErrorIs(t, e.EvalConsole("print $_siginfo"), errReplaySiginfo)
	require.ErrorIs(t, e.EvalConsole("stepi"), ErrReplayEnd)
}

func TestEvalConsoleRefusesToRunThroughApply(t *testing.T) {
	for _, replay := range []bool{false, true} {
		e := &GDBEngine{sess: &gdbSession{replay: replay}}
		for _, cmd := range []string{"thread apply all rc", "thread apply 1-2 -- stepi", "with width 0 -- faas continue", "frame apply 1 stepi &"} {
			assert.ErrorIs(t, e.EvalConsole(cmd), errApplyRuns, "%q", cmd)
		}
	}
}

func TestReplayFaultAddressWithoutALiveStop(t *testing.T) {
	maps := []ProcMap{{Start: 0x401000, End: 0x402000, Perms: "r-xp"}}
	stop := func(rip uint64, code ...byte) *Snapshot {
		return &Snapshot{Signal: "SIGSEGV", RIP: rip, VMMap: maps, Disasm: []DisasmLine{{Address: rip, Bytes: code}}}
	}
	// Whether $rip can hold such an address depends on the CPU.
	code, addr, ok := faultAddress(stop(1<<63), nil)
	assert.True(t, ok)
	assert.Equal(t, siKernel, code)
	assert.Zero(t, addr, "a non-canonical address has no si_addr")
	// mov al, [0x10], and vmovups xmm0, [0x10], which x86asm is not trusted with.
	_, addr, ok = faultAddress(stop(0x401000, 0x8a, 0x04, 0x25, 0x10, 0, 0, 0), nil)
	assert.True(t, ok)
	assert.Equal(t, uint64(0x10), addr)
	_, _, ok = faultAddress(stop(0x401000, 0xc5, 0xf8, 0x10, 0x04, 0x25, 0x10, 0, 0, 0), nil)
	assert.False(t, ok, "VEX")
	// mov eax, fs:[0x10], from a GDB that does not list fs_base.
	_, _, ok = faultAddress(stop(0x401000, 0x64, 0x8b, 0x04, 0x25, 0x10, 0, 0, 0), nil)
	assert.False(t, ok, "fs without its base")
}
