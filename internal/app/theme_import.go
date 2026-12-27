package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/config"
)

// ThemeImportState is the state of importing VS Code themes. Its slices are
// shared and never modified once published.
type ThemeImportState struct {
	Busy    bool
	Themes  []config.VSCodeTheme
	Opened  int // index in Themes of the last file opened, or -1
	Skipped int // installed themes that could not be read
	Err     string
	Version uint64 // changes when Themes changes
	Saved   uint64 // counts successful imports
}

// themeImport is the Controller's side of ThemeImportState, guarded by mu.
type themeImport struct {
	editors []config.VSCodeEditor
	state   ThemeImportState

	round     uint64 // the current scan; results of earlier rounds are dropped
	stopScan  context.CancelFunc
	pending   int // workers of this round
	importing bool
	scanned   []config.VSCodeTheme
	opened    []config.VSCodeTheme
}

// SetVSCodeEditors sets where ScanVSCodeThemes looks for themes.
func (c *Controller) SetVSCodeEditors(editors []config.VSCodeEditor) {
	c.mu.Lock()
	c.themeImport.editors = editors
	c.mu.Unlock()
}

// ScanVSCodeThemes looks for installed VS Code themes in the background and
// publishes them in ThemeImportState. It starts over: files opened earlier are
// forgotten, and so is a scan still running.
func (c *Controller) ScanVSCodeThemes() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	ti := &c.themeImport
	if ti.stopScan != nil {
		ti.stopScan()
	}
	ctx, cancel := context.WithCancel(c.baseCtx)
	ti.stopScan = cancel
	ti.round++
	ti.scanned, ti.opened, ti.pending = nil, nil, 0
	ti.state.Skipped, ti.state.Err, ti.state.Opened = 0, "", -1
	ti.publishLocked()
	editors := ti.editors
	c.startThemeWorkLocked(func() func(*themeImport) {
		defer cancel()
		themes, skipped := config.ScanVSCodeThemes(ctx, editors)
		c.markReplacements(themes)
		return func(ti *themeImport) {
			ti.scanned, ti.state.Skipped = themes, skipped
			ti.publishLocked()
		}
	})
	c.mu.Unlock()
	c.notify()
}

// OpenVSCodeTheme reads the theme file at path in the background and adds it to
// the themes found by the scan. A leading "~/" means the home folder.
func (c *Controller) OpenVSCodeTheme(path string) {
	path = strings.TrimSpace(path)
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, rest)
		}
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.themeImport.state.Err = ""
	c.startThemeWorkLocked(func() func(*themeImport) {
		th, err := config.OpenVSCodeTheme(path)
		if err != nil {
			return func(ti *themeImport) { ti.state.Err = "Could not open the theme: " + err.Error() }
		}
		opened := []config.VSCodeTheme{th}
		c.markReplacements(opened)
		return func(ti *themeImport) {
			ti.opened = slices.Concat(ti.opened, opened)
			ti.publishLocked()
		}
	})
	c.mu.Unlock()
	c.notify()
}

// ImportVSCodeTheme saves t, with improved contrast if asked, as a custom theme
// and makes it the active one. When it cannot be saved the active theme stays
// and ThemeImportState.Err says why. It does nothing during another import.
func (c *Controller) ImportVSCodeTheme(t config.VSCodeTheme, improved bool) {
	palette := t.Original
	if improved {
		palette = t.Improved
	}
	c.mu.Lock()
	if c.closed || c.themeImport.importing {
		c.mu.Unlock()
		return
	}
	c.themeImport.importing = true
	c.themeImport.state.Err = ""
	c.themeImport.updateBusy()
	c.wg.Go(func() {
		id, err := config.SaveVSCodeTheme(c.themesDir, t.Name, palette)
		if err == nil {
			c.UpdateConfig(func(cfg *config.Config) { cfg.Theme = id })
		}
		c.mu.Lock()
		ti := &c.themeImport
		ti.importing = false
		if err != nil {
			ti.state.Err = "Could not import the theme: " + err.Error()
		} else {
			ti.state.Saved++
		}
		ti.updateBusy()
		c.mu.Unlock()
		c.notify()
	})
	c.mu.Unlock()
	c.notify()
}

// startThemeWorkLocked runs work in the background and applies the change it
// returns, unless another scan started meanwhile.
func (c *Controller) startThemeWorkLocked(work func() func(*themeImport)) {
	ti := &c.themeImport
	round := ti.round
	ti.pending++
	ti.updateBusy()
	c.wg.Go(func() {
		apply := work()
		c.mu.Lock()
		if ti.round == round && !c.closed {
			apply(ti)
			ti.pending--
			ti.updateBusy()
		}
		c.mu.Unlock()
		c.notify()
	})
}

// markReplacements fills in which saved theme each of themes would overwrite.
func (c *Controller) markReplacements(themes []config.VSCodeTheme) {
	for i := range themes {
		themes[i].Replaces = config.SavedThemeName(config.VSCodeThemeID(themes[i].Name), c.themesDir)
	}
}

// publishLocked rebuilds the list the UI sees; opened files come last.
func (ti *themeImport) publishLocked() {
	ti.state.Themes = slices.Concat(ti.scanned, ti.opened)
	ti.state.Opened = -1
	if len(ti.opened) > 0 {
		ti.state.Opened = len(ti.state.Themes) - 1
	}
	ti.state.Version++
}

func (ti *themeImport) updateBusy() {
	ti.state.Busy = ti.pending > 0 || ti.importing
}
