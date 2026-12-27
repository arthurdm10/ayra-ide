package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVSCodeThemeID(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"Tokyo Night":    "vscode-tokyo-night",
		"Dark+":          "vscode-darkplus",
		"Noctokai Nácar": "vscode-noctokai-n-car",
		"../x":           "vscode-x",
		"  A (B) ":       "vscode-a-b",
	} {
		assert.Equal(t, want, VSCodeThemeID(name), name)
	}
	assert.Regexp(t, `^vscode-[0-9a-f]{8}$`, VSCodeThemeID("夜"))
	assert.NotEqual(t, VSCodeThemeID("夜"), VSCodeThemeID("朝"))
	long := VSCodeThemeID("a very long theme name that goes on and on and on, far past any limit")
	assert.LessOrEqual(t, len(long), len("vscode-")+56)
	assert.True(t, isSafeThemeID(long))
}

func TestSaveVSCodeThemeRoundTrip(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "themes") // not created yet
	for name, base := range map[string]Palette{`Odd "name" \ 夜`: gruvboxDarkPalette(), "Light+": paperLightPalette()} {
		id, err := SaveVSCodeTheme(dir, name, base)
		require.NoError(t, err)
		cfg := DefaultConfig()
		cfg.Theme = id
		got, warnings := ResolvePalette(cfg, dir)
		assert.Empty(t, warnings)
		want := base
		want.ID, want.Name = id, name
		assert.Equal(t, want, got)
		assert.Equal(t, name, SavedThemeName(id, dir))
	}
	assert.Empty(t, SavedThemeName("vscode-other", dir))
	addFiles(t, dir, map[string]string{"vscode-broken.json": "{ edited by hand"})
	assert.Equal(t, "vscode-broken", SavedThemeName("vscode-broken", dir), "importing would overwrite it")
	assert.Empty(t, SavedThemeName("vscode-other", ""))
}

func TestSaveVSCodeThemeErrors(t *testing.T) {
	t.Parallel()
	_, err := SaveVSCodeTheme("", "A", tokyoNightPalette())
	require.Error(t, err)
	file := filepath.Join(writeFiles(t, map[string]string{"file": ""}), "file")
	_, err = SaveVSCodeTheme(file, "A", tokyoNightPalette())
	assert.Error(t, err)
}
