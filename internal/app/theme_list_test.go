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

// TestThemeFileIsReadInTheBackground: a slow disk delays the new colors, not the
// goroutine that changes the settings, and never shows the default theme instead.
func TestThemeFileIsReadInTheBackground(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeTheme(t, filepath.Join(dir, "one.json"), `{"name": "One", "dark": true}`)
	writeTheme(t, filepath.Join(dir, "two.json"), `{"name": "Two"}`)
	writeTheme(t, filepath.Join(dir, "broken.json"), `{"name": `)
	cfg := config.DefaultConfig()
	cfg.Theme = "one"
	c := NewController(cfg, "", dir, nil, nil, nil)
	t.Cleanup(c.Close)
	require.Equal(t, "One", c.Snapshot().Theme.Palette.Name, "the first snapshot")

	release := map[string]chan struct{}{"one": make(chan struct{}), "two": make(chan struct{}), "broken": make(chan struct{})}
	done := make(chan struct{}, 8)
	c.activeTheme.load = func(id, dir string) *config.ThemePalette {
		if ch := release[id]; ch != nil {
			<-ch
			defer func() { done <- struct{}{} }()
		}
		return config.LoadTheme(id, dir)
	}
	set := func(id string) { c.UpdateConfig(func(cfg *config.Config) { cfg.Theme = id }) }
	becomes := func(name string) {
		t.Helper()
		require.Eventually(t, func() bool { return c.Snapshot().Theme.Palette.Name == name }, 5*time.Second, time.Millisecond)
	}

	set("two")
	before := c.Snapshot()
	assert.Equal(t, "One", before.Theme.Palette.Name, "while the file is read")
	close(release["two"])
	becomes("Two")
	assert.Greater(t, c.Snapshot().ConfigVersion, before.ConfigVersion, "nothing tells the UI to draw again")

	set("broken")
	set("tokyo-night")
	assert.Equal(t, "Tokyo Night", c.Snapshot().Theme.Palette.Name, "a built-in theme needs no file")
	<-done // of two
	close(release["broken"])
	<-done
	set("broken")
	<-done
	require.Eventually(t, func() bool { return len(c.Snapshot().Theme.Warnings) == 1 }, 5*time.Second, time.Millisecond)
	assert.Contains(t, c.Snapshot().Theme.Warnings[0], `failed to parse theme "broken"`)
	assert.Equal(t, "Tokyo Night", c.Snapshot().Theme.Palette.Name)

	// A load that ends after another theme was chosen is dropped.
	set("one")
	set("two")
	becomes("Two")
	version := c.Snapshot().ConfigVersion
	close(release["one"])
	c.Close() // waits for the load
	assert.Equal(t, "Two", c.Snapshot().Theme.Palette.Name)
	assert.Equal(t, version, c.Snapshot().ConfigVersion)
}
