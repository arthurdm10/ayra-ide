package toolchain_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"asm-ide/internal/toolchain"
)

func TestDiffOutput(t *testing.T) {
	cases := []struct{ want, got, diff string }{
		{"7\n", "7\n", ""},
		{"", "", ""},
		{"7\n", "7", "stdout: missing final newline"},
		{"7", "7\n", "stdout: unexpected final newline"},
		{"1\n2\n", "1\n3\n", `stdout line 2: expected "2", got "3"`},
		{"1\n2\n", "1\n", `stdout line 2: expected "2", got end of output`},
		{"1\n", "1\n2\n", `stdout line 2: expected end of output, got "2"`},
		{"1\n\n", "1\n", `stdout line 2: expected "", got end of output`},
		{"a\nb", "a\nb\nc", `stdout line 2: expected "b", got "b\n"`},
		{"a\nb\nc", "a\nb", `stdout line 2: expected "b\n", got "b"`},
	}
	for _, c := range cases {
		if got := toolchain.DiffOutput([]byte(c.want), []byte(c.got)); got != c.diff {
			t.Errorf("DiffOutput(%q, %q) = %q, want %q", c.want, c.got, got, c.diff)
		}
	}
}

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadTestcases(t *testing.T) {
	dir := writeFiles(t, map[string]string{"b.out": "B", "a.out": "A", "a.in": "in", "a.exit": "3\n", "notes.txt": "x"})
	if err := os.Mkdir(filepath.Join(dir, "sub.out"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases, err := toolchain.LoadTestcases(dir)
	if err != nil || len(cases) != 2 {
		t.Fatalf("got %+v, %v", cases, err)
	}
	a, b := cases[0], cases[1]
	if a.Name != "a" || string(a.Stdin) != "in" || string(a.WantStdout) != "A" || a.WantExit != 3 {
		t.Errorf("a = %+v", a)
	}
	if b.Name != "b" || len(b.Stdin) != 0 || b.WantExit != 0 {
		t.Errorf("b = %+v", b)
	}
}

func TestLoadTestcasesBadExit(t *testing.T) {
	for _, bad := range []string{"x", "256", "-1"} {
		_, err := toolchain.LoadTestcases(writeFiles(t, map[string]string{"a.out": "", "a.exit": bad}))
		if err == nil || !strings.Contains(err.Error(), "a.exit: exit code must be 0-255") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

func TestLoadTestcasesEmptyDir(t *testing.T) {
	cases, err := toolchain.LoadTestcases(t.TempDir())
	if err != nil || len(cases) != 0 {
		t.Fatalf("got %+v, %v", cases, err)
	}
	if _, err := toolchain.LoadTestcases(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("missing directory: want error")
	}
}

func TestDiffOutputCutsLongLines(t *testing.T) {
	zeros := strings.Repeat("\x00", 1_000_000)
	for name, c := range map[string]struct{ want, got, show string }{
		"start":   {"42", zeros, `expected "42", got "\x00`},
		"middle":  {zeros + "a" + zeros, zeros + "b" + zeros, `b\x00`},
		"end":     {zeros + "a", zeros, `a"`},
		"newline": {zeros + "\n", zeros + "\nx", `got "x"`},
	} {
		d := toolchain.DiffOutput([]byte(c.want), []byte(c.got))
		if len(d) > 2000 || !strings.Contains(d, c.show) {
			t.Errorf("%s: %d bytes, lacks %q: %.300s", name, len(d), c.show, d)
		}
	}
}
