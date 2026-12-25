package lang

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var softTabs4 = FormatOptions{TabWidth: 4, SoftTabs: true}

func TestFormatSourceWorkedExample(t *testing.T) {
	t.Parallel()
	in := "section .data\nmsg:   db \"a, b\",10 ; text\nsection .text\nglobal _start\n_start:\nmov rax,1        ; write\n  .loop: dec rcx\n\tjnz   .loop\n    ; done\n    syscall\n"
	want := "section .data\n" +
		"msg: db      \"a, b\", 10" + strings.Repeat(" ", 17) + "; text\n" +
		"section .text\n" +
		"global  _start\n" +
		"_start:\n" +
		"mov     rax, 1" + strings.Repeat(" ", 26) + "; write\n" +
		".loop: dec     rcx\n" +
		"    jnz     .loop\n" +
		"    ; done\n" +
		"    syscall\n"
	if got := FormatSource(in, softTabs4); got != want {
		t.Fatalf("FormatSource =\n%q\nwant\n%q", got, want)
	}
}

func fixturePairs(t *testing.T) [][2]string {
	t.Helper()
	ins, err := filepath.Glob("testdata/format/*.in.*")
	if err != nil || len(ins) == 0 {
		t.Fatalf("no format fixtures: %v", err)
	}
	var pairs [][2]string
	for _, in := range ins {
		pairs = append(pairs, [2]string{in, strings.Replace(in, ".in.", ".golden.", 1)})
	}
	return pairs
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFormatSourceGolden(t *testing.T) {
	t.Parallel()
	for _, p := range fixturePairs(t) {
		t.Run(filepath.Base(p[0]), func(t *testing.T) {
			t.Parallel()
			opts := softTabs4
			opts.DocID = p[0]
			if got, want := FormatSource(readFile(t, p[0]), opts), readFile(t, p[1]); got != want {
				t.Fatalf("formatted %s differs from %s:\n%s\nwant:\n%s", p[0], p[1], got, want)
			}
		})
	}
}

func TestFormatSourceIdempotent(t *testing.T) {
	t.Parallel()
	for _, p := range fixturePairs(t) {
		for _, opts := range []FormatOptions{softTabs4, {TabWidth: 8}, {TabWidth: 0, SoftTabs: true}} {
			opts.DocID = p[0]
			once := FormatSource(readFile(t, p[0]), opts)
			if twice := FormatSource(once, opts); twice != once {
				t.Errorf("%s with %+v is not idempotent:\n%q\nthen\n%q", p[0], opts, once, twice)
			}
		}
	}
}

func TestFormatSourceHardTabs(t *testing.T) {
	t.Parallel()
	got := FormatSource("_start:\n    mov rax,1\nx: ret\n", FormatOptions{TabWidth: 4})
	if want := "_start:\n\tmov     rax, 1\nx:\tret\n"; got != want {
		t.Fatalf("FormatSource = %q, want %q", got, want)
	}
}

func TestFormatSourceKeepsStringsAndTokens(t *testing.T) {
	t.Parallel()
	got := FormatSource("  db \"a,b;c\",'x'\n", softTabs4)
	if want := "    db      \"a,b;c\", 'x'\n"; got != want {
		t.Fatalf("FormatSource = %q, want %q", got, want)
	}
	for _, p := range fixturePairs(t) {
		in := readFile(t, p[0])
		strip := func(s string) string { return strings.Join(strings.Fields(strings.ReplaceAll(s, ", ", ",")), "") }
		if a, b := strip(in), strip(FormatSource(in, softTabs4)); a != b {
			t.Errorf("%s: formatting changed non-whitespace text:\n%q\n%q", p[0], a, b)
		}
	}
}

func TestFormatSourceEmptyAndNoTrailingNewline(t *testing.T) {
	t.Parallel()
	if got := FormatSource("", softTabs4); got != "" {
		t.Errorf(`FormatSource("") = %q, want ""`, got)
	}
	if got := FormatSource("ret", softTabs4); got != "ret\n" {
		t.Errorf(`FormatSource("ret") = %q, want "ret\n"`, got)
	}
	if got := FormatSource("a:\r\n  ret  \r\n\r\n\r\n", softTabs4); got != "a:\r\n    ret\r\n" {
		t.Errorf("CRLF: got %q", got)
	}
}

// quotedSpans lists the string and character literals of src the way an
// assembler reads them: "...", '...' and `...`, where a backslash escapes the
// next character. It is deliberately independent of the formatter's scanner.
func quotedSpans(src string) []string {
	var spans []string
	var quote rune
	var cur []rune
	esc := false
	for _, r := range src {
		switch {
		case quote == 0 && (r == '"' || r == '\'' || r == '`'):
			quote, cur = r, []rune{r}
		case quote != 0:
			cur = append(cur, r)
			switch {
			case r == '\n':
				quote = 0
			case esc:
				esc = false
			case r == '\\':
				esc = true
			case r == quote:
				spans = append(spans, string(cur))
				quote = 0
			}
		}
	}
	return spans
}

func TestFormatSourceKeepsEveryQuotedSpanExactly(t *testing.T) {
	t.Parallel()
	cases := []string{
		"  db `a,b;c`,0 ; note\n",
		"  .ascii \"x\\\",y;z\" # note\n",
		"  mov al,'\\'' ; q\n",
		"msg:db \"a ,  b\" ,`c ,  d`,10\n",
	}
	for _, p := range fixturePairs(t) {
		cases = append(cases, readFile(t, p[0]))
	}
	for _, in := range cases {
		out := FormatSource(in, softTabs4)
		if a, b := quotedSpans(in), quotedSpans(out); !slices.Equal(a, b) {
			t.Errorf("quoted text changed:\nin  %q\nout %q\nspans %q\n   -> %q", in, out, a, b)
		}
	}
	got := FormatSource("  db `a,b;c`,0 ; note\n", softTabs4)
	if want := "    db      `a,b;c`, 0" + strings.Repeat(" ", 18) + "; note\n"; got != want {
		t.Errorf("backtick string: got %q, want %q", got, want)
	}
}

// TestFormatSourceUnclosedCharacter: the space in $' , is the character.
func TestFormatSourceUnclosedCharacter(t *testing.T) {
	t.Parallel()
	opts := FormatOptions{TabWidth: 4, SoftTabs: true, DocID: "main.s"}
	got := FormatSource("  movb $'a ,%al # a,b\n  movb $' ,%al # it's\n", opts)
	if want := "    movb    $'a, %al                    # a,b\n    movb    $' , %al                    # it's\n"; got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestFormatSourceNASMBackslashIsLiteral(t *testing.T) {
	t.Parallel()
	opts := FormatOptions{TabWidth: 4, SoftTabs: true, DocID: "main.asm"}
	got := FormatSource("msg db \"C:\\\", 0 ; path\n", opts)
	want := strings.ReplaceAll(FormatSource("msg db \"C:x\", 0 ; path\n", opts), "C:x", `C:\`)
	if got != want {
		t.Fatalf("got %q, want %q: NASM \"...\" strings take no escapes, so the comment must still be aligned", got, want)
	}
}

// TestFormatSourceKeepsText: text that is no plain statement must come out as
// it went in, apart from the space between its tokens.
func TestFormatSourceKeepsText(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, asm, in, want string }{
		{"two block comments", "gas", "\tmov $1, %eax /* a */ /* b */\n", "\tmov $1, %eax /* a */ /* b */\n"},
		{"CRLF after an unclosed character", "gas", "\t.byte '\r\n\tnop\r\n", "\t.byte   '\r\n\tnop\r\n"},
		{"CRLF after an unclosed escape", "gas", "\t.byte '\\\r\n\tnop\r\n", "\t.byte   '\\\r\n\tnop\r\n"},
		{"no-break space before the mnemonic", "nasm", "\u00a0mov eax, 1\n", "\u00a0mov    eax, 1\n"},
		{"no-break space before a word alone", "nasm", "\u00a0a\n", "\u00a0a\n"},
		{"form feed before the mnemonic", "nasm", "\t\fmov eax, 1\n", "\t\fmov    eax, 1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := FormatSource(tt.in, FormatOptions{Assembler: tt.asm}); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}
