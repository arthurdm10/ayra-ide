package lang

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// joinedCases are sources with block comments, joined lines and text that
// formatting must not touch. want is the result with 4 soft tabs, where "" means
// that the source comes out as it went in.
var joinedCases = []struct{ name, asm, in, want string }{
	{
		"comment before code", "gas",
		"  /* a  ,b */   mov $1,%eax\n/* c */nop\n",
		"    /* a  ,b */   mov     $1, %eax\n/* c */nop\n",
	},
	{
		"comment before a label", "gas",
		"  /* a */ x: mov $1,%eax\n",
		"/* a */ x: mov     $1, %eax\n",
	},
	{
		"comment inside a statement", "gas",
		"  mov $1,/* b,c */%eax\n  mov /* d */ $2 , %ecx # e,f\n",
		"    mov     $1,/* b,c */%eax\n    mov /* d */ $2, %ecx" + strings.Repeat(" ", 16) + "# e,f\n",
	},
	{
		"comment spanning lines with code around", "gas",
		"  mov $1,%eax ;/* one  ,  \n     two ,  */   add $2,%eax # x\n  ret\n",
		"    mov     $1, %eax;/* one  ,  \n     two ,  */   add     $2, %eax" + strings.Repeat(" ", 7) + "# x\n    ret\n",
	},
	{
		"statement going on after a comment", "gas",
		"  .byte 1,2, /* a\n  b */ 3,4\n  mov %fs/*\n*/:0,%rax\n",
		"    .byte   1, 2, /* a\n  b */ 3, 4\n    mov     %fs/*\n*/:0, %rax\n",
	},
	{"label and colon around a comment", "gas", "la/* \n */: ret\n", ""},
	{"comment box stays in shape", "gas", "  /* one\n   * two ,x\n   */\n  nop\n", "  /* one\n   * two ,x\n   */\n    nop\n"},
	{"separators and comments", "gas", "  nop ;/* a */ nop ;  nop /* b\n*/ ; nop\n", "    nop;/* a */ nop; nop /* b\n*/ ; nop\n"},
	{"slash comment after a block comment", "gas", "  /* a */ / b ,c\n  nop\n", "    /* a */ / b ,c\n    nop\n"},
	{"character literal before a comment", "gas", "  .byte ' /* a */\n  movb $' ,%al\n", "    .byte   ' " + strings.Repeat(" ", 26) + "/* a */\n    movb    $' , %al\n"},
	{"comment marker in a string", "gas", "  .ascii \"/*  ,\" \n  .ascii \"*/  ,\"\n", "    .ascii  \"/*  ,\"\n    .ascii  \"*/  ,\"\n"},
	{"space character ending a first word", "gas", "x=' \n  y=' /* a */\n  .byte x,y\n", "x=' \n    y='                                 /* a */\n    .byte   x, y\n"},
	{"no newline after a string spanning lines", "gas", ".asciz \"x\n/**/y ,z\" ; ", ""},
	{"string open at the end", "gas", "  nop\r\n  .ascii \"a\n\n", "    nop\r\n  .ascii \"a\n\n"},
	{"GAS string spanning lines", "gas", "  .ascii \"a ,b\n  c ,d\n  e\" ,\"f\"\n  .byte 1,2\n", "  .ascii \"a ,b\n  c ,d\n  e\" ,\"f\"\n    .byte   1, 2\n"},
	{"LF inside a string of a CRLF file", "gas", "  .ascii \"a\nb\"\r\n  nop\r\n", "  .ascii \"a\nb\"\r\n    nop\r\n"},
	{
		"NASM continued operands", "nasm",
		"msg: db 1,2,  \\\n      3 ,4,\\\n      5  ; five\n",
		"msg: db      1, 2,  \\\n      3, 4,\\\n      5" + strings.Repeat(" ", 33) + "; five\n",
	},
	{"NASM continued mnemonic line", "nasm", "  mov \\\n  eax,1\n", "    mov \\\n  eax, 1\n"},
	{"NASM split tokens", "nasm", "  mo\\\nv eax,1\\\n0\n", "    mo\\\nv eax, 1\\\n0\n"},
	{"NASM split string", "nasm", "  db \"a ,  \\\n  b ,c\", 1\n  ret\n", "    db      \"a ,  \\\n  b ,c\", 1\n    ret\n"},
	{"NASM continued comment", "nasm", "  nop ; a \\\n  mov eax ,1\n  ret\n", "    nop" + strings.Repeat(" ", 33) + "; a \\\n  mov eax ,1\n    ret\n"},
	{"NASM continued label", "nasm", "  a:\\\n  ret\n", "a:\\\n  ret\n"},
	{"NASM lone backslash", "nasm", "  db 1,\\\n  \\\n  2\n", "    db      1,\\\n  \\\n  2\n"},
	{"NASM backslash before spaces", "nasm", "  nop ; a \\  \n  mov eax,1 ; b \\ \n  ret\n", "  nop ; a \\  \n  mov eax,1 ; b \\ \n    ret\n"},
	{"NASM continued with CRLF", "nasm", "  db 1,\\\r\n  2 ,3\r\n", "    db      1,\\\r\n  2, 3\r\n"},
}

func TestFormatSourceJoinedLines(t *testing.T) {
	t.Parallel()
	for _, tt := range joinedCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := FormatOptions{TabWidth: 4, SoftTabs: true, Assembler: tt.asm}
			got := FormatSource(tt.in, opts)
			require.Equal(t, cmp.Or(tt.want, tt.in), got)
			require.Equal(t, got, FormatSource(got, opts), "not idempotent")
		})
	}
}

// TestFormatSourceAssemblesTheSame formats every case and fixture with each
// dialect's assembler and compares what comes out of it.
// clangRejects are the cases that only GNU as reads.
var clangRejects = []string{"slash comment after a block comment", "character literal before a comment", "space character ending a first word", "string open at the end"}

func TestFormatSourceAssemblesTheSame(t *testing.T) {
	t.Parallel()
	sources := map[string]map[string]string{"gas": {}, "nasm": {}}
	var cases []string
	for _, tt := range joinedCases {
		sources[tt.asm][tt.name] = tt.in
		cases = append(cases, tt.name)
	}
	for _, p := range fixturePairs(t) {
		asm := "gas"
		if strings.HasSuffix(p[0], ".asm") {
			asm = "nasm"
		}
		sources[asm][filepath.Base(p[0])] = readFile(t, p[0])
	}
	for _, tool := range []struct {
		name, asm string
		args      []string
	}{
		{"as", "gas", []string{"-o", "out", "in"}},
		{"clang", "gas", []string{"-c", "-x", "assembler", "-o", "out", "in"}},
		{"nasm", "nasm", []string{"-f", "elf64", "-o", "out", "in"}},
	} {
		t.Run(tool.name, func(t *testing.T) {
			t.Parallel()
			path, err := exec.LookPath(tool.name)
			if err != nil {
				t.Skipf("%s is not installed", tool.name)
			}
			assemble := func(t *testing.T, src string) ([]byte, error) {
				t.Helper()
				dir := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(dir, "in"), []byte(src), 0o600))
				cmd := exec.CommandContext(t.Context(), path, tool.args...)
				cmd.Dir = dir
				if msg, err := cmd.CombinedOutput(); err != nil {
					return msg, err
				}
				return os.ReadFile(filepath.Join(dir, "out"))
			}
			compared := 0
			for name, src := range sources[tool.asm] {
				want, err := assemble(t, src)
				if err != nil {
					if tool.name != "clang" || !slices.Contains(clangRejects, name) {
						assert.NotContains(t, cases, name, "%s does not assemble: %s", name, want)
					}
					continue // a fixture that is no program
				}
				compared++
				for _, opts := range []FormatOptions{softTabs4, {TabWidth: 8}} {
					opts.Assembler = tool.asm
					got, err := assemble(t, FormatSource(src, opts))
					if assert.NoError(t, err, "%s: %s", name, got) {
						assert.Equal(t, want, got, "%s assembles differently after formatting", name)
					}
				}
			}
			assert.GreaterOrEqual(t, compared, 8, "too few sources assemble to show anything")
		})
	}
}
