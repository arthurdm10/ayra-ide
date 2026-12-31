package lang_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// TestRenameNASMOverloads renames a macro called like an instruction and, with
// nasm, checks that the program still assembles to the same bytes. In the
// sources NAME is the macro's name, "push" or "nop" before the rename, and a
// "push" written out is the instruction.
func TestRenameNASMOverloads(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, old string
		src, inc  string // inc is defs.inc, which may be empty
	}{
		{
			name: "overloads call each other",
			src: "%macro NAME 2\n push %1\n NAME %2, 0, 0\n%endmacro\n" +
				"%macro NAME 3\n db 3\n push %1\n%endmacro\n" +
				"%macro NAME 4\n db 4\n NAME %1, %2\n%endmacro\n NAME 1, 2, 3, 4\n",
		},
		{
			name: "a count no overload takes",
			src:  "%macro NAME 2\n db 2\n%endmacro\n push rax\n NAME rax, rbx\n",
		},
		{
			name: "overload in an included file",
			src:  "%include \"defs.inc\"\n%macro NAME 1\n db 1\n NAME %1, %1\n push %1\n%endmacro\n NAME rax\n",
			inc:  "%macro NAME 2\n db 2\n%endmacro\n",
		},
		{
			name: "ranges, greedy and nolist",
			src: "%macro NAME 2-3.nolist 7\n db 2\n%endmacro\n%macro NAME 5+ .nolist\n db 5\n%endmacro\n" +
				" push rax\n NAME 1, 2\n NAME 1, 2, 3\n push qword 4\n NAME 1, 2, 3, 4, 5, 6\n",
		},
		{
			name: "any count from one",
			src:  "%macro NAME 1-*\n db %0\n%endmacro\n NAME 1\n NAME 1, 2, 3, 4\n",
		},
		{
			name: "brackets split and braces group",
			src: "%macro NAME 2\n db 2\n%endmacro\n NAME (1,2)\n NAME [1,2]\n NAME {1,2}, 3\n" +
				" NAME \"a,b\", 1\n NAME 1, 2,\n push qword [rax+8]\n push rax\n",
		},
		{
			name: "labels and times",
			old:  "nop",
			src:  "%macro NAME 0\n db 9\n%endmacro\na: NAME\nb NAME\n times 2 nop\nc: times 2 nop\n NAME ; here\n",
		},
		{
			name: "macro defined in a macro",
			src:  "%macro outer 0\n %macro NAME 2\n  push %1\n %endmacro\n push rax\n%endmacro\n outer\n NAME rax, rbx\n",
		},
		{
			name: "body of a macro defined in the body",
			src:  "%macro NAME 1\n %macro inner 0\n  push rbx\n %endmacro\n inner\n%endmacro\n NAME rax\n",
		},
		{
			name: "directives and imacro",
			src: "%imacro NAME 3\n db 3\n%endmacro\n%macro NAME 2\n db 2\n%endmacro\n%ifmacro NAME 2\n NAME 1, 2\n%endif\n" +
				" NAME 1, 2, 3\n%unmacro NAME 2\n push rax\n",
		},
		{
			name: "greedy wrapper",
			src:  "%macro NAME 2\n db 2\n%endmacro\n%macro wrap 1+\n NAME %1\n%endmacro\n wrap rax, rbx\n",
		},
		{
			name: "one parameter passed on",
			src:  "%macro NAME 2\n db 2\n%endmacro\n%macro save 1\n push %1\n%endmacro\n save rax\n",
		},
		{
			name: "imacro in another case",
			src: "%macro NAME 1\n db 1\n push %1, %1\n%endmacro\n%imacro PUSH 2\n db 2\n%endmacro\n" +
				" NAME 5\n",
		},
		{
			name: "space before the colon",
			src:  "%macro NAME 2\n db 2\n%endmacro\nfirst : NAME rax, rbx\nsecond  :  push rax\n",
		},
		{
			name: "unreadable count",
			src:  "%assign two 2\n%macro NAME two\n db 2\n push %1\n%endmacro\n NAME rax, rbx\n",
		},
		{
			name: "argument range",
			src: "%macro NAME 2\n db 2\n%endmacro\n%macro both 2\n NAME %{1:2}\n%endmacro\n" +
				" both 1, 2\n",
		},
		{
			name: "parameters written in strings",
			src: "%macro NAME 2\n db 2\n%endmacro\n%macro wrap 1+\n push \"%1\"\n NAME \"%{1:2}\", %1\n%endmacro\n" +
				" wrap rax\n push \"%{:}\"\n",
		},
		{
			name: "also a define",
			src:  "%define NAME(a) db a\n%macro NAME 2\n db 2\n%endmacro\n NAME(5)\n NAME 1, 2\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			old := tc.old
			if old == "" {
				old = "push"
			}
			fill := func(src, name string) string { return strings.ReplaceAll(src, "NAME", name) }
			files := map[string]string{"main.asm": fill(tc.src, old), "defs.inc": fill(tc.inc, old)}
			idx := lang.BuildWorkspaceIndex(files, nil, "nasm")
			def := strings.Index(files["main.asm"], "macro "+old) + len("macro ")
			_, edits, _, err := idx.RenameEdits("main.asm", def, "renamed")
			require.NoError(t, err)
			assert.Equal(t, fill(tc.src, "renamed"), edits["main.asm"])
			if tc.inc != "" {
				assert.Equal(t, fill(tc.inc, "renamed"), edits["defs.inc"])
			}

			nasm, err := exec.LookPath("nasm")
			if err != nil {
				t.Skip("nasm is not installed")
			}
			assemble := func(changed map[string]string) []byte {
				dir := t.TempDir()
				for file, src := range files {
					if edit, ok := changed[file]; ok {
						src = edit
					}
					require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte("bits 64\n"+src), 0o600))
				}
				cmd := exec.CommandContext(t.Context(), nasm, "-f", "bin", "-o", "out", "main.asm")
				cmd.Dir = dir
				msg, err := cmd.CombinedOutput()
				require.NoError(t, err, "%s", msg)
				out, err := os.ReadFile(filepath.Join(dir, "out"))
				require.NoError(t, err)
				return out
			}
			assert.Equal(t, assemble(nil), assemble(edits))
		})
	}
}
