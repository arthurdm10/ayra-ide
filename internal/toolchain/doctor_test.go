package toolchain

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckToolMissing(t *testing.T) {
	st := checkTool(context.Background(), "ayra-ide-no-such-tool", "--version")
	require.Error(t, st.Err)
	require.Empty(t, st.Path)
}

func TestCheckToolFound(t *testing.T) {
	st := checkTool(context.Background(), "go", "version")
	require.NoError(t, st.Err, "got %+v, want Version starting with %q", st, "go version")
	require.True(t, strings.HasPrefix(st.Version, "go version"), "got %+v, want Version starting with %q", st, "go version")
}

func TestCheckToolHidesKeyAndDirectory(t *testing.T) {
	here, err := os.Getwd()
	require.NoError(t, err)
	dir := t.TempDir()
	record := filepath.Join(t.TempDir(), "record")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"),
		[]byte("#!/bin/sh\n{ pwd; tr '\\0' '\\n' < /proc/$$/environ; } > '"+record+"'\necho 1.0\n"), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AYRA_AI_API_KEY", "sk-secret")
	t.Setenv("OLDPWD", here)

	st := checkTool(t.Context(), "claude", "--version")
	require.NoError(t, st.Err)
	got, err := os.ReadFile(record)
	require.NoError(t, err)
	assert.NotContains(t, string(got), "AYRA_AI_API_KEY")
	assert.NotContains(t, string(got), "OLDPWD=")
	assert.NotContains(t, string(got), here)
}

func TestCheckToolRelativePath(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bin", "claude"), []byte("#!/bin/sh\necho 1.0\n"), 0o755))
	t.Chdir(dir)
	t.Setenv("PATH", "bin")

	st := checkTool(t.Context(), "claude", "--version")
	require.ErrorIs(t, st.Err, exec.ErrDot)
	assert.NotEmpty(t, st.Path, "reported as found but broken, not as missing")

	t.Setenv("GODEBUG", "execerrdot=0")
	st = checkTool(t.Context(), "claude", "--version")
	require.NoError(t, st.Err)
	assert.Equal(t, filepath.Join(dir, "bin", "claude"), st.Path)
}

func TestDoctorOrder(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // the order needs no tool, and a test must not start an AI CLI
	var names, optional []string
	for _, st := range Doctor(context.Background()) {
		names = append(names, st.Name)
		if st.OptionalFor != "" {
			optional = append(optional, st.Name)
		}
	}
	want := []string{"as", "ld", "objdump", "gcc", "gdb", "nasm", "clang", "rr", "claude", "codex"}
	require.True(t, slices.Equal(names, want), "names = %v, want %v", names, want)
	require.Equal(t, []string{"clang", "rr", "claude", "codex"}, optional, "optional = %v, want clang, rr, claude and codex", optional)
}

func TestStatusWord(t *testing.T) {
	tests := []struct {
		name, version, want string
	}{
		{"gdb", "GNU gdb (GDB) 18.1", "ok"},
		{"gdb", "GNU gdb (Ubuntu 10.2-0ubuntu1) 10.2", "warn"},
		{"gdb", "GNU gdb (GDB) 12.0", "ok"},
		{"gdb", "gdb of unknown vintage", "ok"},
		{"as", "GNU assembler 2.4", "ok"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, StatusWord(ToolStatus{Name: tt.name, Version: tt.version}), "StatusWord(%s %q)", tt.name, tt.version)
	}
}
