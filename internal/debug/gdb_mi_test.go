package debug

import (
	"errors"
	"slices"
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

	if _, err := eng.StepInstruction(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive on StepInstruction, got %v", err)
	}
	if _, err := eng.NextInstruction(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive on NextInstruction, got %v", err)
	}
	if _, err := eng.Continue(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive on Continue, got %v", err)
	}
	if _, err := eng.ReadMemory(0x1000, 16); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive on ReadMemory, got %v", err)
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
			want: `-exec-arguments ""`,
		},
		{
			name: "spaces preserved",
			args: []string{"hello world", "two"},
			want: `-exec-arguments "hello world" "two"`,
		},
		{
			name: "quotes and backslashes escaped",
			args: []string{`a"b\c`},
			want: `-exec-arguments "a\"b\\c"`,
		},
		{
			name: "literal tab preserved",
			args: []string{"col1\tcol2"},
			want: "-exec-arguments \"col1\tcol2\"",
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
			got, err := formatExecArguments(tc.args)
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

func TestGDBStartRejectsControlCharsInWorkDir(t *testing.T) {
	eng := NewGDBEngine()
	for _, wd := range []string{"/tmp/a\nb", "/tmp/a\rb", "/tmp/a\x00b"} {
		if _, err := eng.Start(t.Context(), LaunchSpec{
			BinaryPath: "/nonexistent/bin",
			WorkDir:    wd,
		}); err == nil {
			t.Fatalf("expected error for WorkDir %q", wd)
		}
	}
}
