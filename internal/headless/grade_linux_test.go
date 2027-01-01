package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	gradePrograms = "testdata/grade/programs"
	gradeTests    = "testdata/grade/tests"
)

func grade(t *testing.T, opts GradeOptions) (stdout string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = RunGrade(context.Background(), opts, realDeps(), &out, &errOut)
	require.NotEqual(t, 2, code, "usage error: %s", errOut.String())
	return out.String(), code
}

func gradeJSON(t *testing.T, opts GradeOptions) (GradeReport, int) {
	t.Helper()
	out, code := grade(t, opts)
	var r GradeReport
	err := json.Unmarshal([]byte(out), &r)
	require.NoError(t, err, "bad JSON: %v\n%s", err, out)
	return r, code
}

// onlyOK is a programs directory holding just the correct submission.
func onlyOK(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(gradePrograms, "ok.s"))
	require.NoError(t, err)
	return filepath.Dir(writeSource(t, "ok.s", string(src)))
}

func TestRunGradeFolder(t *testing.T) {
	r, code := gradeJSON(t, GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests})
	require.Equal(t, 1, code)
	require.Equal(t, 1, r.Schema)
	require.Equal(t, 3, r.TotalPrograms)
	require.Equal(t, 1, r.PassedPrograms)
	broken, ok, wrong := r.Programs[0], r.Programs[1], r.Programs[2]
	require.Equal(t, "broken.s", broken.File, "order: %+v", r.Programs)
	require.Equal(t, "ok.s", ok.File, "order: %+v", r.Programs)
	require.Equal(t, "wrong.asm", wrong.File, "order: %+v", r.Programs)
	require.Equal(t, "nasm", wrong.Assembler, "order: %+v", r.Programs)
	require.True(t, ok.BuildOK, "ok %+v\nwrong %+v", ok, wrong)
	require.Equal(t, 2, ok.Passed, "ok %+v\nwrong %+v", ok, wrong)
	require.Equal(t, 1, wrong.Passed, "ok %+v\nwrong %+v", ok, wrong)
	got := wrong.Cases[0]
	require.Equal(t, "double", got.Name, "wrong case")
	require.Equal(t, `stdout line 1: expected "42", got "43"`, got.Diff, "wrong case")
}

func TestRunGradeContinuesAfterBuildFailure(t *testing.T) {
	r, _ := gradeJSON(t, GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests})
	broken := r.Programs[0]
	require.False(t, broken.BuildOK, "broken: %+v", broken)
	require.NotEmpty(t, broken.BuildLog, "broken: %+v", broken)
	require.Equal(t, 2, broken.Total, "broken: %+v", broken)
	require.Equal(t, 0, broken.Passed, "broken: %+v", broken)
	require.NotNil(t, broken.Cases, "broken: %+v", broken)
	require.Empty(t, broken.Cases, "broken: %+v", broken)
	require.True(t, r.Programs[1].BuildOK, "later programs not graded: %+v", r.Programs)
	require.Len(t, r.Programs[2].Cases, 2, "later programs not graded: %+v", r.Programs)
}

func TestRunGradeAllPassExitsZero(t *testing.T) {
	_, code := gradeJSON(t, GradeOptions{ProgramsDir: onlyOK(t), TestsDir: gradeTests})
	require.Equal(t, 0, code, "exit")
}

func TestRunGradeTextFormat(t *testing.T) {
	out, code := grade(t, GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests, Format: "text"})
	for _, want := range []string{"broken.s  BUILD FAILED\n  ", "ok.s  2/2  PASS\n  PASS double (", "wrong.asm  1/2  FAIL\n  FAIL double: stdout line 1: "} {
		assert.Contains(t, out, want, "missing %q in:\n%s", want, out)
	}
	require.Equal(t, 1, code, "exit %d:\n%s", code, out)
	require.True(t, strings.HasSuffix(out, "\n1/3 programs passed\n"), "exit %d:\n%s", code, out)
}

func TestRunGradeDumpAddsFinalState(t *testing.T) {
	opts := GradeOptions{ProgramsDir: onlyOK(t), TestsDir: gradeTests, Dump: true}
	r, code := gradeJSON(t, opts)
	require.Equal(t, 0, code, "exit %d, %+v", code, r)
	for i, want := range map[int]uint64{0: 0, 1: 3} {
		c := r.Programs[0].Cases[i]
		require.NotNil(t, c.Final, "case %s", c.Name)
		require.Empty(t, c.FinalError, "case %s", c.Name)
		require.Equal(t, "syscall-entry", c.Final.StopReason, "case %s", c.Name)
		require.Equal(t, want, uint64(reg(t, *c.Final, "rdi")), "case %s", c.Name)
	}
	opts.Format = "text"
	out, _ := grade(t, opts)
	require.Contains(t, out, "\n    assembler: gas\n", "no indented dump")
}

func TestRunGradeReportRoundTrips(t *testing.T) {
	out, _ := grade(t, GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests})
	var r GradeReport
	require.NoError(t, json.Unmarshal([]byte(out), &r))
	var again bytes.Buffer
	require.NoError(t, writeJSON(&again, r))
	require.Equal(t, out, again.String())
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
		code := RunGrade(context.Background(), opts, realDeps(), &out, &errOut)
		assert.Equal(t, 2, code, "%s: stderr %q", name, errOut.String())
		assert.Empty(t, out.String(), name)
		assert.NotEmpty(t, errOut.String(), name)
	}
	noEngine := realDeps()
	noEngine.Engine = nil
	var out, errOut bytes.Buffer
	code := RunGrade(context.Background(), GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests, Dump: true}, noEngine, &out, &errOut)
	assert.Equal(t, 2, code, "dump without debugger: stderr %q", errOut.String())
	assert.Empty(t, out.String(), "dump without debugger")
	assert.Contains(t, errOut.String(), "debugger", "dump without debugger")
}

func TestRunGradeCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, errOut bytes.Buffer
	code := RunGrade(ctx, GradeOptions{ProgramsDir: gradePrograms, TestsDir: gradeTests}, realDeps(), &out, &errOut)
	require.Equal(t, 2, code, "stderr %q", errOut.String())
	require.Empty(t, out.String())
	require.Contains(t, errOut.String(), "context canceled")
}

func TestRunGradeListsEverySubmission(t *testing.T) {
	dir := onlyOK(t)
	target, err := filepath.Abs(filepath.Join(gradePrograms, "ok.s"))
	require.NoError(t, err)
	for name, to := range map[string]string{"link.s": target, "gone.s": filepath.Join(dir, "nope")} {
		require.NoError(t, os.Symlink(to, filepath.Join(dir, name)))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "UPPER.ASM"), []byte("bogus rax\n"), 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "folder.s"), 0o755))
	var out, errOut bytes.Buffer
	code := RunGrade(t.Context(), GradeOptions{ProgramsDir: dir, TestsDir: gradeTests, Format: "text"}, realDeps(), &out, &errOut)
	for _, want := range []string{"UPPER.ASM  BUILD FAILED\n", "gone.s  BUILD FAILED\n", "link.s  2/2  PASS\n", "2/4 programs passed\n"} {
		assert.Contains(t, out.String(), want)
	}
	if assert.Equal(t, 1, code) {
		assert.Contains(t, errOut.String(), "skipped folder.s")
	}
}

func TestRunGradeTextShowsAssemblerError(t *testing.T) {
	dir := filepath.Dir(writeSource(t, "bad.s", "nop\nfrobnicate %rax\n"))
	out, _ := grade(t, GradeOptions{ProgramsDir: dir, TestsDir: gradeTests, Format: "text"})
	require.Contains(t, out, "bad.s:2: ", "no error line")
	require.Contains(t, out, "frobnicate", "no error line")
}

// Boot code must not run as a Linux program.
func TestMachineProjectIsRefused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "boot.s")
	require.NoError(t, os.WriteFile(path, []byte("hlt\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".ayra.json"), []byte(`{"machine": "boot-sector"}`), 0o600))
	var out, errOut bytes.Buffer
	code := RunSnapshot(t.Context(), SnapshotOptions{Path: path, Assembler: "gas"}, realDeps(), &out, &errOut)
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, errOut.String(), "--headless: only for Linux programs")
	errOut.Reset()
	code = RunGrade(t.Context(), GradeOptions{ProgramsDir: dir, TestsDir: dir}, realDeps(), &out, &errOut)
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, errOut.String(), "--grade: only for Linux programs")
	assert.Empty(t, out.String())
}
