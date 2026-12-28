package toolchain

import (
	"context"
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
