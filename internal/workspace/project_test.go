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

// An unknown key must not go unnoticed: it may be a misspelled disable_ai.
func TestLoadProjectConfigUnknownKeys(t *testing.T) {
	tests := []struct {
		content string
		unknown string // the key the warning names; "" for no warning
		locked  bool
	}{
		{`{"disableAI": true}`, "disableAI", true},
		{`{"Disable_AI": true}`, "Disable_AI", true},
		{`{"disable-ai": true}`, "disable-ai", true},
		{`{"disableAI": "yes"}`, "disableAI", true},
		{`{"disableAI": false}`, "disableAI", false},
		{`{"disableAI": false, "disable_ai": true}`, "disableAI", true},
		{`{"linker": "lld", "args": ["a"]}`, "linker", false},
		{`{"assembler": "gas", "entry_file": "a.s", "include_paths": ["."], "args": ["a"], "extra_asm_flags": ["-g"],
			"extra_link_flags": ["-s"], "link_libc": true, "tests_dir": "cases", "disable_ai": false}`, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.content, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, ProjectFileName), []byte(tt.content), 0o600))
			cfg, warnings, err := LoadProjectConfig(root)
			require.NoError(t, err)
			assert.Equal(t, tt.locked, cfg.DisableAI)
			assert.False(t, cfg.Unreadable)
			if tt.unknown == "" {
				assert.Empty(t, warnings)
				return
			}
			require.Len(t, warnings, 1)
			assert.Contains(t, warnings[0], `unknown key "`+tt.unknown+`"`)
			assert.Equal(t, tt.locked && !strings.Contains(tt.content, `"disable_ai"`), strings.Contains(warnings[0], "AI Explain"))
		})
	}
}

func TestNormalizeProjectConfigMachine(t *testing.T) {
	tests := []struct {
		name     string
		cfg      ProjectConfig
		machine  string
		linkLibc bool
		warning  string // part of the only warning; "" for none
	}{
		{"none", ProjectConfig{LinkLibc: true}, "", true, ""},
		{"boot sector", ProjectConfig{Machine: " Boot-Sector "}, MachineBootSector, false, ""},
		{"kernel", ProjectConfig{Machine: "kernel"}, MachineKernel, false, ""},
		{"unknown", ProjectConfig{Machine: "uefi", LinkLibc: true}, "", true, `unsupported machine "uefi"`},
		{"libc", ProjectConfig{Machine: "kernel", LinkLibc: true}, MachineKernel, false, "link_libc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, warnings := NormalizeProjectConfig(t.TempDir(), tt.cfg)
			assert.Equal(t, tt.machine, got.Machine)
			assert.Equal(t, tt.linkLibc, got.LinkLibc)
			if tt.warning == "" {
				assert.Empty(t, warnings)
				return
			}
			require.Len(t, warnings, 1)
			assert.Contains(t, warnings[0], tt.warning)
		})
	}
}
