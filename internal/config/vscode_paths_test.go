package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDefaultVSCodeEditorsFindInstalled lays out a home folder as the editors do
// on this system and scans the default locations in it.
func TestDefaultVSCodeEditorsFindInstalled(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("AppData", filepath.Join(home, "AppData", "Roaming"))

	addExtension(t, filepath.Join(home, ".vscode", "extensions"), "a", "Code Theme", "#101010")
	addExtension(t, filepath.Join(home, ".vscode-oss", "extensions"), "b", "Oss Theme", "#202020")
	find := func(name string) VSCodeTheme {
		themes, _ := ScanVSCodeThemes(t.Context(), DefaultVSCodeEditors())
		i := slices.IndexFunc(themes, func(th VSCodeTheme) bool { return th.Name == name })
		require.GreaterOrEqual(t, i, 0, "%s not found", name)
		return themes[i]
	}
	assert.Equal(t, []string{"VS Code"}, find("Code Theme").Editors)
	assert.Equal(t, []string{"VS Code OSS"}, find("Oss Theme").Editors, "VSCodium never ran here")

	config, err := os.UserConfigDir()
	require.NoError(t, err)
	addFiles(t, filepath.Join(config, "VSCodium", "User"), map[string]string{
		"settings.json": `{"workbench.colorTheme": "Oss Theme"}`,
	})
	th := find("Oss Theme")
	assert.Equal(t, []string{"VS Code OSS", "VSCodium"}, th.Editors)
	assert.Equal(t, []string{"VSCodium"}, th.InUse)
}
