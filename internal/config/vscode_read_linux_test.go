package config

import (
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadVSCodeThemeRejectsFIFO(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, "t.json"), 0o600))
	_, err := readTheme(t, dir, "t.json") // blocks when it opens the pipe
	assert.Error(t, err)
}
