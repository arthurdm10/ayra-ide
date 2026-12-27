package panels

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/filedialog"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	faintTheme = `{"colors": {"editor.background": "#101010", "editor.foreground": "#ffffff"},
		"tokenColors": [{"scope": "comment", "settings": {"foreground": "#202020"}}]}`
	clearTheme = `{"colors": {"editor.background": "#000000", "editor.foreground": "#ffffff", "editorLineNumber.foreground": "#ffffff",
		"descriptionForeground": "#ffffff", "textLink.foreground": "#ffffff", "testing.iconPassed": "#ffffff",
		"editorWarning.foreground": "#ffffff", "editorError.foreground": "#ffffff", "editor.selectionBackground": "#ffffff20",
		"editor.stackFrameHighlightBackground": "#ffffff20"},
		"tokenColors": [{"settings": {"foreground": "#ffffff"}}]}`
)

// importShell returns a shell whose VS Code has the themes Clear and Faint, the
// latter hard to read and in use.
func importShell(t *testing.T, mutate func(*config.Config)) *testShell {
	t.Helper()
	dir := t.TempDir()
	ts := newTestShellWithThemes(t, filepath.Join(dir, "themes"), mutate)
	ext := filepath.Join(dir, "extensions")
	for name, theme := range map[string]string{"Faint": faintTheme, "Clear": clearTheme} {
		require.NoError(t, os.MkdirAll(filepath.Join(ext, name), 0o755))
		write(t, filepath.Join(ext, name, "package.json"),
			fmt.Sprintf(`{"contributes": {"themes": [{"label": %q, "uiTheme": "vs-dark", "path": "t.json"}]}}`, name))
		write(t, filepath.Join(ext, name, "t.json"), theme)
	}
	write(t, filepath.Join(dir, "settings.json"), `{"workbench.colorTheme": "Faint"}`)
	ts.ctrl.SetVSCodeEditors([]config.VSCodeEditor{{
		Name: "VS Code", ExtensionDirs: []string{ext}, SettingsPath: filepath.Join(dir, "settings.json"),
	}})
	return ts
}

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// openImport opens the dialog from the palette and waits for the scan.
func (ts *testShell) openImport() *themeImportDialog {
	ts.t.Helper()
	ts.command(app.CmdImportVSCodeTheme)
	d := &ts.shell.themeImport
	require.True(ts.t, d.IsOpen(), "the command did not open the dialog")
	ts.waitImport()
	return d
}

func (ts *testShell) waitImport() {
	ts.t.Helper()
	waitUntilTrue(ts.t, "theme import idle", func() bool { return !ts.ctrl.Snapshot().ThemeImport.Busy })
	ts.settle()
}

func (ts *testShell) selectTheme(option string) {
	ts.t.Helper()
	ts.shell.themeImport.theme.Open()
	ts.settle()
	ts.clickLabel(option, 0)
}

func themeFiles(t *testing.T, ts *testShell) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(ts.ctrl.ThemesDir(), "*"))
	require.NoError(t, err)
	return files
}

func TestThemeImportOpensFromSettingsAndPalette(t *testing.T) {
	ts := importShell(t, nil)
	ts.openImport()
	assert.Contains(t, labels(&ts.router), "Import VS Code Theme")
	ts.press(key.NameEscape, 0)

	ts.shell.SetSettingsOpen(true)
	ts.settle()
	ts.clickLabel("Import VS Code Theme…", 0)
	assert.True(t, ts.shell.themeImport.IsOpen())
}

func TestThemeImportPreselectsThemeInUse(t *testing.T) {
	ts := importShell(t, nil)
	ts.openImport()
	l := labels(&ts.router)
	assert.Contains(t, l, "Faint (VS Code) · in use")
	assert.Contains(t, l, "Original")
	assert.Contains(t, l, "Improved contrast")
	assert.Contains(t, l, "Hard to read: Comment")
	assert.Contains(t, l, "OFF", "the original look is the default")
}

func TestThemeImportCancelChangesNothing(t *testing.T) {
	ts := importShell(t, nil)
	before := ts.ctrl.Snapshot().ConfigVersion
	d := ts.openImport()
	ts.clickLabel("Cancel", 0)
	assert.False(t, d.IsOpen(), "after Cancel")
	ts.openImport()
	ts.press(key.NameEscape, 0)
	assert.False(t, d.IsOpen(), "after Escape")
	assert.Equal(t, before, ts.ctrl.Snapshot().ConfigVersion)
	assert.Empty(t, themeFiles(t, ts))
}

func TestThemeImportEscapeOrder(t *testing.T) {
	ts := importShell(t, nil)
	ts.shell.SetSettingsOpen(true)
	ts.settle()
	ts.clickLabel("Import VS Code Theme…", 0)
	ts.waitImport()
	d := &ts.shell.themeImport
	d.theme.Open()
	ts.settle()
	require.True(t, d.theme.IsOpen())

	ts.press(key.NameEscape, 0)
	require.False(t, d.theme.IsOpen())
	require.True(t, d.IsOpen(), "the first Escape closes only the list")
	ts.press(key.NameEscape, 0)
	require.False(t, d.IsOpen())
	require.True(t, ts.shell.settings.Open(), "the second Escape returns to Settings")
	ts.press(key.NameEscape, 0)
	assert.False(t, ts.shell.settings.Open())
}

func TestThemeImportHidesImproveWhenReadable(t *testing.T) {
	ts := importShell(t, nil)
	ts.openImport()
	ts.selectTheme("Clear (VS Code)")
	l := labels(&ts.router)
	assert.Contains(t, l, "All colors are easy to read.")
	assert.Contains(t, l, "Original")
	assert.NotContains(t, l, "Improved contrast")
	assert.NotContains(t, l, "OFF")
}

func TestThemeImportImproved(t *testing.T) {
	ts := importShell(t, nil)
	d := ts.openImport()
	want := ts.ctrl.Snapshot().ThemeImport.Themes[0]
	ts.clickLabel("OFF", 0)
	ts.clickLabel("Import", 0)
	ts.waitImport()
	assert.False(t, d.IsOpen())
	assert.Equal(t, "Faint", ts.shell.th.Palette.Name)
	assert.Equal(t, want.Improved.Comment, ts.shell.th.Palette.Comment)
}

func TestThemeImportListsNewTheme(t *testing.T) {
	ts := importShell(t, nil)
	ts.shell.SetSettingsOpen(true)
	ts.settle()
	ts.clickLabel("Import VS Code Theme…", 0)
	ts.waitImport()
	ts.clickLabel("Import", 0)
	ts.waitImport()
	require.True(t, ts.shell.settings.Open())
	assert.Contains(t, labels(&ts.router), "Faint", "Settings shows the name of the active theme")
	assert.NotContains(t, labels(&ts.router), "vscode-faint")

	ts.clickLabel("Import VS Code Theme…", 0)
	ts.waitImport()
	assert.Contains(t, labels(&ts.router), `Replace "Faint"`)
}

func TestThemeImportShowsError(t *testing.T) {
	ts := importShell(t, nil)
	write(t, ts.ctrl.ThemesDir(), "a file where the folder should be")
	d := ts.openImport()
	ts.clickLabel("Import", 0)
	ts.waitImport()
	assert.True(t, d.IsOpen())
	assert.Contains(t, fmt.Sprint(labels(&ts.router)), "Could not import the theme")
}

func TestThemeImportNotes(t *testing.T) {
	const highContrast = "High Contrast Mode is on, so this theme will not show until you turn it off."
	const overrides = "Your custom colors still apply on top of this theme."
	ts := importShell(t, nil)
	ts.openImport()
	assert.NotContains(t, labels(&ts.router), highContrast)
	assert.NotContains(t, labels(&ts.router), overrides)

	ts = importShell(t, func(c *config.Config) {
		c.Accessibility.HighContrast = true
		c.ThemeOverrides = map[string]string{"accent": "#ffffff"}
	})
	ts.openImport()
	assert.Contains(t, labels(&ts.router), highContrast)
	assert.Contains(t, labels(&ts.router), overrides)
}

func TestThemeImportNothingInstalled(t *testing.T) {
	ts := newTestShellWithThemes(t, t.TempDir(), nil)
	ts.openImport()
	l := labels(&ts.router)
	assert.Contains(t, l, "No VS Code themes found. Open a theme file instead.")
	assert.Contains(t, l, "Open file…")
	assert.NotContains(t, l, "Import")
}

func TestThemeImportKeyboardOnly(t *testing.T) {
	ts := importShell(t, nil)
	d := ts.openImport()
	for i, btn := range []any{&d.btnOpenFile, &d.btnImprove, &d.btnCancel, &d.btnImport} {
		ts.router.MoveFocus(key.FocusForward) // what the window does on Tab
		ts.settle()
		require.True(t, ts.focused(btn), "stop %d", i)
	}
	ts.tap(key.NameReturn)
	ts.waitImport()
	assert.False(t, d.IsOpen())
	assert.Equal(t, "vscode-faint", ts.ctrl.Snapshot().Config.Theme)
}

func TestThemeImportSmallWindowLargeScale(t *testing.T) {
	ts := importShell(t, func(c *config.Config) { c.Accessibility.UIScale = 100 }) // normalized to the maximum
	ts.w, ts.h = 800, 600
	ts.openImport()
	cancel, imp := ts.lastBounds("Cancel"), ts.lastBounds("Import")
	window := image.Rect(0, 0, ts.w, ts.h)
	assert.True(t, cancel.In(window), "Cancel at %v", cancel)
	assert.True(t, imp.In(window), "Import at %v", imp)
	assert.False(t, cancel.Overlaps(imp))
	assert.Greater(t, imp.Dx(), 20)
	assert.Greater(t, imp.Dy(), 10)
}

func TestThemeImportBlocksUnderlyingInput(t *testing.T) {
	ts := importShell(t, nil)
	ts.shell.SetSettingsOpen(true)
	ts.settle()
	ts.clickLabel("Import VS Code Theme…", 0)
	ts.waitImport()
	before := ts.ctrl.Snapshot()
	ts.shell.settings.btnHighContrast.Click()
	ts.press("N", key.ModCtrl)
	ts.press(",", key.ModCtrl)
	ts.settle()
	after := ts.ctrl.Snapshot()
	assert.Equal(t, before.ConfigVersion, after.ConfigVersion)
	assert.Len(t, after.Tabs, len(before.Tabs))
	assert.True(t, ts.shell.themeImport.IsOpen())
	assert.True(t, ts.shell.settings.Open())
}

func TestThemeImportOpenFile(t *testing.T) {
	ts := importShell(t, nil)
	path := filepath.Join(t.TempDir(), "mine.json")
	write(t, path, `{"name": "From File", "colors": {}}`)
	asked := answerDialog(ts.shell.explorer, path, nil)
	ts.openImport()
	ts.clickLabel("Open file…", 0)
	assert.Equal(t, filedialog.Request{Mode: filedialog.OpenFile, Title: "Open VS Code Theme"}, <-asked)
	waitDialog(t, ts.shell.explorer)
	ts.settle()
	ts.waitImport()
	assert.Contains(t, labels(&ts.router), "From File", "the opened theme is selected")
}

func TestThemeImportOpenFileCanceled(t *testing.T) {
	ts := importShell(t, nil)
	asked := answerDialog(ts.shell.explorer, "", filedialog.ErrCanceled)
	ts.openImport()
	before := labels(&ts.router)
	ts.clickLabel("Open file…", 0)
	<-asked
	waitDialog(t, ts.shell.explorer)
	ts.settle()
	assert.Equal(t, before, labels(&ts.router))
}

func TestThemeImportOpenFileWithoutDialog(t *testing.T) {
	ts := importShell(t, nil)
	path := filepath.Join(t.TempDir(), "mine.json")
	write(t, path, `{"name": "From File", "colors": {}}`)
	asked := answerDialog(ts.shell.explorer, "", errors.New("no system file dialog"))
	d := ts.openImport()
	require.NotContains(t, labels(&ts.router), "Open")
	ts.clickLabel("Open file…", 0)
	<-asked
	waitDialog(t, ts.shell.explorer)
	ts.settle()
	assert.Contains(t, fmt.Sprint(labels(&ts.router)), "no system file dialog")
	d.path.SetText(path)
	ts.settle()
	ts.clickLabel("Open", 0)
	ts.waitImport()
	assert.Contains(t, labels(&ts.router), "From File")

	d.path.SetText(path + "x")
	ts.clickLabel("Open", 0)
	ts.waitImport()
	l := labels(&ts.router)
	assert.Contains(t, fmt.Sprint(l), "Could not open the theme")
	assert.Contains(t, l, "Open", "the field stays, to correct the path")
}

// draw lays out only the dialog, for a made-up state.
func (ts *testShell) draw(d *themeImportDialog, st app.ThemeImportState) {
	for range 2 {
		ts.ops.Reset()
		d.Layout(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), ts.shell.th, app.StateSnapshot{ThemeImport: st})
		ts.router.Frame(&ts.ops)
	}
}

func TestThemeImportFocusWaitsForScan(t *testing.T) {
	ts := newTestShellWithThemes(t, t.TempDir(), nil)
	d := &themeImportDialog{open: true}
	ts.draw(d, app.ThemeImportState{Busy: true, Opened: -1, Version: 1})
	ts.draw(d, app.ThemeImportState{Themes: []config.VSCodeTheme{{Name: "A"}}, Opened: -1, Version: 2})
	assert.True(t, d.theme.Focused(ts.router.Source()), "the theme list")

	d = &themeImportDialog{open: true}
	ts.draw(d, app.ThemeImportState{Busy: true, Opened: -1, Version: 1})
	ts.draw(d, app.ThemeImportState{Opened: -1, Version: 2})
	assert.True(t, ts.focused(&d.btnOpenFile), "Open file… when nothing is installed")
}

func TestThemeImportMinimumWindow(t *testing.T) {
	for _, scale := range []float32{1, 1.5, 2, 2.5} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			ts := importShell(t, func(c *config.Config) {
				c.Accessibility.UIScale = scale
				c.Accessibility.HighContrast = true
			})
			ts.w, ts.h = 860, 540
			d := ts.openImport()
			assert.Contains(t, fmt.Sprint(labels(&ts.router)), "High Contrast Mode is on")
			reached := false
			for range 8 {
				ts.router.MoveFocus(key.FocusForward)
				ts.settle()
				reached = reached || ts.focused(&d.btnImprove)
			}
			assert.True(t, reached, "Tab does not reach Improve contrast")

			d.pickedFile(ts.ctrl, d.session, "", errors.New("file dialog: no system file dialog: install one"))
			ts.settle()
			assert.Contains(t, labels(&ts.router), "Open")
			window := image.Rect(0, 0, ts.w, ts.h)
			for _, label := range []string{"Cancel", "Import", "OFF"} {
				b := ts.lastBounds(label)
				assert.True(t, b.In(window) && b.Dx() > 15 && b.Dy() > 10, "%s at %v", label, b)
			}
		})
	}
}

func TestThemeImportLateFileIsIgnored(t *testing.T) {
	ts := importShell(t, nil)
	path := filepath.Join(t.TempDir(), "mine.json")
	write(t, path, `{"name": "From File", "colors": {}}`)
	d := ts.openImport()
	d.pickedFile(ts.ctrl, d.session-1, path, nil)
	ts.waitImport()
	assert.Len(t, ts.ctrl.Snapshot().ThemeImport.Themes, 2)
}
