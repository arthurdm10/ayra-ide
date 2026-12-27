package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newImportController returns a controller with a themes folder and one editor
// that has a theme called Mine.
func newImportController(t *testing.T) *Controller {
	t.Helper()
	dir := t.TempDir()
	c := NewController(config.DefaultConfig(), filepath.Join(dir, "config.json"), filepath.Join(dir, "themes"), nil, nil, nil)
	t.Cleanup(c.Close)
	ext := filepath.Join(dir, "extensions", "mine")
	require.NoError(t, os.MkdirAll(ext, 0o755))
	writeTheme(t, filepath.Join(ext, "package.json"), `{"contributes": {"themes": [{"label": "Mine", "uiTheme": "vs-dark", "path": "t.json"}]}}`)
	writeTheme(t, filepath.Join(ext, "t.json"), `{"colors": {"editor.background": "#101010"}, "tokenColors": [{"scope": "comment", "settings": {"foreground": "#202020"}}]}`)
	c.SetVSCodeEditors([]config.VSCodeEditor{{Name: "VS Code", ExtensionDirs: []string{filepath.Dir(ext)}}})
	return c
}

func writeTheme(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func waitImport(t *testing.T, c *Controller) ThemeImportState {
	t.Helper()
	require.Eventually(t, func() bool { return !c.Snapshot().ThemeImport.Busy }, 5*time.Second, time.Millisecond)
	return c.Snapshot().ThemeImport
}

func scanned(t *testing.T, c *Controller) config.VSCodeTheme {
	t.Helper()
	c.ScanVSCodeThemes()
	st := waitImport(t, c)
	require.Len(t, st.Themes, 1)
	return st.Themes[0]
}

func TestScanVSCodeThemesPublishes(t *testing.T) {
	c := newImportController(t)
	c.ScanVSCodeThemes()
	st := waitImport(t, c)
	require.Len(t, st.Themes, 1)
	assert.Equal(t, "Mine", st.Themes[0].Name)
	assert.Empty(t, st.Themes[0].Replaces)
	assert.Equal(t, -1, st.Opened)

	c.ImportVSCodeTheme(st.Themes[0], false)
	waitImport(t, c)
	c.ScanVSCodeThemes()
	again := waitImport(t, c)
	require.Len(t, again.Themes, 1)
	assert.Equal(t, "Mine", again.Themes[0].Replaces)
	assert.Greater(t, again.Version, st.Version)
}

func TestScanVSCodeThemesDropsStale(t *testing.T) {
	c := newImportController(t)
	c.ScanVSCodeThemes()
	c.SetVSCodeEditors(nil)
	c.ScanVSCodeThemes()
	waitImport(t, c)
	c.wg.Wait()
	assert.Empty(t, c.Snapshot().ThemeImport.Themes, "the first scan must not replace the second")
}

func TestOpenVSCodeThemeAppends(t *testing.T) {
	c := newImportController(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeTheme(t, filepath.Join(home, "file.json"), `{"name": "From File", "colors": {}}`)

	c.ScanVSCodeThemes()
	c.OpenVSCodeTheme("~/file.json") // while the scan may still be running
	st := waitImport(t, c)
	require.Len(t, st.Themes, 2)
	assert.Equal(t, "From File", st.Themes[st.Opened].Name)

	c.OpenVSCodeTheme(filepath.Join(home, "missing.json"))
	st = waitImport(t, c)
	assert.Contains(t, st.Err, "missing.json")
	assert.Len(t, st.Themes, 2)

	c.ScanVSCodeThemes()
	st = waitImport(t, c)
	assert.Len(t, st.Themes, 1, "a new scan starts over")
	assert.Empty(t, st.Err)
	assert.Equal(t, -1, st.Opened)
}

func TestImportVSCodeThemeActivates(t *testing.T) {
	c := newImportController(t)
	th := scanned(t, c)
	require.NotEqual(t, th.Original.Comment, th.Improved.Comment)

	c.ImportVSCodeTheme(th, true)
	st := waitImport(t, c)
	assert.Equal(t, uint64(1), st.Saved)
	assert.Empty(t, st.Err)
	cfg := c.Snapshot().Config
	assert.Equal(t, "vscode-mine", cfg.Theme)
	p, warnings := config.ResolvePalette(cfg, c.ThemesDir())
	assert.Empty(t, warnings)
	assert.Equal(t, th.Improved.Comment, p.Comment)
}

func TestImportVSCodeThemeOverActive(t *testing.T) {
	c := newImportController(t)
	th := scanned(t, c)
	c.ImportVSCodeTheme(th, false)
	waitImport(t, c)
	before := c.Snapshot()

	c.ImportVSCodeTheme(th, true)
	waitImport(t, c)
	after := c.Snapshot()
	assert.Greater(t, after.ConfigVersion, before.ConfigVersion, "the window resolves the theme again")
	p, _ := config.ResolvePalette(after.Config, c.ThemesDir())
	assert.Equal(t, th.Improved.Comment, p.Comment)
}

func TestImportVSCodeThemeFailure(t *testing.T) {
	c := newImportController(t)
	th := scanned(t, c)
	writeTheme(t, c.ThemesDir(), "a file where the folder should be")
	before := c.Snapshot().Config.Theme

	c.ImportVSCodeTheme(th, false)
	st := waitImport(t, c)
	assert.NotEmpty(t, st.Err)
	assert.Zero(t, st.Saved)
	assert.Equal(t, before, c.Snapshot().Config.Theme)
}

func TestThemeImportAfterClose(t *testing.T) {
	c := newImportController(t)
	c.Close()
	c.ScanVSCodeThemes()
	c.OpenVSCodeTheme("x.json")
	c.ImportVSCodeTheme(config.VSCodeTheme{Name: "X"}, false)
	st := c.Snapshot().ThemeImport
	assert.False(t, st.Busy)
	assert.Zero(t, st.Saved)
}
