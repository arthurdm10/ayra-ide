package toolchain

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeFiles creates files below dir, keyed by slash-separated relative path.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	}
}

// TestExpandIncludes: DIR in want stands for the directory of main.s.
func TestExpandIncludes(t *testing.T) {
	const simple = "# 1 \"DIR/main.s\"\nnop\n# 1 \"DIR/a.s\"\ncld\n# 3 \"DIR/main.s\"\nret\n"
	tests := []struct {
		name  string
		files map[string]string // main.s is the source
		dirs  []string          // below DIR; nil means DIR alone
		want  string            // "" means unchanged
	}{
		{name: "no include", files: map[string]string{"main.s": "nop\nret"}},
		{
			name:  "one include",
			files: map[string]string{"main.s": "nop\n.include \"a.s\"\nret\n", "a.s": "cld\n"},
			want:  simple,
		},
		{
			name:  "no final newline",
			files: map[string]string{"main.s": "nop\n.include \"a.s\"\nret\n", "a.s": "cld"},
			want:  simple,
		},
		{
			name:  "trailing comments and an empty statement",
			files: map[string]string{"main.s": "nop\n .INCLUDE\t\"a.s\" ; /* x */ # it's\nret\n", "a.s": "cld\n"},
			want:  simple,
		},
		{
			name:  "slash comment and CRLF",
			files: map[string]string{"main.s": "nop\n.include \"a.s\" // c\r\nret\n", "a.s": "cld\n"},
			want:  simple,
		},
		{
			name: "nested",
			files: map[string]string{
				"main.s": ".include \"a.s\"\nret\n",
				"a.s":    "cld\n.include \"b.s\"\nstd\n",
				"b.s":    "nop\n",
			},
			want: "# 1 \"DIR/main.s\"\n# 1 \"DIR/a.s\"\ncld\n# 1 \"DIR/b.s\"\nnop\n# 3 \"DIR/a.s\"\nstd\n# 2 \"DIR/main.s\"\nret\n",
		},
		{
			name:  "first directory wins",
			files: map[string]string{"main.s": ".include \"a.s\"\n", "x/a.s": "cld\n", "y/a.s": "std\n"},
			dirs:  []string{"x", "y"},
			want:  "# 1 \"DIR/main.s\"\n# 1 \"DIR/x/a.s\"\ncld\n# 2 \"DIR/main.s\"\n",
		},
		{
			name: "after a macro and a repeat block",
			files: map[string]string{
				"main.s": ".macro m\n.endm\nl: .rept 2; nop; .endr\n.include \"a.s\"\n", "a.s": "cld\n",
			},
			want: "# 1 \"DIR/main.s\"\n.macro m\n.endm\nl: .rept 2; nop; .endr\n# 1 \"DIR/a.s\"\ncld\n# 5 \"DIR/main.s\"\n",
		},
		{
			name:  "comment markers inside strings and line comments",
			files: map[string]string{"main.s": ".ascii \"/*\" # /*\n.include \"a.s\"\n", "a.s": "cld\n"},
			want:  "# 1 \"DIR/main.s\"\n.ascii \"/*\" # /*\n# 1 \"DIR/a.s\"\ncld\n# 3 \"DIR/main.s\"\n",
		},
		{
			name:  "missing file",
			files: map[string]string{"main.s": "nop\n.include \"none.s\"\nret\n"},
			want:  "# 1 \"DIR/main.s\"\nnop\n.include \"none.s\"\n# 3 \"DIR/main.s\"\nret\n",
		},
		{
			name:  "guarded cycle",
			files: map[string]string{"main.s": ".ifndef G\n.include \"a.s\"\n.endif\n", "a.s": ".include \"main.s\"\ncld\n"},
			want:  "# 1 \"DIR/main.s\"\n.ifndef G\n# 1 \"DIR/a.s\"\n.include \"main.s\"\n# 2 \"DIR/a.s\"\ncld\n# 3 \"DIR/main.s\"\n.endif\n",
		},
		{
			name:  "cycle after .end",
			files: map[string]string{"main.s": "nop\n.end\n.include \"main.s\"\n"},
			want:  "# 1 \"DIR/main.s\"\nnop\n.end\n.include \"main.s\"\n# 4 \"DIR/main.s\"\n",
		},
		{
			name:  "after labels",
			files: map[string]string{"main.s": "nop\n1: l: .include \"a.s\"\nret\n", "a.s": "cld\n"},
			want:  "# 1 \"DIR/main.s\"\nnop\n1: l: \n# 1 \"DIR/a.s\"\ncld\n# 3 \"DIR/main.s\"\nret\n",
		},
		{
			name:  "missing file after a label",
			files: map[string]string{"main.s": "l: .include \"none.s\"\n"},
			want:  "# 1 \"DIR/main.s\"\nl: .include \"none.s\"\n# 2 \"DIR/main.s\"\n",
		},
		{
			name:  "followed by a statement",
			files: map[string]string{"main.s": ".include \"a.s\"; nop\nret\n", "a.s": "cld\n"},
			want:  "# 1 \"DIR/main.s\"\n.include \"a.s\"; nop\n# 2 \"DIR/main.s\"\nret\n",
		},
		{
			name:  "file ending inside a comment",
			files: map[string]string{"main.s": ".include \"a.s\"\nret\n", "a.s": "cld\n/* open\n"},
			want:  "# 1 \"DIR/main.s\"\n.include \"a.s\"\n# 2 \"DIR/main.s\"\nret\n",
		},
		{
			name:  "file ending inside a macro",
			files: map[string]string{"main.s": ".include \"a.s\"\nret\n", "a.s": ".macro m\ncld\n"},
			want:  "# 1 \"DIR/main.s\"\n.include \"a.s\"\n# 2 \"DIR/main.s\"\nret\n",
		},
		{name: "single quotes", files: map[string]string{"main.s": ".include 'a.s'\n", "a.s": "cld\n"}},
		{name: "in a comment", files: map[string]string{"main.s": "/*\n.include \"a.s\"\n*/\n", "a.s": "cld\n"}},
		{
			name:  "comment opens behind it",
			files: map[string]string{"main.s": ".include \"a.s\" /* x\ny */ # z\nret\n", "a.s": "cld\n"},
			want:  "# 1 \"DIR/main.s\"\n# 1 \"DIR/a.s\"\ncld\n# 3 \"DIR/main.s\"\nret\n",
		},
		{
			name:  "comment closes before it",
			files: map[string]string{"main.s": "nop\n/* x\ny */ .include \"a.s\"\nret\n", "a.s": "cld\n"},
			want:  "# 1 \"DIR/main.s\"\nnop\n# 1 \"DIR/a.s\"\ncld\n# 4 \"DIR/main.s\"\nret\n",
		},
		{
			name:  "comment inside it",
			files: map[string]string{"main.s": ".include /*\n*/ \"a.s\"\nret\n", "a.s": "cld\n"},
			want:  "# 1 \"DIR/main.s\"\n# 1 \"DIR/a.s\"\ncld\n# 3 \"DIR/main.s\"\nret\n",
		},
		{
			name:  "missing file beside a comment",
			files: map[string]string{"main.s": ".include \"none.s\" /*\n*/\nret\n"},
			want:  "# 1 \"DIR/main.s\"\n.include \"none.s\" /*\n*/\n# 3 \"DIR/main.s\"\nret\n",
		},
		// A comment does not end a statement, so both assemblers refuse these.
		{name: "comment joins it to the line above", files: map[string]string{"main.s": "nop /*\n*/ .include \"a.s\"\n", "a.s": "cld\n"}},
		{name: "comment joins it to the line below", files: map[string]string{"main.s": ".include \"a.s\" /*\n*/ nop\n", "a.s": "cld\n"}},
		{name: "in .macro", files: map[string]string{"main.s": ".macro m\n.include \"a.s\"\n.endm\n", "a.s": "cld\n"}},
		{name: "in .rept", files: map[string]string{"main.s": ".rept 2\n.include \"a.s\"\n.endr\n", "a.s": "cld\n"}},
		{name: "in .irp", files: map[string]string{"main.s": ".irp x,1\n.include \"a.s\"\n.endr\n", "a.s": "cld\n"}},
		{name: "in .irpc", files: map[string]string{"main.s": ".irpc x,12\n.include \"a.s\"\n.endr\n", "a.s": "cld\n"}},
		{name: "in .rept without a space", files: map[string]string{"main.s": ".rept(2)\n.include \"a.s\"\n.endr\n", "a.s": "cld\n"}},
		{
			name:  "conditional block inside it",
			files: map[string]string{"main.s": ".include \"a.s\"\n", "a.s": ".ifdef X\nnop\n.endif\n"},
			want:  "# 1 \"DIR/main.s\"\n# 1 \"DIR/a.s\"\n.ifdef X\nnop\n.endif\n# 2 \"DIR/main.s\"\n",
		},
		{
			name: "after a string that spans lines",
			files: map[string]string{
				"main.s": ".ascii \"a\n/* x\n.macro m\n.if 1\nb\"\n.include \"a.s\"\nret\n", "a.s": "cld\n",
			},
			want: "# 1 \"DIR/main.s\"\n.ascii \"a\n/* x\n.macro m\n.if 1\nb\"\n# 1 \"DIR/a.s\"\ncld\n# 7 \"DIR/main.s\"\nret\n",
		},
		{
			name:  "file that ends inside a string",
			files: map[string]string{"main.s": ".include \"a.s\"\nret\n", "a.s": ".ascii \"a\n"},
			want:  "# 1 \"DIR/main.s\"\n.include \"a.s\"\n# 2 \"DIR/main.s\"\nret\n",
		},
		// Clang skips these includes, so their text must not join the block.
		{
			name:  "skipped file that opens a conditional block",
			files: map[string]string{"main.s": ".if 0\n.include \"a.s\"\n.endif\n", "a.s": ".if 1\n"},
			want:  "# 1 \"DIR/main.s\"\n.if 0\n.include \"a.s\"\n# 3 \"DIR/main.s\"\n.endif\n",
		},
		{
			name:  "skipped file that closes a conditional block",
			files: map[string]string{"main.s": ".if 0\n.include \"a.s\"\n.endif\n", "a.s": ".endif\n.if 1\n"},
			want:  "# 1 \"DIR/main.s\"\n.if 0\n.include \"a.s\"\n# 3 \"DIR/main.s\"\n.endif\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, tt.files)
			dirs := []string{dir}
			if tt.dirs != nil {
				dirs = nil
				for _, d := range tt.dirs {
					dirs = append(dirs, filepath.Join(dir, d))
				}
			}
			src := tt.files["main.s"]
			want, wantChanged := strings.ReplaceAll(tt.want, "DIR", dir), tt.want != ""
			if !wantChanged {
				want = src
			}
			got, changed, err := expandIncludes(filepath.Join(dir, "main.s"), src, dirs)
			require.NoError(t, err)
			require.Equal(t, wantChanged, changed)
			require.Equal(t, want, got)
		})
	}
}

// TestExpandIncludesUnquotablePath: a path that a line marker cannot hold
// keeps its directive.
func TestExpandIncludesUnquotablePath(t *testing.T) {
	for _, name := range []string{`q"q`, `b\b`, "n\nn"} {
		dir := t.TempDir()
		odd := filepath.Join(dir, name)
		writeFiles(t, odd, map[string]string{"a.s": "cld\n"})
		main := filepath.Join(dir, "main.s")
		writeFiles(t, dir, map[string]string{"main.s": ""})

		got, _, err := expandIncludes(main, ".include \"a.s\"\n", []string{odd})
		assert.NoError(t, err, "include below %q", name)
		assert.Contains(t, got, `.include "a.s"`, "include below %q", name)
		assert.NotContains(t, got, "cld", "include below %q", name)

		src := ".include \"a.s\"\n"
		got, changed, err := expandIncludes(filepath.Join(odd, "main.s"), src, []string{odd})
		assert.NoError(t, err, "main file below %q: got %q, %v, %v, want it unchanged", name, got, changed, err)
		assert.False(t, changed, "main file below %q: got %q, %v, %v, want it unchanged", name, got, changed, err)
		assert.Equal(t, src, got, "main file below %q: got %q, %v, %v, want it unchanged", name, got, changed, err)
	}
}

// TestExpandIncludesSymlinkCycle: a file is recognised by identity, so a cycle
// spelled through a directory link is found too.
func TestExpandIncludesSymlinkCycle(t *testing.T) {
	dir := t.TempDir()
	src := ".include \"self/main.s\"\n"
	writeFiles(t, dir, map[string]string{"main.s": src})
	if err := os.Symlink(".", filepath.Join(dir, "self")); err != nil {
		t.Skip(err)
	}
	main := filepath.Join(dir, "main.s")
	_, _, err := expandIncludes(main, src, []string{dir})
	require.EqualError(t, err, main+":1: error: endless include: \"self/main.s\" is still being read here, and no .if stops it")
	d, ok := ParseDiagnostic(err.Error())
	require.True(t, ok)
	assert.Equal(t, main, d.File)
}

func TestExpandIncludesLimit(t *testing.T) {
	const want = "included files expand to more than 16 MiB"
	dir := t.TempDir()
	files := map[string]string{"f30.s": "nop\n", "big.s": strings.Repeat("nop\n", 5<<20)}
	for i := range 30 {
		files[fmt.Sprintf("f%d.s", i)] = strings.Repeat(fmt.Sprintf(".include \"f%d.s\"\n", i+1), 2)
	}
	files["main.s"] = ""
	writeFiles(t, dir, files)
	for _, first := range []string{"f0.s", "big.s"} {
		_, _, err := expandIncludes(filepath.Join(dir, "main.s"), ".include \""+first+"\"\n", []string{dir})
		if assert.Error(t, err, "%s", first) {
			assert.Contains(t, err.Error(), want, "%s", first)
		}
	}
}

// TestExpandIncludesLimitCountsIncludesOnly: a large source is not blamed on
// includes.
func TestExpandIncludesLimitCountsIncludesOnly(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.s": "cld\n"})
	// Comments: every statement is searched for directives, which takes most
	// of a minute under the race detector and is not what is tested here.
	line := "# " + strings.Repeat("x", 1<<10) + "\n"
	large := strings.Repeat(line, maxExpandedBytes/len(line)+1)
	for _, tt := range []struct {
		src     string
		changed bool
	}{{large, false}, {large + ".include \"a.s\"\n", true}} {
		_, changed, err := expandIncludes(filepath.Join(dir, "main.s"), tt.src, []string{dir})
		assert.NoError(t, err)
		assert.Equal(t, tt.changed, changed)
	}
}

func TestExtraIncludeDirs(t *testing.T) {
	cwd, err := os.Getwd()
	require.NoError(t, err)
	tests := []struct {
		args string // separated by spaces
		want []string
	}{
		{"-g -Wall", nil},
		{"-I a -Ib --include-directory c --include-directory=d", []string{"a", "b", "c", "d"}},
		{"-Wa,-Ia,-I,b -Wa,-I -Wa,c", []string{"a", "b", "c"}},
		{"-Xassembler -Ia -Xassembler -I -Xassembler b", []string{"a", "b"}},
		{"-Wa,-Ia -Ib -Xassembler -Ic -Id", []string{"b", "d", "a", "c"}},
		{"-Xclang -Ia -I/b", []string{"/b"}},
		{"-I", nil},
		{"--include-directory= -I b", []string{"b"}},
		{"-Xassembler", nil},
	}
	for _, tt := range tests {
		var want []string
		for _, dir := range tt.want {
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(cwd, dir)
			}
			want = append(want, dir)
		}
		got := ExtraIncludeDirs(KindClang, strings.Fields(tt.args), "")
		assert.True(t, slices.Equal(got, want), "ExtraIncludeDirs(%q) = %q, want %q", tt.args, got, want)
	}
	assert.Equal(t, []string{"/a", "/r/b", "/r/c"}, ExtraIncludeDirs(KindNASM, []string{"-i/a", "-i", "b", "-Ic/"}, "/r"))
	assert.Empty(t, ExtraIncludeDirs(KindGAS, []string{"-i/a"}, "/r"), "only NASM has -i")
}

func TestRelocateClangLog(t *testing.T) {
	const expanded = "# 1 \"/p/main.s\"\nnop\n# 1 \"/p/a.s\"\ncld\n.include \"bad.s\"\n# 3 \"/p/a.s\"\n"
	tests := []struct{ name, log, want string }{
		{"nothing to do", "/p/a.s:1:2: error: x\n y\n", "/p/a.s:1:2: error: x\n y\n"},
		{
			"nested macros",
			"<instantiation>:2:15: error: bad\n  mov rax, 5 5\n   ^\n" +
				"<instantiation>:1:1: note: while in macro instantiation\ninner 5\n^\n" +
				"/p/a.s:10:3: note: while in macro instantiation\n  outer 5\n  ^\n" +
				"/p/b.s:1:1: error: other\n",
			"/p/a.s:10:3: error: bad (in `mov rax, 5 5`, from the macro or repeat block here)\n  mov rax, 5 5\n   ^\n" +
				"<instantiation>:1:1: note: while in macro instantiation\ninner 5\n^\n" +
				"/p/a.s:10:3: note: while in macro instantiation\n  outer 5\n  ^\n" +
				"/p/b.s:1:1: error: other\n",
		},
		{
			"no call named before the next error",
			"<instantiation>:1:1: error: one\n<instantiation>:1:1: warning: two\nx\n^\n/p/a.s:4:1: note: while in macro instantiation\n",
			"<instantiation>:1:1: error: one\n/p/a.s:4:1: warning: two (in `x`, from the macro or repeat block here)\nx\n^\n/p/a.s:4:1: note: while in macro instantiation\n",
		},
		{"included from the copy", "Included from /tmp/w/e.s:5:\n/p/bad.s:1:1: error: x\n", "Included from /p/a.s:2:\n/p/bad.s:1:1: error: x\n"},
		{"found after parsing", "/tmp/w/e.s:4:14: error: x\n y\n/tmp/w/e.s:2: warning: z\n", "/p/a.s:1:14: error: x\n y\n/p/main.s:1: warning: z\n"},
		{
			"macro called from the copy",
			"<instantiation>:1:1: error: bad\nx\n^\n/tmp/w/e.s:4:2: note: while in macro instantiation\n",
			"/p/a.s:1:2: error: bad (in `x`, from the macro or repeat block here)\nx\n^\n/p/a.s:1:2: note: while in macro instantiation\n",
		},
		{"included from elsewhere", "Included from /p/z.s:5:\n", "Included from /p/z.s:5:\n"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, relocateClangLog(tt.log, "/tmp/w/e.s", expanded), "%s", tt.name)
	}
}
