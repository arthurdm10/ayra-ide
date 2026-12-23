package main

import (
	"bytes"
	"strings"
	"testing"

	"asm-ide/internal/debug"
	"asm-ide/internal/headless"
	"asm-ide/internal/toolchain"
)

func cli(t *testing.T, args ...string) (code int, handled bool, path, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	deps := headless.Deps{Backends: toolchain.NewLinuxBackends(), Engine: debug.NewGDBEngine()}
	code, handled, path = runCLI(args, deps, &out, &errOut)
	return code, handled, path, out.String(), errOut.String()
}

func TestRunCLIWindowMode(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"prog.s"}, "prog.s"},
		{[]string{"--doctor=false", "prog.s"}, "prog.s"},
		{[]string{"--headless=false", "prog.s"}, "prog.s"},
	}
	for _, tc := range cases {
		_, handled, path, _, _ := cli(t, tc.args...)
		if handled || path != tc.want {
			t.Errorf("%v: handled %v, path %q, want %q", tc.args, handled, path, tc.want)
		}
	}
}

func TestRunCLIDoctor(t *testing.T) {
	_, handled, _, stdout, _ := cli(t, "--doctor")
	if !handled || !strings.Contains(stdout, "gdb") {
		t.Fatalf("handled %v: %s", handled, stdout)
	}
}

func TestRunCLIUsageErrors(t *testing.T) {
	cases := []struct {
		args []string
		want []string // substrings of stderr
	}{
		{[]string{"--doctor", "--headless", "x.s"}, []string{"--doctor", "--headless"}},
		{[]string{"--headless"}, []string{"file"}},
		{[]string{"--headless", "--break", "3,x", "p.s"}, []string{"--break"}},
		{[]string{"--nope"}, []string{"nope"}},
		{[]string{"--headless", "p.s", "--steps", "1"}, []string{"before"}},
		{[]string{"--steps", "1", "p.s"}, []string{"--steps", "--headless"}},
		{[]string{"--headless", "--timeout", "-1", "p.s"}, []string{"--timeout"}},
		{[]string{"--headless", "--mem-len", "-1", "p.s"}, []string{"--mem-len"}},
		{[]string{"--headless", "--mem-len", "9000", "p.s"}, []string{"--mem-len", "4096"}},
		{[]string{"--grade", "--tests", "t", "--mem", "buf", "dir"}, []string{"--mem", "--dump"}},
		{[]string{"--grade", "--tests", "t", "--mem-len", "8", "dir"}, []string{"--mem-len", "--dump"}},
		{[]string{"--headless", "--stdin", "/no/such/file", "p.s"}, []string{"/no/such/file"}},
		{[]string{"--doctor", "--steps", "1"}, []string{"--steps", "--doctor"}},
		{[]string{"--doctor", "prog.s"}, []string{"prog.s", "--doctor"}},
		{[]string{"--disasm"}, []string{"--disasm", "file"}},
		{[]string{"--disasm", "--syntax", "masm", "p.s"}, []string{"syntax", "masm"}},
	}
	for _, tc := range cases {
		code, handled, _, stdout, stderr := cli(t, tc.args...)
		if code != 2 || !handled || stdout != "" {
			t.Errorf("%v: code %d handled %v stdout %q", tc.args, code, handled, stdout)
		}
		for _, w := range tc.want {
			if !strings.Contains(stderr, w) {
				t.Errorf("%v: stderr %q lacks %q", tc.args, stderr, w)
			}
		}
	}
}

func TestRunCLIGradeNeedsTests(t *testing.T) {
	code, _, _, _, stderr := cli(t, "--grade", "dir")
	if code != 2 || !strings.Contains(stderr, "--tests") {
		t.Fatalf("code %d, %q", code, stderr)
	}
}

func TestRunCLIGradeDispatches(t *testing.T) {
	const fixtures = "../../internal/headless/testdata/grade"
	code, handled, _, stdout, stderr := cli(t, "--grade", "--tests", fixtures+"/tests", fixtures+"/programs")
	if code != 1 || !handled || !strings.Contains(stdout, `"total_programs": 3`) {
		t.Fatalf("code %d handled %v\n%s%s", code, handled, stdout, stderr)
	}
}

func TestRunCLIRejectsOptionOfAnotherMode(t *testing.T) {
	code, _, _, _, stderr := cli(t, "--grade", "--break", "3", "--tests", "t", "dir")
	if code != 2 || !strings.Contains(stderr, "--break") {
		t.Fatalf("code %d, %q", code, stderr)
	}
}

func TestRunCLISizeNeedsFile(t *testing.T) {
	code, handled, _, _, stderr := cli(t, "--size")
	if code != 2 || !handled || !strings.Contains(stderr, "file") {
		t.Fatalf("code %d, %q", code, stderr)
	}
}
