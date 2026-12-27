package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// addExtension installs an extension with one theme, whose editor background is
// bg, under dir.
func addExtension(t *testing.T, dir, folder, label, bg string) {
	t.Helper()
	addFiles(t, filepath.Join(dir, folder), map[string]string{
		"package.json":  fmt.Sprintf(`{"contributes": {"themes": [{"label": %q, "uiTheme": "vs-dark", "path": "./themes/t.json"}]}}`, label),
		"themes/t.json": fmt.Sprintf(`{"colors": {"editor.background": %q}}`, bg),
	})
}

// fakeEditor returns an editor with an empty extension folder that uses the
// theme named inUse.
func fakeEditor(t *testing.T, name, inUse string) VSCodeEditor {
	t.Helper()
	dir := writeFiles(t, map[string]string{
		"settings.json": fmt.Sprintf("{\n// theme\n\"workbench.colorTheme\": %q,\n}", inUse),
	})
	ext := filepath.Join(dir, "extensions")
	require.NoError(t, os.Mkdir(ext, 0o755))
	return VSCodeEditor{Name: name, ExtensionDirs: []string{ext}, SettingsPath: filepath.Join(dir, "settings.json")}
}

func themeNames(themes []VSCodeTheme) []string {
	var out []string
	for _, th := range themes {
		out = append(out, th.Name)
	}
	return out
}

func TestScanVSCodeThemesInUseByID(t *testing.T) {
	t.Parallel()
	ed := fakeEditor(t, "VS Code", "Dark+")
	addFiles(t, ed.ExtensionDirs[0], map[string]string{
		"defaults/package.json":     `{"contributes": {"themes": [{"id": "Dark+", "label": "%k%", "uiTheme": "vs-dark", "path": "./t.json"}]}}`,
		"defaults/package.nls.json": `{"k": "Dark Plus", "other": {"message": "x"}}`,
		"defaults/t.json":           `{"colors": {}}`,
	})
	themes, skipped := ScanVSCodeThemes(t.Context(), []VSCodeEditor{ed})
	require.Len(t, themes, 1)
	assert.Zero(t, skipped)
	assert.Equal(t, "Dark Plus", themes[0].Name)
	assert.Equal(t, []string{"VS Code"}, themes[0].Editors)
	assert.Equal(t, []string{"VS Code"}, themes[0].InUse)
	assert.Equal(t, "#1e1e1e", themes[0].Original.TokenHex("editor_bg"))
	assert.Empty(t, ContrastIssues(themes[0].Improved))
}

func TestScanVSCodeThemesInUseByLabel(t *testing.T) {
	t.Parallel()
	ed := fakeEditor(t, "Cursor", "Mine")
	addExtension(t, ed.ExtensionDirs[0], "a", "Mine", "#111111")
	themes, _ := ScanVSCodeThemes(t.Context(), []VSCodeEditor{ed})
	require.Len(t, themes, 1)
	assert.Equal(t, []string{"Cursor"}, themes[0].InUse)
}

func TestScanVSCodeThemesOrder(t *testing.T) {
	t.Parallel()
	one, two := fakeEditor(t, "One", "Zed"), fakeEditor(t, "Two", "Beta")
	addExtension(t, one.ExtensionDirs[0], "z", "Zed", "#111111")
	addExtension(t, one.ExtensionDirs[0], "b", "alpha", "#121212")
	addExtension(t, one.ExtensionDirs[0], "c", "Gamma", "#131313")
	addExtension(t, two.ExtensionDirs[0], "b", "Beta", "#141414")
	themes, _ := ScanVSCodeThemes(t.Context(), []VSCodeEditor{one, two})
	assert.Equal(t, []string{"Zed", "Beta", "alpha", "Gamma"}, themeNames(themes))
}

func TestScanVSCodeThemesMergesDuplicates(t *testing.T) {
	t.Parallel()
	one, two := fakeEditor(t, "One", ""), fakeEditor(t, "Two", "Same")
	addExtension(t, one.ExtensionDirs[0], "x-1.0", "Same", "#111111")
	addExtension(t, one.ExtensionDirs[0], "x-1.1", "Same", "#111111")
	addExtension(t, two.ExtensionDirs[0], "x", "Same", "#111111")
	themes, _ := ScanVSCodeThemes(t.Context(), []VSCodeEditor{one, two})
	require.Len(t, themes, 1)
	assert.Equal(t, []string{"One", "Two"}, themes[0].Editors)
	assert.Equal(t, []string{"Two"}, themes[0].InUse)
}

func TestScanVSCodeThemesKeepsDifferentVersions(t *testing.T) {
	t.Parallel()
	one, two := fakeEditor(t, "One", ""), fakeEditor(t, "Two", "")
	addExtension(t, one.ExtensionDirs[0], "x", "Same", "#111111")
	addExtension(t, two.ExtensionDirs[0], "x", "Same", "#222222")
	themes, _ := ScanVSCodeThemes(t.Context(), []VSCodeEditor{one, two})
	assert.Len(t, themes, 2)
}

func TestScanVSCodeThemesSkips(t *testing.T) {
	t.Parallel()
	ed := fakeEditor(t, "One", "")
	dir := ed.ExtensionDirs[0]
	addExtension(t, dir, "good", "Good", "#111111")
	addExtension(t, dir, "old", "Old", "#121212")
	addExtension(t, dir, "kept", "Kept", "#131313")
	addFiles(t, dir, map[string]string{
		".obsolete":           `{"old": true, "kept": false}`,
		"broken/package.json": `{"contributes": {"themes": [{"label": "Broken", "path": "t.json"}]}}`,
		"broken/t.json":       `{`,
		"bad/package.json":    `{`,
		"none/package.json":   `{"name": "no themes"}`,
		"extensions.json":     `[]`,
	})
	ed.ExtensionDirs = append(ed.ExtensionDirs, filepath.Join(dir, "missing"))
	themes, skipped := ScanVSCodeThemes(t.Context(), []VSCodeEditor{ed, {Name: "Absent", SettingsPath: filepath.Join(dir, "none.json")}})
	assert.Equal(t, []string{"Good", "Kept"}, themeNames(themes))
	assert.Equal(t, 1, skipped)
}

func TestScanVSCodeThemesSymlinkedExtension(t *testing.T) {
	t.Parallel()
	ed, store := fakeEditor(t, "One", ""), t.TempDir()
	addExtension(t, store, "real", "Linked", "#111111")
	require.NoError(t, os.Symlink(filepath.Join(store, "real"), filepath.Join(ed.ExtensionDirs[0], "link")))
	themes, _ := ScanVSCodeThemes(t.Context(), []VSCodeEditor{ed})
	assert.Equal(t, []string{"Linked"}, themeNames(themes))
}

func TestScanVSCodeThemesCanceled(t *testing.T) {
	t.Parallel()
	ed := fakeEditor(t, "One", "")
	addExtension(t, ed.ExtensionDirs[0], "a", "A", "#111111")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	themes, _ := ScanVSCodeThemes(ctx, []VSCodeEditor{ed})
	assert.Empty(t, themes)
}

func TestOpenVSCodeTheme(t *testing.T) {
	t.Parallel()
	dir := writeFiles(t, map[string]string{
		"named.json":               `{"name": "Named", "include": "./night-color-theme.json"}`,
		"night-color-theme.json":   `{"type": "light", "colors": {"editor.background": "#fafafa"}}`,
		"plain.json":               `{"colors": {}}`,
		"settings-not-a-theme.txt": `hello`,
	})
	for file, name := range map[string]string{"named.json": "Named", "night-color-theme.json": "night", "plain.json": "plain"} {
		th, err := OpenVSCodeTheme(filepath.Join(dir, file))
		require.NoError(t, err, file)
		assert.Equal(t, name, th.Name)
		assert.Equal(t, file == "plain.json", th.Original.Dark, file)
		assert.Empty(t, th.Editors)
	}
	link := filepath.Join(t.TempDir(), "linked.json")
	require.NoError(t, os.Symlink(filepath.Join(dir, "night-color-theme.json"), link))
	th, err := OpenVSCodeTheme(link)
	require.NoError(t, err, "a symlink from a dotfiles setup")
	assert.Equal(t, "linked", th.Name)
	for _, file := range []string{"missing.json", "settings-not-a-theme.txt", ""} {
		_, err := OpenVSCodeTheme(filepath.Join(dir, file))
		assert.Error(t, err, file)
	}
}
