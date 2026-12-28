package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDoctorReportsBrokenTool: a tool found on PATH whose version command
// fails is reported with its error, not as missing.
func TestDoctorReportsBrokenTool(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "nasm"), []byte("#!/bin/sh\nexit 1\n"), 0o755))
	t.Setenv("PATH", dir)

	var out strings.Builder
	require.Equal(t, 1, runDoctor(&out), "exit code")
	got := out.String()
	want := "BROKEN  nasm  " + filepath.Join(dir, "nasm") + ": nasm -v: exit status 1\n"
	assert.Contains(t, got, want, "output %q lacks %q", got, want)
	assert.Contains(t, got, "MISSING as  install as and make sure it is on PATH\n", "output %q lacks the MISSING line for as", got)
	assert.Contains(t, got, "MISSING objdump  install binutils and make sure it is on PATH\n", "output %q does not name the package of objdump", got)
}

// TestDoctorOptionalToolDoesNotFail: one feature each needs clang and rr, so
// their absence is reported without failing the check.
func TestDoctorOptionalToolDoesNotFail(t *testing.T) {
	dir := t.TempDir()
	for _, tool := range []string{"as", "ld", "objdump", "gcc", "gdb", "nasm"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\necho "+tool+" 99\n"), 0o755))
	}
	t.Setenv("PATH", dir)

	var out strings.Builder
	code := runDoctor(&out)
	require.Zero(t, code, "exit code: %s", out.String())
	for _, want := range []string{
		"opt     clang  not installed (needed only for the Clang assembler)\n",
		"opt     rr  not installed (needed only for Record and Replay)\n",
		"opt     claude  not installed (needed only for AI Explain through Claude Code)\n",
		"opt     codex  not installed (needed only for AI Explain through Codex)\n",
	} {
		assert.Contains(t, out.String(), want)
	}
}
