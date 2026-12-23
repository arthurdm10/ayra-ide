package debug

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckProgramPath(t *testing.T) {
	t.Parallel()
	for _, bad := range "`|\\*?[]{}~#\n\t\x00\x1b\x7f" {
		err := CheckProgramPath("/tmp/a" + string(bad) + "b")
		if err == nil || !strings.Contains(err.Error(), "rename or move") {
			t.Errorf("%q: %v", bad, err)
		}
	}

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := func(name string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	link := func(target, name string) string {
		path := filepath.Join(dir, name)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return path
	}

	for _, ok := range []string{"a.out", "é/my prog", `'"$();&!<> =^%,+-@:`} {
		if err := CheckProgramPath(file(ok)); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}

	real := file("d[1]/p")
	link("d[1]", "safe")
	plain := file("plain")
	for _, c := range []struct{ path, resolved string }{
		{filepath.Join(dir, "safe", "p"), real},                            // symlinked directory
		{link(real, "last"), real},                                         // symlink as the final component
		{link(plain, "d[1]/out"), filepath.Join(dir, "d[1]", "out")},       // typed name itself
		{dir + "/safe/../d[1]/p", dir + "/safe/../d[1]/p"},                 // typed name, uncleaned
		{filepath.Join(dir, "safe", "out"), filepath.Join(real, "../out")}, // only the directory is bad
	} {
		err := CheckProgramPath(c.path)
		if err == nil || !strings.Contains(err.Error(), c.resolved) || !strings.Contains(err.Error(), "'['") {
			t.Errorf("%q: want a refusal naming %q and '[', got %v", c.path, c.resolved, err)
		}
	}

	for _, path := range []string{filepath.Join(dir, "missing"), "a.out", "./a.out"} {
		if err := CheckProgramPath(path); err == nil {
			t.Errorf("%q: accepted", path)
		}
	}
}
