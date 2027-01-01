package panels

import (
	"image"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tap presses and releases a key, which is what a focused button needs.
func (ts *testShell) tap(name key.Name) {
	ts.router.Queue(key.Event{Name: name, State: key.Press}, key.Event{Name: name, State: key.Release})
	ts.frame()
	ts.frame()
}

func (ts *testShell) clickAt(at f32.Point) {
	ts.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at},
	)
	ts.frame()
	ts.frame()
}

// lastBounds returns the bounds of the topmost clickable that holds label.
func (ts *testShell) lastBounds(label string) image.Rectangle {
	ts.t.Helper()
	nodes := map[input.SemanticID]input.SemanticNode{}
	var target input.SemanticNode
	for _, n := range ts.router.AppendSemantics(nil) {
		nodes[n.ID] = n
		if n.Desc.Label == label {
			target = n
		}
	}
	for target.ID != 0 && target.Desc.Gestures&input.ClickGesture == 0 {
		target = nodes[target.ParentID]
	}
	require.NotZero(ts.t, target.ID, "no clickable %q on screen", label)
	return target.Desc.Bounds
}

func center(r image.Rectangle) f32.Point {
	return f32.Pt(float32(r.Min.X+r.Max.X)/2, float32(r.Min.Y+r.Max.Y)/2)
}

func openSettings(t *testing.T) (*testShell, *SettingsModal) {
	t.Helper()
	return openSettingsTab(t, tabAppearance, nil)
}

func openSettingsTab(t *testing.T, tab settingsTab, mutate func(*config.Config)) (*testShell, *SettingsModal) {
	t.Helper()
	ts := newTestShell(t, mutate)
	ts.shell.SetSettingsOpen(true)
	ts.shell.settings.selectTab(tab)
	ts.frame()
	ts.frame()
	return ts, ts.shell.settings
}

func TestDropdownKeyboard(t *testing.T) {
	ts, m := openSettings(t)
	themes := config.ListThemes("")
	require.Equal(t, themes[0], ts.ctrl.Snapshot().Config.Theme, "starting theme")

	ts.clickLabel("Tokyo Night", 0)
	require.True(t, m.theme.IsOpen(), "click did not open the theme list")
	ts.press(key.NameDownArrow, 0)
	ts.press(key.NameDownArrow, 0)
	ts.press(key.NameUpArrow, 0)
	require.Equal(t, themes[0], ts.ctrl.Snapshot().Config.Theme, "moving the highlight changed the theme")
	ts.tap(key.NameReturn)
	require.Equal(t, themes[1], ts.ctrl.Snapshot().Config.Theme, "after Enter theme")
	require.False(t, m.theme.IsOpen(), "after Enter: list open")

	// Focus stays on the control, so the keyboard alone opens it again.
	ts.tap(key.NameSpace)
	require.True(t, m.theme.IsOpen(), "Space did not reopen the list")
	ts.press(key.NameEnd, 0)
	ts.press(key.NameEnter, 0)
	got, want := ts.ctrl.Snapshot().Config.Theme, themes[len(themes)-1]
	require.Equal(t, want, got, "after End and keypad Enter theme")

	ts.tap(key.NameSpace)
	ts.press(key.NameTab, 0)
	assert.False(t, m.theme.IsOpen(), "Tab left the list open")
}

func TestDropdownEscapeClosesListBeforeSettings(t *testing.T) {
	ts, m := openSettings(t)
	before := ts.ctrl.Snapshot().Config.Theme
	ts.clickLabel("Tokyo Night", 0)
	ts.press(key.NameDownArrow, 0)

	ts.press(key.NameEscape, 0)
	require.False(t, m.theme.IsOpen(), "first Escape: list open")
	require.True(t, m.Open(), "first Escape: settings open")
	ts.press(key.NameEscape, 0)
	require.False(t, m.Open(), "second Escape left Settings open")
	assert.Equal(t, before, ts.ctrl.Snapshot().Config.Theme, "Escape changed the theme")
}

func TestDropdownOutsideInputDoesNotReachSettings(t *testing.T) {
	ts, m := openSettingsTab(t, tabFonts, func(c *config.Config) {
		c.Accessibility.UIScale = 2.5 // a page that scrolls
		c.Fonts.Menu.Family = "Go Mono"
	})
	closeAt := center(ts.lastBounds("Close"))
	m.sectionCtrls[0].family.Open()
	ts.frame()
	ts.frame()
	require.True(t, m.sectionCtrls[0].family.IsOpen(), "list did not open")

	scroll := m.list.Position
	ts.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(400, 500), Scroll: f32.Pt(0, 200)})
	ts.frame()
	ts.frame()
	got := m.list.Position
	assert.Equal(t, scroll.First, got.First, "the wheel scrolled the settings under an open list")
	assert.Equal(t, scroll.Offset, got.Offset, "the wheel scrolled the settings under an open list")

	ts.clickAt(closeAt)
	require.False(t, m.sectionCtrls[0].family.IsOpen(), "outside click: list open")
	require.True(t, m.Open(), "outside click: settings open")
}

func TestDropdownClickRow(t *testing.T) {
	ts, _ := openSettingsTab(t, tabKeybindings, nil)
	ts.clickLabel("VS Code", 0)
	ts.clickAt(center(ts.lastBounds("GDB")))
	require.Equal(t, config.KeymapGDB, ts.ctrl.Snapshot().Config.KeymapPreset, "preset")
}

// The list of the last font has to stay reachable at every scale. At the
// largest its row sits at the bottom of the dialog, so the list opens upward.
func TestDropdownAtBottomStaysInWindow(t *testing.T) {
	for _, scale := range []float32{1, 1.5, 2.5} {
		ts, m := openSettingsTab(t, tabFonts, func(c *config.Config) { c.Accessibility.UIScale = scale })
		m.list.ScrollTo(1000)
		ts.frame()
		ts.frame()

		sections := config.AllFontSections()
		last := sections[len(sections)-1]
		fam := &m.sectionCtrls[len(sections)-1].family
		at := center(ts.lastBounds(ts.ctrl.Snapshot().Config.FontFor(last).Family))
		ts.clickAt(at)
		require.True(t, fam.IsOpen(), "scale %v: list did not open", scale)
		b := ts.lastBounds("Go")
		assert.True(t, b.In(image.Rect(0, 0, ts.w, ts.h)), "scale %v: row at %v, want it in the window", scale, b)
		if scale == 2.5 {
			assert.LessOrEqual(t, float32(b.Max.Y), at.Y, "scale %v: row at %v, want it above y=%v", scale, b, at.Y)
		}
		ts.clickAt(center(b))
		got := ts.ctrl.Snapshot().Config.FontFor(last).Family
		assert.Equal(t, "Go", got, "scale %v: family = %q, want Go", scale, got)
	}
}

func TestDropdownLongListKeepsHighlightVisible(t *testing.T) {
	ts, m := openSettingsTab(t, tabColors, nil)
	keys := config.PaletteKeys()
	ts.clickLabel(config.PaletteKeyName(keys[0]), 0)
	for _, k := range keys[1:] {
		ts.press(key.NameDownArrow, 0)
		ts.frame()
		b := ts.lastBounds(config.PaletteKeyName(k))
		require.GreaterOrEqual(t, b.Dy(), 10, "highlighted %q is cut off: %v", k, b)
	}
	ts.tap(key.NameReturn)
	got := keys[m.colorKeyIdx]
	require.Equal(t, keys[len(keys)-1], got, "token = %q, want the last one", got)
}

func TestDropdownKeepsUnlistedValue(t *testing.T) {
	ts, m := openSettingsTab(t, tabFonts, func(c *config.Config) {
		fc := c.FontFor(config.SectionMenu)
		fc.Family = "Not Installed"
		c.SetFont(config.SectionMenu, fc)
	})
	m.list.ScrollTo(1000)
	ts.frame()
	ts.clickLabel("Not Installed", 0)
	ts.press(key.NameEscape, 0)
	assert.Equal(t, "Not Installed", ts.ctrl.Snapshot().Config.FontFor(config.SectionMenu).Family, "opening and dismissing the list changed the font")
}

// The control shows a theme by its name but saves its id, and names the
// selected theme even while High Contrast draws another one.
func TestThemeDropdownShowsNames(t *testing.T) {
	ts, m := openSettings(t)
	ts.clickLabel("Tokyo Night", 0)
	ts.clickAt(center(ts.lastBounds("Gruvbox Dark")))
	got := ts.ctrl.Snapshot().Config.Theme
	require.Equal(t, "gruvbox-dark", got, "saved theme = %q, want the id gruvbox-dark", got)
	m.btnHighContrast.Click()
	ts.frame()
	ts.lastBounds("Gruvbox Dark") // fails when absent
	got = m.currentTheme("gone").Label
	assert.Equal(t, "gone", got, "label of an unlisted theme = %q, want its id", got)
}

// chooseAssembler picks the toolbar's assembler n rows below the current one.
func chooseAssembler(s *Shell, router *input.Router, frame func(), n int) {
	press := func(name key.Name) {
		router.Queue(key.Event{Name: name, State: key.Press}, key.Event{Name: name, State: key.Release})
		frame()
	}
	s.asmMenu.Open()
	frame()
	frame()
	for range n {
		press(key.NameDownArrow)
	}
	press(key.NameReturn)
	frame()
}
