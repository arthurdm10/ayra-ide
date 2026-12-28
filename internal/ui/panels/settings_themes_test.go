package panels

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/io/pointer"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestThemeListFollowsScans(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "mine.json"), `{"name": "Mine"}`)
	ts := newTestShellWithThemes(t, dir, func(c *config.Config) { c.Theme = "mine" })
	ts.shell.SetSettingsOpen(true)
	ts.frame()
	m := ts.shell.settings
	require.NotEmpty(t, m.themes, "built-in themes must not wait for the scan")
	waitUntilTrue(t, "the scanned name", func() bool { ts.frame(); return m.currentTheme("mine").Label == "Mine" })

	m.theme.Open()
	ts.frame()
	ts.frame()
	require.True(t, m.theme.IsOpen())
	write(t, filepath.Join(dir, "later.json"), `{"name": "Added Later"}`)
	ts.ctrl.ScanThemes()
	waitUntilTrue(t, "the open list to take the new theme", func() bool {
		ts.frame()
		return slices.Contains(labels(&ts.router), "Added Later")
	})

	// Opening Settings again picks up themes added meanwhile.
	m.SetOpen(false)
	write(t, filepath.Join(dir, "third.json"), `{"name": "Third"}`)
	m.SetOpen(true)
	ts.frame()
	assert.Equal(t, "Mine", m.currentTheme("mine").Label, "the last list shows at once")
	waitUntilTrue(t, "the third theme", func() bool { ts.frame(); return m.currentTheme("third").Label == "Third" })
}

// The configured theme is in the list even before a scan has found it.
func TestWithThemeKeepsTheCurrentTheme(t *testing.T) {
	builtins := themeOptions(nil)
	require.Len(t, builtins, len(config.ListThemes("")))
	assert.Equal(t, builtins, withTheme(builtins, builtins[0].Value))
	got := withTheme(builtins, "mine")
	require.Len(t, got, len(builtins)+1)
	assert.Equal(t, "mine", got[len(builtins)].Label)
}

// A scan that ends while the list is open moves rows. A click on the list as it
// was shown must never choose whatever now sits at that row.
func TestLateThemeScanDoesNotRetargetClicks(t *testing.T) {
	for _, tt := range []struct {
		name       string
		pressFirst bool
		want       string
	}{
		{"click queued before the frame that takes the new list", false, "mine"},
		{"press before the new list, release after it", true, "tokyo-night"},
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "mine.json"), `{"name": "Mine"}`)
		ts := newTestShellWithThemes(t, dir, nil)
		ts.shell.SetSettingsOpen(true)
		ts.frame()
		m := ts.shell.settings
		waitUntilTrue(t, "the first scan", func() bool { ts.frame(); return m.currentTheme("mine").Label == "Mine" })
		m.theme.Open()
		ts.frame()
		ts.frame()
		at := center(ts.lastBounds("Mine"))
		press := pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at}
		release := pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at}
		if tt.pressFirst {
			ts.router.Queue(press)
			ts.frame()
		}

		write(t, filepath.Join(dir, "early.json"), `{"name": "Early"}`) // sorts before Mine
		version := ts.ctrl.Snapshot().Themes.Version
		ts.ctrl.ScanThemes()
		waitUntilTrue(t, "the second scan", func() bool { return ts.ctrl.Snapshot().Themes.Version > version })
		if tt.pressFirst {
			ts.frame() // draws the new list
		} else {
			ts.router.Queue(press)
		}
		ts.router.Queue(release)
		ts.frame()
		ts.frame()
		assert.Equal(t, tt.want, ts.ctrl.Snapshot().Config.Theme, tt.name)
	}
}

func TestCustomThemeColorsReachTheWindow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "mine.json"), `{"name": "Mine", "colors": {"accent": "#123456"}}`)
	accent := func(ts *testShell) string { return ts.shell.th.Palette.TokenHex("accent") }

	ts := newTestShellWithThemes(t, dir, func(c *config.Config) { c.Theme = "mine" })
	assert.Equal(t, "#123456", accent(ts), "the first frame")

	ts = newTestShellWithThemes(t, dir, nil)
	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = "mine" })
	waitUntilTrue(t, "the colors", func() bool { ts.frame(); return accent(ts) == "#123456" })

	write(t, filepath.Join(dir, "mine.json"), `{"colors": {"accent": "#654321"}}`)
	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.UIScale = 1.5 })
	waitUntilTrue(t, "the colors of the edited file", func() bool { ts.frame(); return accent(ts) == "#654321" })
}
