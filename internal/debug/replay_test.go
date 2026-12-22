package debug

import (
	"slices"
	"strings"
	"testing"
)

func TestRRReplayArgs(t *testing.T) {
	if got, want := rrReplayArgs("/t/tr", "/dev/pts/3"), []string{"replay", "-s", "0", "--tty", "/dev/pts/3", "/t/tr"}; !slices.Equal(got, want) {
		t.Errorf("with tty = %q, want %q", got, want)
	}
	if got, want := rrReplayArgs("/t/tr", ""), []string{"replay", "-s", "0", "/t/tr"}; !slices.Equal(got, want) {
		t.Errorf("without tty = %q, want %q", got, want)
	}
}

func TestParseRRDebugAddr(t *testing.T) {
	addr, ok := parseRRDebugAddr(`  'gdb' '-l' '10000' '-ex' 'set sysroot /' '-ex' 'target extended-remote 127.0.0.1:4316' '/t/traces/m-0/mmap_clone_4_m'`)
	if addr != "127.0.0.1:4316" || !ok {
		t.Errorf("launch line = %q, %v", addr, ok)
	}
	for _, line := range []string{"Launch debugger with", "On Zen CPUs, rr will not work reliably unless you disable the hardware SpecLockMap optimization.", ""} {
		if addr, ok := parseRRDebugAddr(line); ok {
			t.Errorf("parseRRDebugAddr(%q) = %q, true", line, addr)
		}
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
		if reason, signal := replayStopReason(tc.line); reason != tc.reason || signal != tc.signal {
			t.Errorf("replayStopReason(%q) = %q, %q; want %q, %q", tc.line, reason, signal, tc.reason, tc.signal)
		}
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
	if len(got) != 5 {
		t.Fatalf("got %d maps, want 5: %+v", len(got), got)
	}
	if want := (ProcMap{Start: 0x401000, End: 0x402000, Perms: "r-xp", Path: "/t/p"}); got[0] != want {
		t.Errorf("code row = %+v, want %+v", got[0], want)
	}
	if got[1].Perms != "rwxp" || got[1].Path != "" {
		t.Errorf("file-less row = %+v", got[1])
	}
	if got[3].Path != "[stack]" || got[4].Start != 0xffffffffff600000 {
		t.Errorf("stack/vsyscall rows = %+v, %+v", got[3], got[4])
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
	if got, want := out.String(), zen+"rr: later\n"; got != want || <-ready != "127.0.0.1:4316" {
		t.Errorf("output = %q, want %q", got, want)
	}
}
