package toolchain

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFiles creates files below dir, keyed by slash-separated relative path.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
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
			name:  "cycle",
			files: map[string]string{"main.s": ".include \"a.s\"\n", "a.s": ".include \"main.s\"\ncld\n"},
			want:  "# 1 \"DIR/main.s\"\n# 1 \"DIR/a.s\"\n.include \"main.s\"\n# 2 \"DIR/a.s\"\ncld\n# 2 \"DIR/main.s\"\n",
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
		{name: "comment opens behind it", files: map[string]string{"main.s": ".include \"a.s\" /*\n*/\n", "a.s": "cld\n"}},
		{name: "in .macro", files: map[string]string{"main.s": ".macro m\n.include \"a.s\"\n.endm\n", "a.s": "cld\n"}},
		{name: "in .rept", files: map[string]string{"main.s": ".rept 2\n.include \"a.s\"\n.endr\n", "a.s": "cld\n"}},
		{name: "in .irp", files: map[string]string{"main.s": ".irp x,1\n.include \"a.s\"\n.endr\n", "a.s": "cld\n"}},
		{name: "in .irpc", files: map[string]string{"main.s": ".irpc x,12\n.include \"a.s\"\n.endr\n", "a.s": "cld\n"}},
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
			if err != nil || changed != wantChanged || got != want {
				t.Fatalf("changed = %v, err = %v, got:\n%s\nwant changed = %v:\n%s", changed, err, got, wantChanged, want)
			}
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
		if err != nil || !strings.Contains(got, `.include "a.s"`) || strings.Contains(got, "cld") {
			t.Errorf("include below %q: got %q, %v, want the directive kept", name, got, err)
		}

		src := ".include \"a.s\"\n"
		got, changed, err := expandIncludes(filepath.Join(odd, "main.s"), src, []string{odd})
		if err != nil || changed || got != src {
			t.Errorf("main file below %q: got %q, %v, %v, want it unchanged", name, got, changed, err)
		}
	}
}

// TestExpandIncludesSymlinkCycle: a file is recognised by identity, so a cycle
// spelled through a directory link ends too.
func TestExpandIncludesSymlinkCycle(t *testing.T) {
	dir := t.TempDir()
	src := ".include \"self/main.s\"\n"
	writeFiles(t, dir, map[string]string{"main.s": src})
	if err := os.Symlink(".", filepath.Join(dir, "self")); err != nil {
		t.Skip(err)
	}
	got, _, err := expandIncludes(filepath.Join(dir, "main.s"), src, []string{dir})
	if err != nil || strings.Count(got, ".include") != 1 {
		t.Fatalf("got %q, %v, want the directive kept once", got, err)
	}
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
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", first, err, want)
		}
	}
}
