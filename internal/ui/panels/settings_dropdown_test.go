package panels

import (
	"image"
	"testing"

	"asm-ide/internal/config"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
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
	if target.ID == 0 {
		ts.t.Fatalf("no clickable %q on screen", label)
	}
	return target.Desc.Bounds
}

func center(r image.Rectangle) f32.Point {
	return f32.Pt(float32(r.Min.X+r.Max.X)/2, float32(r.Min.Y+r.Max.Y)/2)
}

func openSettings(t *testing.T) (*testShell, *SettingsModal) {
	t.Helper()
	ts := newTestShell(t, nil)
	ts.shell.SetSettingsOpen(true)
	ts.frame()
	ts.frame()
	return ts, ts.shell.settings
}

func TestDropdownKeyboard(t *testing.T) {
	ts, m := openSettings(t)
	themes := config.ListThemes("")
	if got := ts.ctrl.Snapshot().Config.Theme; got != themes[0] {
		t.Fatalf("starting theme = %q, want %q", got, themes[0])
	}

	ts.clickLabel("Tokyo Night", 0)
	if !m.theme.IsOpen() {
		t.Fatal("click did not open the theme list")
	}
	ts.press(key.NameDownArrow, 0)
	ts.press(key.NameDownArrow, 0)
	ts.press(key.NameUpArrow, 0)
	if got := ts.ctrl.Snapshot().Config.Theme; got != themes[0] {
		t.Fatalf("moving the highlight changed the theme to %q", got)
	}
	ts.tap(key.NameReturn)
	if got := ts.ctrl.Snapshot().Config.Theme; got != themes[1] || m.theme.IsOpen() {
		t.Fatalf("after Enter theme = %q, open = %v; want %q, closed", got, m.theme.IsOpen(), themes[1])
	}

	// Focus stays on the control, so the keyboard alone opens it again.
	ts.tap(key.NameSpace)
	if !m.theme.IsOpen() {
		t.Fatal("Space did not reopen the list")
	}
	ts.press(key.NameEnd, 0)
	ts.press(key.NameEnter, 0)
	if got, want := ts.ctrl.Snapshot().Config.Theme, themes[len(themes)-1]; got != want {
		t.Fatalf("after End and keypad Enter theme = %q, want %q", got, want)
	}

	ts.tap(key.NameSpace)
	ts.press(key.NameTab, 0)
	if m.theme.IsOpen() {
		t.Error("Tab left the list open")
	}
}

func TestDropdownEscapeClosesListBeforeSettings(t *testing.T) {
	ts, m := openSettings(t)
	before := ts.ctrl.Snapshot().Config.Theme
	ts.clickLabel("Tokyo Night", 0)
	ts.press(key.NameDownArrow, 0)

	ts.press(key.NameEscape, 0)
	if m.theme.IsOpen() || !m.Open() {
		t.Fatalf("first Escape: list open = %v, settings open = %v; want false, true", m.theme.IsOpen(), m.Open())
	}
	ts.press(key.NameEscape, 0)
	if m.Open() {
		t.Fatal("second Escape left Settings open")
	}
	if got := ts.ctrl.Snapshot().Config.Theme; got != before {
		t.Errorf("Escape changed the theme to %q", got)
	}
}

func TestDropdownOutsideInputDoesNotReachSettings(t *testing.T) {
	ts, m := openSettings(t)
	closeAt := center(ts.lastBounds("Close"))
	ts.clickLabel("Tokyo Night", 0)

	scroll := m.list.Position
	ts.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(400, 500), Scroll: f32.Pt(0, 200)})
	ts.frame()
	ts.frame()
	if got := m.list.Position; got.First != scroll.First || got.Offset != scroll.Offset {
		t.Error("the wheel scrolled the settings under an open list")
	}

	ts.clickAt(closeAt)
	if m.theme.IsOpen() || !m.Open() {
		t.Fatalf("outside click: list open = %v, settings open = %v; want false, true", m.theme.IsOpen(), m.Open())
	}
}

func TestDropdownClickRow(t *testing.T) {
	ts, _ := openSettings(t)
	ts.clickLabel(config.KeymapVSCode, 0)
	ts.clickAt(center(ts.lastBounds(config.KeymapGDB)))
	if got := ts.ctrl.Snapshot().Config.KeymapPreset; got != config.KeymapGDB {
		t.Fatalf("preset = %q, want %q", got, config.KeymapGDB)
	}
}

// The font of the last section sits at the bottom of the dialog, so its list
// has to open upward and stay reachable, at every scale.
func TestDropdownAtBottomStaysInWindow(t *testing.T) {
	for _, scale := range []float32{1, 1.5, 2.5} {
		ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = scale })
		m := ts.shell.settings
		ts.shell.SetSettingsOpen(true)
		ts.frame()
		m.list.ScrollTo(1000)
		ts.frame()
		ts.frame()

		sections := config.AllFontSections()
		last := sections[len(sections)-1]
		fam := &m.sectionCtrls[len(sections)-1].family
		at := center(ts.lastBounds(ts.ctrl.Snapshot().Config.FontFor(last).Family))
		ts.clickAt(at)
		if !fam.IsOpen() {
			t.Fatalf("scale %v: list did not open", scale)
		}
		b := ts.lastBounds("Go")
		if !b.In(image.Rect(0, 0, ts.w, ts.h)) || float32(b.Max.Y) > at.Y {
			t.Errorf("scale %v: row at %v, want it in the window and above y=%v", scale, b, at.Y)
		}
		ts.clickAt(center(b))
		if got := ts.ctrl.Snapshot().Config.FontFor(last).Family; got != "Go" {
			t.Errorf("scale %v: family = %q, want Go", scale, got)
		}
	}
}

func TestDropdownLongListKeepsHighlightVisible(t *testing.T) {
	ts, m := openSettings(t)
	keys := config.PaletteKeys()
	ts.clickLabel(config.PaletteKeyName(keys[0]), 0)
	for _, k := range keys[1:] {
		ts.press(key.NameDownArrow, 0)
		ts.frame()
		if b := ts.lastBounds(config.PaletteKeyName(k)); b.Dy() < 10 {
			t.Fatalf("highlighted %q is cut off: %v", k, b)
		}
	}
	ts.tap(key.NameReturn)
	if got := keys[m.colorKeyIdx]; got != keys[len(keys)-1] {
		t.Fatalf("token = %q, want the last one", got)
	}
}

func TestDropdownKeepsUnlistedValue(t *testing.T) {
	ts := newTestShell(t, func(c *config.Config) {
		fc := c.FontFor(config.SectionMenu)
		fc.Family = "Not Installed"
		c.SetFont(config.SectionMenu, fc)
	})
	ts.shell.SetSettingsOpen(true)
	ts.frame()
	ts.shell.settings.list.ScrollTo(1000)
	ts.frame()
	ts.clickLabel("Not Installed", 0)
	ts.press(key.NameEscape, 0)
	if got := ts.ctrl.Snapshot().Config.FontFor(config.SectionMenu).Family; got != "Not Installed" {
		t.Errorf("opening and dismissing the list changed the font to %q", got)
	}
}

// The control shows a theme by its name but saves its id, and names the
// selected theme even while High Contrast draws another one.
func TestThemeDropdownShowsNames(t *testing.T) {
	ts, m := openSettings(t)
	ts.clickLabel("Tokyo Night", 0)
	ts.clickAt(center(ts.lastBounds("Gruvbox Dark")))
	if got := ts.ctrl.Snapshot().Config.Theme; got != "gruvbox-dark" {
		t.Fatalf("saved theme = %q, want the id gruvbox-dark", got)
	}
	m.btnHighContrast.Click()
	ts.frame()
	ts.lastBounds("Gruvbox Dark") // fails when absent
	if got := m.currentTheme("gone").Label; got != "gone" {
		t.Errorf("label of an unlisted theme = %q, want its id", got)
	}
}
