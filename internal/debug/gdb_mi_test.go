package debug

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseQuotedList(t *testing.T) {
	line := `^done,register-names=["rax","rbx","","rcx","rip"]`
	got := parseQuotedList(line)
	want := []string{"rax", "rbx", "", "rcx", "rip"}
	require.True(t, slices.Equal(got, want), "parseQuotedList: got %#v, want %#v", got, want)
}

// The read at every stop must name its registers, and leave out the vector ones
// that GDB is slow to format.
func TestScalarRegsCommand(t *testing.T) {
	names := []string{"rax", "", "ymm0", "eflags", "xmm0", "zmm0", "mxcsr", "ymm0h", "k0"}
	want := "-data-list-register-values --skip-unavailable x 0 3 6"
	assert.Equal(t, want, scalarRegsCommand(names), "scalarRegsCommand")
}

func TestParseRegisterValues(t *testing.T) {
	names := []string{"rax", "rbx", "", "rcx", "eflags"}
	line := `^done,register-values=[{number="0",value="0x0"},{number="1",value="0x1234abcd"},{number="2",value="0xff"},{number="3",value="0x5"},{number="4",value="0x246"},{number="99",value="0x1"}]`
	got := parseRegisterValues(line, names)

	require.Zero(t, got["rax"], "expected rax=0")
	require.Equal(t, uint64(0x1234abcd), got["rbx"], "expected rbx=0x1234abcd")
	require.Equal(t, uint64(5), got["rcx"], "expected rcx=5")
	require.Equal(t, uint64(0x246), got["eflags"], "expected eflags=0x246")
	_, exists := got[""]
	require.False(t, exists, "empty register name should be skipped")
}

func TestExtractField(t *testing.T) {
	tests := []struct {
		name string
		line string
		key  string
		want string
	}{
		{
			name: "stopped reason and line",
			line: `*stopped,reason="breakpoint-hit",frame={addr="0x401000",file="main.s",fullname="/tmp/main.s",line="13"}`,
			key:  "reason",
			want: "breakpoint-hit",
		},
		{
			name: "avoids suffix collision on key name",
			line: `*stopped,frame={fullname="/tmp/main.s",name="_start",line="13"}`,
			key:  "name",
			want: "_start",
		},
		{
			name: "unescapes quotes and newlines",
			line: `^error,msg="bad \"symbol\"\nline 2"`,
			key:  "msg",
			want: "bad \"symbol\"\nline 2",
		},
		{
			name: "missing key",
			line: `^done,value="42"`,
			key:  "exit-code",
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, extractField(tc.line, tc.key), "extractField(%q)", tc.key)
		})
	}
}

func TestGDBEngineInactiveAndReadMemoryBounds(t *testing.T) {
	eng := NewGDBEngine()
	// Stop on an idle engine must be a safe no-op.
	eng.Stop()

	require.ErrorIs(t, eng.StepInstruction(), ErrNotActive, "expected ErrNotActive on StepInstruction")
	require.ErrorIs(t, eng.NextInstruction(), ErrNotActive, "expected ErrNotActive on NextInstruction")
	require.ErrorIs(t, eng.Continue(), ErrNotActive, "expected ErrNotActive on Continue")
	_, err := eng.ReadMemory(0x1000, 16)
	require.ErrorIs(t, err, ErrNotActive, "expected ErrNotActive on ReadMemory")
	require.ErrorIs(t, eng.Interrupt(), ErrNotActive, "expected ErrNotActive on Interrupt")
}

func TestMIQuote(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty",
			in:   "",
			want: `""`,
		},
		{
			name: "plain",
			in:   "hello",
			want: `"hello"`,
		},
		{
			name: "spaces",
			in:   "hello world",
			want: `"hello world"`,
		},
		{
			name: "quotes and backslashes",
			in:   `a"b\c`,
			want: `"a\"b\\c"`,
		},
		{
			name: "control escapes",
			in:   "line1\nline2\r\tend",
			want: `"line1\nline2\r\tend"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, miQuote(tc.in), "miQuote(%q)", tc.in)
		})
	}
}

func TestGDBStartRejectsControlCharsInWorkDir(t *testing.T) {
	eng := NewGDBEngine()
	bin := filepath.Join(t.TempDir(), "bin")
	require.NoError(t, os.WriteFile(bin, nil, 0o700))
	for _, wd := range []string{"/tmp/a\nb", "/tmp/a\rb", "/tmp/a\x00b"} {
		_, err := eng.Start(t.Context(), LaunchSpec{
			BinaryPath: bin,
			WorkDir:    wd,
		})
		require.Error(t, err, "WorkDir %q", wd)
		require.Contains(t, err.Error(), "working directory contains", "WorkDir %q", wd)
	}
}

func TestStartupCommands(t *testing.T) {
	got := startupCommands(LaunchSpec{BinaryPath: "/b", TTY: "/dev/pts/7", Syntax: "intel"})
	want := []string{
		"-gdb-set mi-async on",
		"-gdb-set style enabled off",
		"-gdb-set debuginfod enabled off",
		"-gdb-set print repeats 0",
		"-gdb-set print raw-values on",
		"-gdb-set confirm off",
		"-gdb-set pagination off",
		"-gdb-set disassembly-flavor intel",
		`-inferior-tty-set "/dev/pts/7"`,
	}
	require.True(t, slices.Equal(got, want), "got %q\nwant %q", got, want)
	defaults := startupCommands(LaunchSpec{BinaryPath: "/b"})
	require.NotContains(t, defaults, `-inferior-tty-set ""`, "defaults wrong")
	require.Contains(t, defaults, "-gdb-set disassembly-flavor att", "defaults wrong")
}

func TestPinShell(t *testing.T) {
	tests := []struct {
		name        string
		environ     []string
		wantEnv     []string
		wantRestore string
	}{
		{
			name:        "unset",
			environ:     []string{"A=1"},
			wantEnv:     []string{"A=1", "SHELL=/tmp/launch/launcher"},
			wantRestore: `-interpreter-exec console "unset environment SHELL"`,
		},
		{
			name:        "replaced and restored",
			environ:     []string{"SHELL=/usr/bin/fish", "A=1"},
			wantEnv:     []string{"A=1", "SHELL=/tmp/launch/launcher"},
			wantRestore: `-interpreter-exec console "set environment SHELL=/usr/bin/fish"`,
		},
		{
			name:        "every duplicate dropped, last one restored",
			environ:     []string{"SHELL=/a", "SHELL=/b c"},
			wantEnv:     []string{"SHELL=/tmp/launch/launcher"},
			wantRestore: `-interpreter-exec console "set environment SHELL=/b c"`,
		},
		{
			name:        "value with quote and backslash is escaped",
			environ:     []string{`SHELL=/x"y\z`},
			wantEnv:     []string{"SHELL=/tmp/launch/launcher"},
			wantRestore: `-interpreter-exec console "set environment SHELL=/x\"y\\z"`,
		},
		{
			name:    "value with a newline cannot be restored",
			environ: []string{"SHELL=/a\nb"},
			wantEnv: []string{"SHELL=/tmp/launch/launcher"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env, restore := pinShell(tc.environ, "/tmp/launch/launcher")
			require.True(t, slices.Equal(env, tc.wantEnv), "pinShell(%q) = %q, %q\nwant %q, %q", tc.environ, env, restore, tc.wantEnv, tc.wantRestore)
			require.Equal(t, tc.wantRestore, restore, "pinShell(%q) = %q, %q\nwant %q, %q", tc.environ, env, restore, tc.wantEnv, tc.wantRestore)
		})
	}
}

func TestEntryCommands(t *testing.T) {
	require.Equal(t, []string{`-interpreter-exec console "starti"`}, entryCommands(LaunchSpec{}))
	require.Equal(t, []string{"-break-insert -t main", "-exec-run"}, entryCommands(LaunchSpec{StopAtMain: true}))
}

func TestStopReasonEntryAndFile(t *testing.T) {
	line := `*stopped,reason="signal-received",signal-name="0",signal-meaning="Signal 0",frame={addr="0x401000",func="_start",file="loop.s",fullname="/w/loop.s",line="4"}`
	require.Equal(t, "entry", stopReason(line), "reason")
	require.Equal(t, "/w/loop.s", extractField(line, "fullname"), "fullname")
	require.Empty(t, stopReason(`*stopped,frame={addr="0x401007"}`), "missing reason must be empty")
}

func TestExitEvent(t *testing.T) {
	tests := []struct {
		line string
		want Event
		ok   bool
	}{
		{`*stopped,reason="exited",exit-code="017"`, Event{Kind: EventExited, ExitCode: 15}, true},
		{`*stopped,reason="exited-normally"`, Event{Kind: EventExited}, true},
		{`*stopped,reason="exited-signalled",signal-name="SIGSEGV",signal-meaning="Segmentation fault"`, Event{Kind: EventExited, ExitCode: -1, Text: "SIGSEGV"}, true},
		{`*stopped,reason="end-stepping-range",frame={line="4"}`, Event{}, false},
	}
	for _, tt := range tests {
		got, ok := exitEvent(tt.line)
		assert.Equal(t, tt.ok, ok, "exitEvent(%q)", tt.line)
		assert.Equal(t, tt.want.Kind, got.Kind, "exitEvent(%q)", tt.line)
		assert.Equal(t, tt.want.ExitCode, got.ExitCode, "exitEvent(%q)", tt.line)
		assert.Equal(t, tt.want.Text, got.Text, "exitEvent(%q)", tt.line)
	}
}

func TestBreakpointWarningLabelsEveryLine(t *testing.T) {
	err := errors.Join(errors.New("/a.s:1: No source file named /a.s."), errors.New("/b.s:2: No line 2 in file \"/b.s\"."))
	want := "breakpoint /a.s:1: No source file named /a.s.\nbreakpoint /b.s:2: No line 2 in file \"/b.s\".\n"
	require.Equal(t, want, breakpointWarning(err), "breakpointWarning()")
}
