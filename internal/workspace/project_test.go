package workspace

import (
	"os"
	"path/filepath"
	"strings"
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

// A project file that cannot be read may have said disable_ai, so it locks AI.
func TestLoadProjectConfigUnreadableDisablesAI(t *testing.T) {
	write := func(content string) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
		}
	}
	tests := []struct {
		name    string
		create  func(t *testing.T, path string)
		wantErr bool
	}{
		{"malformed", write(`{"disable_ai": true`), false},
		{"wrong type", write(`{"disable_ai": "yes"}`), false},
		{"empty", write(""), false},
		{"oversized", write(strings.Repeat(" ", maxProjectConfigBytes+1)), true},
		{"directory", func(t *testing.T, path string) { require.NoError(t, os.Mkdir(path, 0o755)) }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.create(t, filepath.Join(root, ProjectFileName))
			cfg, warnings, err := LoadProjectConfig(root)
			assert.Equal(t, tt.wantErr, err != nil)
			assert.Equal(t, !tt.wantErr, len(warnings) > 0)
			assert.Equal(t, ProjectConfig{DisableAI: true, Unreadable: true}, cfg)
		})
	}

	cfg, _, err := LoadProjectConfig(t.TempDir())
	require.NoError(t, err)
	assert.Equal(t, ProjectConfig{}, cfg, "a missing file locks nothing")

	m := NewManager()
	root := t.TempDir()
	write("{")(t, filepath.Join(root, ProjectFileName))
	_, err = m.OpenFolder(root)
	require.NoError(t, err)
	assert.True(t, m.Project().DisableAI)
	assert.True(t, m.Project().Unreadable)
}
