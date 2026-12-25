package toolchain

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseDiagnostic(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		line string
		ok   bool
		want Diagnostic
	}{
		{
			name: "gas error",
			line: "bad.s:5: Error: no such instruction: `foo rax'",
			ok:   true,
			want: Diagnostic{File: "bad.s", Line: 5, Col: 0, Severity: SeverityError, Message: "no such instruction: `foo rax'"},
		},
		{
			name: "gas warning",
			line: "bad.s:6: Warning: missing operand; zero assumed",
			ok:   true,
			want: Diagnostic{File: "bad.s", Line: 6, Col: 0, Severity: SeverityWarning, Message: "missing operand; zero assumed"},
		},
		{
			name: "gas fatal error",
			line: "x.s:2: Fatal error: can't open y.s for reading",
			ok:   true,
			want: Diagnostic{File: "x.s", Line: 2, Col: 0, Severity: SeverityError, Message: "can't open y.s for reading"},
		},
		{
			name: "nasm error",
			line: "bad.asm:5: error: instruction expected, found `foo rax'",
			ok:   true,
			want: Diagnostic{File: "bad.asm", Line: 5, Col: 0, Severity: SeverityError, Message: "instruction expected, found `foo rax'"},
		},
		{
			name: "nasm warning",
			line: "mac.asm:7: warning: label `bogus' alone on a line without a colon might be in error [-w+label-orphan]",
			ok:   true,
			want: Diagnostic{File: "mac.asm", Line: 7, Col: 0, Severity: SeverityWarning, Message: "label `bogus' alone on a line without a colon might be in error [-w+label-orphan]"},
		},
		{
			name: "assembler with column",
			line: "a.asm:3:9: error: x",
			ok:   true,
			want: Diagnostic{File: "a.asm", Line: 3, Col: 9, Severity: SeverityError, Message: "x"},
		},
		{
			name: "clang error",
			line: "b.s:2:11: error: unknown token in expression",
			ok:   true,
			want: Diagnostic{File: "b.s", Line: 2, Col: 11, Severity: SeverityError, Message: "unknown token in expression"},
		},
		{
			name: "clang warning",
			line: "b.s:2:1: warning: w",
			ok:   true,
			want: Diagnostic{File: "b.s", Line: 2, Col: 1, Severity: SeverityWarning, Message: "w"},
		},
		{
			name: "clang source excerpt",
			line: "mov eax, [",
			ok:   false,
		},
		{
			name: "clang caret",
			line: "          ^",
			ok:   false,
		},
		{
			name: "ld undefined reference",
			line: "/w/link.s:3:(.text+0x1): undefined reference to `nothere'",
			ok:   true,
			want: Diagnostic{File: "/w/link.s", Line: 3, Col: 0, Severity: SeverityError, Message: "undefined reference to `nothere'"},
		},
		{
			name: "ld warning",
			line: "/w/l.s:4:(.text+0x9): warning: w",
			ok:   true,
			want: Diagnostic{File: "/w/l.s", Line: 4, Col: 0, Severity: SeverityWarning, Message: "w"},
		},
		{
			name: "gas header",
			line: "bad.s: Assembler messages:",
			ok:   false,
		},
		{
			name: "ld function header",
			line: "/usr/bin/ld: link.o: in function `_start':",
			ok:   false,
		},
		{
			name: "nasm macro context",
			line: "mac.asm:2: ... from macro `m' defined here",
			ok:   false,
		},
		{
			name: "nasm missing input",
			line: "nasm: fatal: unable to open input file `nofile.asm' No such file or directory",
			ok:   false,
		},
		{
			name: "collect2 summary",
			line: "collect2: error: ld returned 1 exit status",
			ok:   false,
		},
		{
			name: "zero line rejected",
			line: "f.s:0: Error: x",
			ok:   false,
		},
		{
			name: "trailing cr stripped",
			line: "bad.s:5: Error: boom\r",
			ok:   true,
			want: Diagnostic{File: "bad.s", Line: 5, Col: 0, Severity: SeverityError, Message: "boom"},
		},
		{
			name: "zero col rejected",
			line: "a.asm:3:0: error: x",
			ok:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ParseDiagnostic(tc.line)
			require.Equal(t, tc.ok, ok, "ParseDiagnostic(%q) ok = %v, want %v (got %+v)", tc.line, ok, tc.ok, got)
			require.False(t, ok && got != tc.want, "ParseDiagnostic(%q) = %+v, want %+v", tc.line, got, tc.want)
		})
	}
}
