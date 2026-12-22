package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	gradePrograms = "testdata/grade/programs"
	gradeTests    = "testdata/grade/tests"
)

func grade(t *testing.T, opts GradeOptions) (stdout string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = RunGrade(context.Background(), opts, realDeps(), &out, &errOut)
	if code == 2 {
		t.Fatalf("usage error: %s", errOut.String())
	}
	return out.String(), code
}

func gradeJSON(t *testing.T, opts GradeOptions) (GradeReport, int) {
	t.Helper()
	out, code := grade(t, opts)
	var r GradeReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("bad JSON: %v\n%s", err, out)
	}
	return r, code
}

// onlyOK is a programs directory holding just the correct submission.
func onlyOK(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(gradePrograms, "ok.s"))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(writeSource(t, "ok.s", string(src)))
}

func TestRunGradeFolder(t *testing.T) {
	r, code := gradeJSON(t, GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests})
	if code != 1 || r.Schema != 1 || r.TotalPrograms != 3 || r.PassedPrograms != 1 {
		t.Fatalf("exit %d, %+v", code, r)
	}
	broken, ok, wrong := r.Programs[0], r.Programs[1], r.Programs[2]
	if broken.File != "broken.s" || ok.File != "ok.s" || wrong.File != "wrong.asm" || wrong.Assembler != "nasm" {
		t.Fatalf("order: %+v", r.Programs)
	}
	if !ok.BuildOK || ok.Passed != 2 || wrong.Passed != 1 {
		t.Fatalf("ok %+v\nwrong %+v", ok, wrong)
	}
	if got := wrong.Cases[0]; got.Name != "double" || got.Diff != `stdout line 1: expected "42", got "43"` {
		t.Fatalf("wrong case: %+v", got)
	}
}

func TestRunGradeContinuesAfterBuildFailure(t *testing.T) {
	r, _ := gradeJSON(t, GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests})
	broken := r.Programs[0]
	if broken.BuildOK || broken.BuildLog == "" || broken.Total != 2 || broken.Passed != 0 || broken.Cases == nil || len(broken.Cases) != 0 {
		t.Fatalf("broken: %+v", broken)
	}
	if !r.Programs[1].BuildOK || len(r.Programs[2].Cases) != 2 {
		t.Fatalf("later programs not graded: %+v", r.Programs)
	}
}

func TestRunGradeAllPassExitsZero(t *testing.T) {
	if _, code := gradeJSON(t, GradeOptions{ProgramsDir: onlyOK(t), TestsDir: gradeTests}); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestRunGradeTextFormat(t *testing.T) {
	out, code := grade(t, GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests, Format: "text"})
	for _, want := range []string{"broken.s  BUILD FAILED\n  ", "ok.s  2/2  PASS\n  PASS double (", "wrong.asm  1/2  FAIL\n  FAIL double: stdout line 1: "} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if code != 1 || !strings.HasSuffix(out, "\n1/3 programs passed\n") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestRunGradeDumpAddsFinalState(t *testing.T) {
	opts := GradeOptions{ProgramsDir: onlyOK(t), TestsDir: gradeTests, Dump: true}
	r, code := gradeJSON(t, opts)
	if code != 0 {
		t.Fatalf("exit %d, %+v", code, r)
	}
	for i, want := range map[int]uint64{0: 0, 1: 3} {
		c := r.Programs[0].Cases[i]
		if c.Final == nil || c.FinalError != "" || c.Final.StopReason != "syscall-entry" || uint64(reg(t, *c.Final, "rdi")) != want {
			t.Fatalf("case %s: %+v", c.Name, c)
		}
	}
	opts.Format = "text"
	if out, _ := grade(t, opts); !strings.Contains(out, "\n    assembler: gas\n") {
		t.Fatalf("no indented dump:\n%s", out)
	}
}

func TestRunGradeReportRoundTrips(t *testing.T) {
	out, _ := grade(t, GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests})
	var r GradeReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	var again bytes.Buffer
	if err := writeJSON(&again, r); err != nil || again.String() != out {
		t.Fatalf("differs: %v\n%s\n%s", err, out, again.String())
	}
}

func TestRunGradeUsageErrors(t *testing.T) {
	cases := map[string]GradeOptions{
		"missing programs": {ProgramsDir: "testdata/nope", TestsDir: gradeTests},
		"empty programs":   {ProgramsDir: t.TempDir(), TestsDir: gradeTests},
		"no programs dir":  {TestsDir: gradeTests},
		"no tests dir":     {ProgramsDir: gradePrograms},
		"no testcases":     {ProgramsDir: gradePrograms, TestsDir: t.TempDir()},
		"format":           {ProgramsDir: gradePrograms, TestsDir: gradeTests, Format: "xml"},
		"mem-len":          {ProgramsDir: gradePrograms, TestsDir: gradeTests, MemLen: -1},
		"mem-len max":      {ProgramsDir: gradePrograms, TestsDir: gradeTests, MemLen: 4097},
		"assembler":        {ProgramsDir: gradePrograms, TestsDir: gradeTests, Assembler: "masm"},
	}
	for name, opts := range cases {
		var out, errOut bytes.Buffer
		if code := RunGrade(context.Background(), opts, realDeps(), &out, &errOut); code != 2 || out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, out.String(), errOut.String())
		}
	}
	noEngine := realDeps()
	noEngine.Engine = nil
	var out, errOut bytes.Buffer
	if code := RunGrade(context.Background(), GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests, Dump: true}, noEngine, &out, &errOut); code != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), "debugger") {
		t.Errorf("dump without debugger: exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestRunGradeCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, errOut bytes.Buffer
	code := RunGrade(ctx, GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests}, realDeps(), &out, &errOut)
	if code != 2 || out.Len() != 0 || !strings.Contains(errOut.String(), "context canceled") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestRunGradeListsEverySubmission(t *testing.T) {
	dir := onlyOK(t)
	target, err := filepath.Abs(filepath.Join(gradePrograms, "ok.s"))
	if err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"link.s": target, "gone.s": filepath.Join(dir, "nope")} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "UPPER.ASM"), []byte("bogus rax\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.s"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := RunGrade(t.Context(), GradeOptions{ProgramsDir: dir, TestsDir: gradeTests, Format: "text"}, realDeps(), &out, &errOut)
	for _, want := range []string{"UPPER.ASM  BUILD FAILED\n", "gone.s  BUILD FAILED\n", "link.s  2/2  PASS\n", "2/4 programs passed\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	if code != 1 || !strings.Contains(errOut.String(), "skipped folder.s") {
		t.Errorf("exit %d, stderr %q", code, errOut.String())
	}
}

func TestRunGradeTextShowsAssemblerError(t *testing.T) {
	dir := filepath.Dir(writeSource(t, "bad.s", "nop\nfrobnicate %rax\n"))
	out, _ := grade(t, GradeOptions{ProgramsDir: dir, TestsDir: gradeTests, Format: "text"})
	if !strings.Contains(out, "bad.s:2: ") || !strings.Contains(out, "frobnicate") {
		t.Fatalf("no error line in:\n%s", out)
	}
}
