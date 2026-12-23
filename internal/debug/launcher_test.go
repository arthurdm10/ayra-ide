package debug

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestLauncherScript(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		program string
		args    []string
		stdin   string
		want    string // the exec line
	}{
		{name: "bare", program: "/p", want: `exec '/p'`},
		{name: "empty argument", program: "/p", args: []string{""}, want: `exec '/p' ''`},
		{name: "space", program: "/a b", args: []string{"c d", "e"}, want: `exec '/a b' 'c d' 'e'`},
		{name: "single quote", program: "/a'b", args: []string{"it's", "'"}, want: `exec '/a'\''b' 'it'\''s' ''\'''`},
		{name: "double quote", program: `/a"b`, args: []string{`"`}, want: `exec '/a"b' '"'`},
		{name: "substitutions", program: "/a`b", args: []string{"$(x)", "`x`", "$HOME"}, want: "exec '/a`b' '$(x)' '`x`' '$HOME'"},
		{name: "globs and comments", program: "/#~[*", args: []string{"#", "~", "[", "*", `\`, `a\'b`}, want: `exec '/#~[*' '#' '~' '[' '*' '\' 'a\'\''b'`},
		{name: "newline", program: "/a\nb", args: []string{"c\r\nd\t"}, want: "exec '/a\nb' 'c\r\nd\t'"},
		{name: "stdin", program: "/p", args: []string{"x"}, stdin: "/in file's", want: `exec '/p' 'x' <'/in file'\''s'`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := launcherScript(tc.program, tc.args, tc.stdin)
			if err != nil {
				t.Fatal(err)
			}
			if got != launcherHeader+tc.want+"\n" {
				t.Fatalf("got %q\nwant the line %q", got, tc.want)
			}
		})
	}

	for _, bad := range [][3]string{{"/a\x00", "", ""}, {"/p", "a\x00", ""}, {"/p", "", "/in\x00"}} {
		if got, err := launcherScript(bad[0], []string{bad[1]}, bad[2]); err == nil {
			t.Errorf("%q: NUL accepted: %q", bad, got)
		}
	}
}

// sh itself must read every byte back as written.
func TestLauncherScriptIsReadByteForByte(t *testing.T) {
	t.Parallel()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	var every strings.Builder
	for b := 1; b < 256; b++ {
		every.WriteByte(byte(b))
	}
	args := []string{every.String(), "", "-n", "a'\\''b", "\n"}
	script, err := launcherScript("/usr/bin/printf", append([]string{`%s\0`}, args...), "")
	if err != nil {
		t.Fatal(err)
	}
	dir, path, err := writeLauncher(script)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	// Run through sh, not executed: a parallel test's fork can hold it open.
	out, err := exec.CommandContext(t.Context(), sh, path, "-c", "exec /usr/bin/false").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"); !slices.Equal(got, args) {
		t.Fatalf("got %q\nwant %q", got, args)
	}
}

// What is not a program start goes to /bin/sh.
func TestLauncherPassesShellCommandsOn(t *testing.T) {
	t.Parallel()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	script, err := launcherScript("/usr/bin/false", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	dir, path, err := writeLauncher(script)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	out, err := exec.CommandContext(t.Context(), sh, path, "-c", `echo "$SHELL"`).Output()
	if err != nil || string(out) != "/bin/sh\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}
