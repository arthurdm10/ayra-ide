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
}
