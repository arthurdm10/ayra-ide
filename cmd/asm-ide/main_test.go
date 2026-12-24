package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDoctorReportsBrokenTool: a tool found on PATH whose version command
// fails is reported with its error, not as missing.
func TestDoctorReportsBrokenTool(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nasm"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	var out strings.Builder
	if code := runDoctor(&out); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	got := out.String()
	want := "BROKEN  nasm  " + filepath.Join(dir, "nasm") + ": nasm -v: exit status 1\n"
	if !strings.Contains(got, want) {
		t.Errorf("output %q lacks %q", got, want)
	}
	if !strings.Contains(got, "MISSING as  install as and make sure it is on PATH\n") {
		t.Errorf("output %q lacks the MISSING line for as", got)
	}
	if !strings.Contains(got, "MISSING objdump  install binutils and make sure it is on PATH\n") {
		t.Errorf("output %q does not name the package of objdump", got)
	}
}

// TestDoctorOptionalToolDoesNotFail: one feature each needs clang and rr, so
// their absence is reported without failing the check.
func TestDoctorOptionalToolDoesNotFail(t *testing.T) {
	dir := t.TempDir()
	for _, tool := range []string{"as", "ld", "objdump", "gcc", "gdb", "nasm"} {
		if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\necho "+tool+" 99\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)

	var out strings.Builder
	if code := runDoctor(&out); code != 0 {
		t.Fatalf("exit code = %d, want 0: %s", code, out.String())
	}
	for _, want := range []string{
		"opt     clang  not installed (needed only for the Clang assembler)\n",
		"opt     rr  not installed (needed only for Record and Replay)\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q lacks %q", out.String(), want)
		}
	}
}
