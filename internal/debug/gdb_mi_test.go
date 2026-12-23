package debug

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseQuotedList(t *testing.T) {
	line := `^done,register-names=["rax","rbx","","rcx","rip"]`
	got := parseQuotedList(line)
	want := []string{"rax", "rbx", "", "rcx", "rip"}
	if !slices.Equal(got, want) {
		t.Fatalf("parseQuotedList: got %#v, want %#v", got, want)
	}
}

func TestParseRegisterValues(t *testing.T) {
	names := []string{"rax", "rbx", "", "rcx", "eflags"}
	line := `^done,register-values=[{number="0",value="0x0"},{number="1",value="0x1234abcd"},{number="2",value="0xff"},{number="3",value="0x5"},{number="4",value="0x246"},{number="99",value="0x1"}]`
	got := parseRegisterValues(line, names)

	if got["rax"] != 0 {
		t.Fatalf("expected rax=0, got 0x%x", got["rax"])
	}
	if got["rbx"] != 0x1234abcd {
		t.Fatalf("expected rbx=0x1234abcd, got 0x%x", got["rbx"])
	}
	if got["rcx"] != 5 {
		t.Fatalf("expected rcx=5, got 0x%x", got["rcx"])
	}
	if got["eflags"] != 0x246 {
		t.Fatalf("expected eflags=0x246, got 0x%x", got["eflags"])
	}
	if _, exists := got[""]; exists {
		t.Fatalf("empty register name should be skipped")
	}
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
			if got := extractField(tc.line, tc.key); got != tc.want {
				t.Fatalf("extractField(%q): got %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}

func TestGDBEngineInactiveAndReadMemoryBounds(t *testing.T) {
	eng := NewGDBEngine()
	// Stop on an idle engine must be a safe no-op.
	eng.Stop()

	if err := eng.StepInstruction(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive on StepInstruction, got %v", err)
	}
	if err := eng.NextInstruction(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive on NextInstruction, got %v", err)
	}
	if err := eng.Continue(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive on Continue, got %v", err)
	}
	if _, err := eng.ReadMemory(0x1000, 16); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive on ReadMemory, got %v", err)
	}
	if err := eng.Interrupt(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive on Interrupt, got %v", err)
	}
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
			if got := miQuote(tc.in); got != tc.want {
				t.Fatalf("miQuote(%q): got %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFormatExecArguments(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    string
		wantErr bool
	}{
		{
			name: "empty arg",
			args: []string{""},
			want: `-exec-arguments ''`,
		},
		{
			name: "spaces preserved",
			args: []string{"hello world", "two"},
			want: `-exec-arguments 'hello world' 'two'`,
		},
		{
			name: "shell metacharacters stay literal",
			args: []string{`a"b\c$HOME*`},
			want: `-exec-arguments 'a"b\c$HOME*'`,
		},
		{
			name: "single quote closed and escaped",
			args: []string{"it's"},
			want: `-exec-arguments 'it'\''s'`,
		},
		{
			name: "literal tab preserved",
			args: []string{"col1\tcol2"},
			want: "-exec-arguments 'col1\tcol2'",
		},
		{
			name:    "rejects newline",
			args:    []string{"ok", "bad\nline"},
			wantErr: true,
		},
		{
			name:    "rejects carriage return",
			args:    []string{"bad\rline"},
			wantErr: true,
		},
		{
			name:    "rejects NUL byte",
			args:    []string{"bad\x00byte"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := formatExecArguments(tc.args, "")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("formatExecArguments(%#v): expected error, got %q", tc.args, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("formatExecArguments(%#v) unexpected error: %v", tc.args, err)
			}
			if got != tc.want {
				t.Fatalf("formatExecArguments(%#v): got %q, want %q", tc.args, got, tc.want)
			}
		})
	}
}

func TestFormatExecArgumentsStdin(t *testing.T) {
	got, err := formatExecArguments([]string{"a b"}, "/tmp/it's")
	if want := `-exec-arguments 'a b' <'/tmp/it'\''s'`; err != nil || got != want {
		t.Fatalf("got %q, %v, want %q", got, err, want)
	}
	if _, err := formatExecArguments(nil, "/tmp/a\nb"); err == nil {
		t.Fatal("newline in the stdin path accepted")
	}
}

func TestGDBStartRejectsControlCharsInWorkDir(t *testing.T) {
	eng := NewGDBEngine()
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.WriteFile(bin, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, wd := range []string{"/tmp/a\nb", "/tmp/a\rb", "/tmp/a\x00b"} {
		if _, err := eng.Start(t.Context(), LaunchSpec{
			BinaryPath: bin,
			WorkDir:    wd,
		}); err == nil || !strings.Contains(err.Error(), "working directory contains") {
			t.Fatalf("WorkDir %q: %v", wd, err)
		}
	}
}

func TestStartupCommands(t *testing.T) {
	got := startupCommands(LaunchSpec{BinaryPath: "/b", TTY: "/dev/pts/7", Syntax: "intel"})
	want := []string{
		"-gdb-set mi-async on",
		"-gdb-set style enabled off",
		"-gdb-set debuginfod enabled off",
		"-gdb-set print repeats 0",
		"-gdb-set confirm off",
		"-gdb-set pagination off",
		"-gdb-set disassembly-flavor intel",
		`-inferior-tty-set "/dev/pts/7"`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if got := startupCommands(LaunchSpec{BinaryPath: "/b"}); slices.Contains(got, `-inferior-tty-set ""`) || !slices.Contains(got, "-gdb-set disassembly-flavor att") {
		t.Fatalf("defaults wrong: %q", got)
	}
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
			wantEnv:     []string{"A=1", "SHELL=/bin/sh"},
			wantRestore: `-interpreter-exec console "unset environment SHELL"`,
		},
		{
			name:        "replaced and restored",
			environ:     []string{"SHELL=/usr/bin/fish", "A=1"},
			wantEnv:     []string{"A=1", "SHELL=/bin/sh"},
			wantRestore: `-interpreter-exec console "set environment SHELL=/usr/bin/fish"`,
		},
		{
			name:        "every duplicate dropped, last one restored",
			environ:     []string{"SHELL=/a", "SHELL=/b c"},
			wantEnv:     []string{"SHELL=/bin/sh"},
			wantRestore: `-interpreter-exec console "set environment SHELL=/b c"`,
		},
		{
			name:        "value with quote and backslash is escaped",
			environ:     []string{`SHELL=/x"y\z`},
			wantEnv:     []string{"SHELL=/bin/sh"},
			wantRestore: `-interpreter-exec console "set environment SHELL=/x\"y\\z"`,
		},
		{
			name:    "value with a newline cannot be restored",
			environ: []string{"SHELL=/a\nb"},
			wantEnv: []string{"SHELL=/bin/sh"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env, restore := pinShell(tc.environ)
			if !slices.Equal(env, tc.wantEnv) || restore != tc.wantRestore {
				t.Fatalf("pinShell(%q) = %q, %q\nwant %q, %q", tc.environ, env, restore, tc.wantEnv, tc.wantRestore)
			}
		})
	}
}

func TestEntryCommands(t *testing.T) {
	if got := entryCommands(LaunchSpec{}); !slices.Equal(got, []string{`-interpreter-exec console "starti"`}) {
		t.Fatal(got)
	}
	if got := entryCommands(LaunchSpec{StopAtMain: true}); !slices.Equal(got, []string{"-break-insert -t main", "-exec-run"}) {
		t.Fatal(got)
	}
}

func TestStopReasonEntryAndFile(t *testing.T) {
	line := `*stopped,reason="signal-received",signal-name="0",signal-meaning="Signal 0",frame={addr="0x401000",func="_start",file="loop.s",fullname="/w/loop.s",line="4"}`
	if r := stopReason(line); r != "entry" {
		t.Fatalf("reason %q", r)
	}
	if f := extractField(line, "fullname"); f != "/w/loop.s" {
		t.Fatalf("fullname %q", f)
	}
	if r := stopReason(`*stopped,frame={addr="0x401007"}`); r != "" {
		t.Fatalf("missing reason must be empty, got %q", r)
	}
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
		if got, ok := exitEvent(tt.line); ok != tt.ok || got.Kind != tt.want.Kind || got.ExitCode != tt.want.ExitCode || got.Text != tt.want.Text {
			t.Errorf("exitEvent(%q) = %+v, %v; want %+v, %v", tt.line, got, ok, tt.want, tt.ok)
		}
	}
}

func TestBreakpointWarningLabelsEveryLine(t *testing.T) {
	err := errors.Join(errors.New("/a.s:1: No source file named /a.s."), errors.New("/b.s:2: No line 2 in file \"/b.s\"."))
	want := "breakpoint /a.s:1: No source file named /a.s.\nbreakpoint /b.s:2: No line 2 in file \"/b.s\".\n"
	if got := breakpointWarning(err); got != want {
		t.Fatalf("breakpointWarning() = %q, want %q", got, want)
	}
}
