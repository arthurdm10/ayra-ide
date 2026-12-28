package app

import (
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/config"
)

// ThemeList is the selectable themes found by the last ScanThemes, nil before
// one has ended. Themes is shared and never modified once published.
type ThemeList struct {
	Themes  []config.ThemeInfo
	Version uint64 // changes when Themes changes
}

// themeList is the Controller's side of ThemeList, guarded by mu.
type themeList struct {
	state ThemeList
	round uint64 // the current scan; results of earlier rounds are dropped
	list  func(themesDir string) []config.ThemeInfo
}

// ScanThemes reads the themes folder in the background, since every custom
// theme file is opened for its name, and publishes the result in
// StateSnapshot.Themes. A scan that ends after a later one started is dropped.
func (c *Controller) ScanThemes() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	tl := &c.themeList
	tl.round++
	round, list := tl.round, tl.list
	c.wg.Go(func() {
		themes := list(c.themesDir)
		c.mu.Lock()
		publish := tl.round == round && !c.closed && !slices.Equal(tl.state.Themes, themes)
		if publish {
			tl.state = ThemeList{Themes: themes, Version: tl.state.Version + 1}
		}
		c.mu.Unlock()
		if publish {
			c.notify()
		}
	})
}
