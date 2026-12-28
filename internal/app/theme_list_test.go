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

func TestScanThemes(t *testing.T) {
	c := newImportController(t)
	assert.Empty(t, c.Snapshot().Themes.Themes, "nothing is read before a scan")

	c.ScanThemes()
	c.wg.Wait()
	first := c.Snapshot().Themes
	assert.Equal(t, config.ListThemeInfo(""), first.Themes)

	c.ScanThemes()
	c.wg.Wait()
	assert.Equal(t, first.Version, c.Snapshot().Themes.Version, "an unchanged list is not published again")

	require.NoError(t, os.MkdirAll(c.ThemesDir(), 0o755))
	writeTheme(t, filepath.Join(c.ThemesDir(), "added.json"), `{"name": "Added"}`)
	c.ScanThemes()
	c.wg.Wait()
	got := c.Snapshot().Themes
	assert.Greater(t, got.Version, first.Version)
	assert.Contains(t, got.Themes, config.ThemeInfo{ID: "added", Name: "Added"})
}

func TestScanThemesDropsStale(t *testing.T) {
	c := newImportController(t)
	started, release := make(chan struct{}), make(chan struct{})
	old := []config.ThemeInfo{{ID: "old", Name: "Old"}}
	c.mu.Lock()
	c.themeList.list = func(string) []config.ThemeInfo {
		close(started)
		<-release
		return old
	}
	c.mu.Unlock()
	c.ScanThemes()
	<-started

	c.mu.Lock()
	c.themeList.list = config.ListThemeInfo
	c.mu.Unlock()
	c.ScanThemes() // ends while the first scan is still reading
	require.Eventually(t, func() bool { return c.Snapshot().Themes.Version > 0 }, 5*time.Second, time.Millisecond)
	close(release)
	c.wg.Wait()
	assert.Equal(t, config.ListThemeInfo(""), c.Snapshot().Themes.Themes, "the older scan must not replace the newer")
}
