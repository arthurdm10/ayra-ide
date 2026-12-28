package toolchain

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
