package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProjectConfigDisableAI(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, ProjectFileName), []byte(`{"disable_ai": true}`), 0o600))
	cfg, _, err := LoadProjectConfig(root)
	require.NoError(t, err)
	assert.True(t, cfg.DisableAI)
}
