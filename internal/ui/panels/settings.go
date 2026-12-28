package panels

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// scrimBackdropColor is the semi-transparent dimming overlay painted behind
// the modal dialog to separate it visually from the underlying IDE panes.
var scrimBackdropColor = color.NRGBA{A: 0x99}

type sectionFontControls struct {
	family  components.Dropdown
	decSize widget.Clickable
	incSize widget.Clickable
}

// settingsTab is a page of the Settings screen, an index into settingsTabs.
type settingsTab int

const (
	tabAppearance settingsTab = iota
	tabColors
	tabFonts
	tabKeybindings
)

var settingsTabs = [...]string{"Appearance", "Colors", "Fonts", "Keybindings"}

// SettingsModal renders an interactive live-preview overlay, split into tabs,
// for switching themes, toggling accessibility options, overriding individual
// palette color tokens, tuning per-section fonts, and changing shortcuts.
type SettingsModal struct {
	open   bool
	keymap app.Keymap // set by Shell.applyKeymap

	scrimTag int
	panelTag int

	tab     settingsTab // kept while the app runs
	tabBtns [len(settingsTabs)]widget.Clickable
	list    widget.List // the rows of every page but Keybindings
	keys    keysPage

	btnClose         widget.Clickable
	btnResetDefaults widget.Clickable

	theme           components.Dropdown
	themes          []components.Option // of the last scan; nil to scan again
	themesVersion   uint64              // of the ThemeList themes was built from
	btnImportTheme  widget.Clickable
	onImportTheme   func() // opens the import dialog; set by NewShell
	btnHighContrast widget.Clickable
	btnReduceMotion widget.Clickable
	btnDimUnfocused widget.Clickable
	preset          components.Dropdown
	btnDecScale     widget.Clickable
	btnIncScale     widget.Clickable
	btnDecFocusRing widget.Clickable
	btnIncFocusRing widget.Clickable
	colorKey        components.Dropdown
	btnApplyColor   widget.Clickable
	btnResetColor   widget.Clickable
	hexEditor       widget.Editor
	colorKeyIdx     int
	lastSyncKey     string
	lastSyncVer     uint64
	hexErr          string
	sectionCtrls    []sectionFontControls
	ai              settingsAIControls

	// rowRoom holds, for each row of the last frame, the space around it
	// inside the scrolling body, and rowHeights the heights it comes from.
	rowRoom    []components.Room
	rowHeights []int
}

// NewSettingsModal returns a closed SettingsModal initialized with controls
// for all typography sections.
func NewSettingsModal() *SettingsModal {
	m := &SettingsModal{
		sectionCtrls: make([]sectionFontControls, len(config.AllFontSections())),
	}
	m.list.Axis = layout.Vertical
	m.keys.init()
	m.hexEditor.SingleLine = true
	m.ai.init()
	return m
}

// Open reports whether the settings modal is currently visible.
func (m *SettingsModal) Open() bool {
	return m.open
}

// Toggle flips the modal visibility state and clears transient edit state.
func (m *SettingsModal) Toggle() {
	m.SetOpen(!m.open)
}

// SetOpen explicitly opens or closes the settings modal, clearing any
// transient hex validation error and forcing the hex input field to re-sync
// with the active palette on next render.
func (m *SettingsModal) SetOpen(v bool) {
	m.open = v
	m.themes = nil
	m.ai.synced = false
	m.dismissPopup()
	m.resetTransientState()
}

// selectTab shows another page from its top.
func (m *SettingsModal) selectTab(t settingsTab) {
	if t == m.tab {
		return
	}
	m.tab = t
	m.dismissPopup()
	m.resetTransientState()
	m.list.Position = layout.Position{}
	m.rowRoom = m.rowRoom[:0] // measured on the page that was left
}

// dismissPopup closes the open dropdown list or key conflict and reports
// whether there was one.
func (m *SettingsModal) dismissPopup() bool {
	if m.keys.conflict.id != "" {
		m.keys.closeConflict()
		return true
	}
	for _, d := range []*components.Dropdown{&m.theme, &m.preset, &m.colorKey} {
		if d.IsOpen() {
			d.Close()
			return true
		}
	}
	for i := range m.sectionCtrls {
		if d := &m.sectionCtrls[i].family; d.IsOpen() {
			d.Close()
			return true
		}
	}
	return false
}

func (m *SettingsModal) resetTransientState() {
	m.hexErr = ""
	m.lastSyncKey = ""
	m.keys.reset()
}

// Layout draws the modal backdrop and centered settings dialog when open,
// applying any user edits immediately through ctrl.UpdateConfig. When
// syncTheme is non-nil and a control mutates configuration, syncTheme is
// invoked before syncing the hex input field and rendering so theme and
// typography changes appear on the same frame. When closed, Layout returns
// zero dimensions without registering input areas.
func (m *SettingsModal) Layout(
	gtx layout.Context,
	ctrl *app.Controller,
	th *uitheme.ResolvedTheme,
	fonts *uitheme.FontRegistry,
	snap app.StateSnapshot,
	syncTheme func() (app.StateSnapshot, *uitheme.ResolvedTheme),
) layout.Dimensions {
	if !m.open || th == nil {
		return layout.Dimensions{}
	}

	if m.handleActions(gtx, ctrl, fonts, snap) {
		if syncTheme != nil {
			snap, th = syncTheme()
		} else if ctrl != nil {
			snap = ctrl.Snapshot()
			th = uitheme.ResolveTheme(snap.Config, snap.Theme, fonts)
		}
	}
	if !m.open || th == nil {
		return layout.Dimensions{}
	}

	m.syncHexEditor(th, snap)
	m.syncAIFields(gtx, snap)

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			drainPointerEvents(gtx, &m.scrimTag)
			components.FillRect(gtx, scrimBackdropColor)
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &m.scrimTag)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return m.layoutDialog(gtx, th, snap)
			})
		}),
	)
}

// handleActions drains modal button clicks and applies configuration updates.
// It returns true if ctrl's configuration was updated during this call.
func (m *SettingsModal) handleActions(
	gtx layout.Context,
	ctrl *app.Controller,
	fonts *uitheme.FontRegistry,
	snap app.StateSnapshot,
) bool {
	if !m.open {
		return false
	}

	if m.btnClose.Clicked(gtx) {
		m.SetOpen(false)
		return false
	}

	for i := range m.tabBtns {
		if m.tabBtns[i].Clicked(gtx) {
			m.selectTab(settingsTab(i))
		}
	}

	keys := config.PaletteKeys()
	if len(keys) > 0 {
		m.colorKeyIdx = ((m.colorKeyIdx % len(keys)) + len(keys)) % len(keys)
	}

	if ctrl == nil {
		return false
	}

	updated := m.tab == tabKeybindings && m.handleKeyActions(gtx, ctrl)

	if m.btnResetDefaults.Clicked(gtx) {
		m.resetTransientState()
		m.ai.synced = false
		ctrl.UpdateConfig(func(c *config.Config) {
			*c = config.DefaultConfig()
		})
		updated = true
	}

	// Scanning when Settings or the list opens picks up themes added while the
	// app runs; the last list shows until the scan ends.
	listThemes := func() []components.Option {
		ctrl.ScanThemes()
		return withTheme(m.themes, snap.Config.Theme)
	}
	stale := m.themes == nil || m.themesVersion != snap.Themes.Version
	if stale {
		if m.themes == nil {
			ctrl.ScanThemes()
		}
		m.themes, m.themesVersion = themeOptions(snap.Themes.Themes), snap.Themes.Version
	}
	if id, ok := m.theme.Update(gtx, listThemes, snap.Config.Theme); ok {
		ctrl.UpdateConfig(func(c *config.Config) { c.Theme = id })
		updated = true
	}
	if stale { // after Update, so a queued click picks from the list it was made on
		m.theme.SetItems(withTheme(m.themes, snap.Config.Theme))
	}

	if m.btnImportTheme.Clicked(gtx) && m.onImportTheme != nil {
		m.onImportTheme()
	}

	// High-contrast toggle.
	if m.btnHighContrast.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) {
			c.Accessibility.HighContrast = !c.Accessibility.HighContrast
		})
		updated = true
	}

	if m.btnReduceMotion.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) {
			c.Accessibility.ReduceMotion = !c.Accessibility.ReduceMotion
		})
		updated = true
	}

	if m.btnDimUnfocused.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) {
			c.Accessibility.DimUnfocused = !c.Accessibility.DimUnfocused
		})
		updated = true
	}

	if preset, ok := m.preset.Update(gtx, keymapOptions, snap.Config.KeymapPreset); ok {
		ctrl.UpdateConfig(func(c *config.Config) { c.KeymapPreset = preset })
		updated = true
	}

	// Global UI scale (±0.1).
	if m.btnDecScale.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) {
			c.Accessibility.UIScale = config.StepUIScale(c.Accessibility.UIScale, -1)
		})
		updated = true
	}
	if m.btnIncScale.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) {
			c.Accessibility.UIScale = config.StepUIScale(c.Accessibility.UIScale, 1)
		})
		updated = true
	}

	// Focus ring width (±1 dp).
	if m.btnDecFocusRing.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) {
			c.Accessibility.FocusRingWidthDp = roundStep(c.Accessibility.FocusRingWidthDp-1.0, 1.0)
		})
		updated = true
	}
	if m.btnIncFocusRing.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) {
			c.Accessibility.FocusRingWidthDp = roundStep(c.Accessibility.FocusRingWidthDp+1.0, 1.0)
		})
		updated = true
	}

	if m.handleAIActions(gtx, ctrl, snap) {
		updated = true
	}

	// Palette color override controls.
	if len(keys) > 0 {
		if k, ok := m.colorKey.Update(gtx, paletteKeyOptions, keys[m.colorKeyIdx]); ok {
			m.colorKeyIdx = max(slices.Index(keys, k), 0)
			m.hexErr = ""
		}
		tokenKey := keys[m.colorKeyIdx]
		if m.btnApplyColor.Clicked(gtx) {
			raw := strings.TrimSpace(m.hexEditor.Text())
			parsed, err := config.ParseHexColor(raw)
			if err != nil {
				m.hexErr = err.Error()
			} else {
				m.hexErr = ""
				hexVal := config.FormatHexColor(parsed)
				ctrl.UpdateConfig(func(c *config.Config) {
					if c.ThemeOverrides == nil {
						c.ThemeOverrides = make(map[string]string)
					}
					c.ThemeOverrides[tokenKey] = hexVal
				})
				updated = true
			}
		}
		if m.btnResetColor.Clicked(gtx) {
			m.resetTransientState()
			ctrl.UpdateConfig(func(c *config.Config) {
				delete(c.ThemeOverrides, tokenKey)
			})
			updated = true
		}
	}

	// Per-section typography controls.
	sections := config.AllFontSections()
	listFamilies := func() []components.Option { return components.PlainOptions(availableFontFamilies(fonts)) }
	for i, sec := range sections {
		if i >= len(m.sectionCtrls) {
			break
		}
		sc := &m.sectionCtrls[i]
		if fam, ok := sc.family.Update(gtx, listFamilies, snap.Config.FontFor(sec).Family); ok {
			ctrl.UpdateConfig(func(c *config.Config) {
				fc := c.FontFor(sec)
				fc.Family = fam
				c.SetFont(sec, fc)
			})
			updated = true
		}
		if sc.decSize.Clicked(gtx) {
			ctrl.UpdateConfig(func(c *config.Config) {
				fc := c.FontFor(sec)
				fc.Size = roundStep(fc.Size-0.5, 0.5)
				c.SetFont(sec, fc)
			})
			updated = true
		}
		if sc.incSize.Clicked(gtx) {
			ctrl.UpdateConfig(func(c *config.Config) {
				fc := c.FontFor(sec)
				fc.Size = roundStep(fc.Size+0.5, 0.5)
				c.SetFont(sec, fc)
			})
			updated = true
		}
	}

	return updated
}

func (m *SettingsModal) syncHexEditor(th *uitheme.ResolvedTheme, snap app.StateSnapshot) {
	keys := config.PaletteKeys()
	if len(keys) == 0 || th == nil {
		return
	}
	m.colorKeyIdx = ((m.colorKeyIdx % len(keys)) + len(keys)) % len(keys)
	tokenKey := keys[m.colorKeyIdx]
	if m.lastSyncKey != tokenKey || m.lastSyncVer != snap.ConfigVersion {
		m.hexEditor.SetText(th.Palette.TokenHex(tokenKey))
		m.lastSyncKey = tokenKey
		m.lastSyncVer = snap.ConfigVersion
	}
}

func (m *SettingsModal) layoutDialog(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	snap app.StateSnapshot,
) layout.Dimensions {
	p := th.Palette
	margin := gtx.Dp(unit.Dp(32))
	maxW := max(gtx.Constraints.Max.X-margin, 0)
	maxH := max(gtx.Constraints.Max.Y-margin, 0)
	dialogW := min(gtx.Dp(unit.Dp(860)), maxW)
	dialogH := min(gtx.Dp(unit.Dp(640)), maxH)
	sz := image.Pt(dialogW, dialogH)
	if sz.X <= 0 || sz.Y <= 0 {
		return layout.Dimensions{}
	}

	gtx.Constraints = layout.Exact(sz)
	radius := min(gtx.Dp(unit.Dp(8)), min(sz.X, sz.Y)/2)
	rr := clip.UniformRRect(image.Rectangle{Max: sz}, radius)

	drainPointerEvents(gtx, &m.panelTag)

	// Clip dialog content inside rounded surface and capture background pointer events.
	stack := rr.Push(gtx.Ops)
	event.Op(gtx.Ops, &m.panelTag)
	paint.ColorOp{Color: p.PanelBg}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)

	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.layoutHeader(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.layoutTabs(gtx, th, min(gtx.Dp(unit.Dp(150)), dialogW/4))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.VDivider(gtx, p.Border)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return m.layoutBody(gtx, th, snap)
				}),
			)
		}),
	)
	stack.Pop()

	// Stroke crisp outer border on top of the modal surface.
	strokeW := float32(max(gtx.Dp(unit.Dp(1)), 1))
	paint.FillShape(gtx.Ops, p.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: strokeW}.Op())

	return layout.Dimensions{Size: sz}
}

func (m *SettingsModal) layoutHeader(gtx layout.Context, th *uitheme.ResolvedTheme) layout.Dimensions {
	p := th.Palette
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.HeaderBg)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionMenu, font.Bold, "Settings")
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionMenu, &m.btnResetDefaults, "Reset Defaults", p.Warning, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionMenu, &m.btnClose, "Close", p.Accent, true)
					}),
				)
			})
		},
	)
}

// layoutTabs draws the column of tabs on the left side.
func (m *SettingsModal) layoutTabs(gtx layout.Context, th *uitheme.ResolvedTheme, width int) layout.Dimensions {
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = width, width
	return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		var items [len(settingsTabs)]layout.FlexChild
		for i, name := range settingsTabs {
			items[i] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.NavItem(gtx, th, config.SectionMenu, &m.tabBtns[i], name, settingsTab(i) == m.tab)
				})
			})
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items[:]...)
	})
}

func (m *SettingsModal) appearanceRows(th *uitheme.ResolvedTheme, snap app.StateSnapshot, room *components.Room) []layout.Widget {
	p := th.Palette
	rows := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			return m.sectionHeading(gtx, th, "THEME & ACCESSIBILITY")
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "Active Theme", func(gtx layout.Context) layout.Dimensions {
				return m.theme.Layout(gtx, th, config.SectionMenu, m.currentTheme(snap.Config.Theme), *room)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "VS Code Themes", func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, th, config.SectionMenu, &m.btnImportTheme, importThemeAction, p.Accent, false)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "High Contrast Mode", func(gtx layout.Context) layout.Dimensions {
				label := "OFF"
				accent := p.TextMuted
				filled := false
				if snap.Config.Accessibility.HighContrast {
					label = "ON"
					accent = p.Success
					filled = true
				}
				return components.CompactButton(gtx, th, config.SectionMenu, &m.btnHighContrast, label, accent, filled)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "Reduce Motion (steady caret)", func(gtx layout.Context) layout.Dimensions {
				label, accent, filled := "OFF", p.TextMuted, false
				if snap.Config.Accessibility.ReduceMotion {
					label, accent, filled = "ON", p.Success, true
				}
				return components.CompactButton(gtx, th, config.SectionMenu, &m.btnReduceMotion, label, accent, filled)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "Dim Unfocused Panels", func(gtx layout.Context) layout.Dimensions {
				label, accent, filled := "OFF", p.TextMuted, false
				if snap.Config.Accessibility.DimUnfocused {
					label, accent, filled = "ON", p.Success, true
				}
				return components.CompactButton(gtx, th, config.SectionMenu, &m.btnDimUnfocused, label, accent, filled)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "Global UI Scale", func(gtx layout.Context) layout.Dimensions {
				scaleText := fmt.Sprintf("%.0f%%", snap.Config.Accessibility.UIScale*100)
				return m.stepperControl(gtx, th, &m.btnDecScale, scaleText, &m.btnIncScale)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "Focus Ring Width", func(gtx layout.Context) layout.Dimensions {
				ringText := fmt.Sprintf("%.0f dp", snap.Config.Accessibility.FocusRingWidthDp)
				return m.stepperControl(gtx, th, &m.btnDecFocusRing, ringText, &m.btnIncFocusRing)
			})
		},
	}
	return append(rows, m.aiRows(th, snap)...)
}

func (m *SettingsModal) colorRows(th *uitheme.ResolvedTheme, room *components.Room) []layout.Widget {
	p := th.Palette
	tokenKey := ""
	if keys := config.PaletteKeys(); len(keys) > 0 {
		tokenKey = keys[m.colorKeyIdx%len(keys)]
	}
	rows := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			return m.sectionHeading(gtx, th, "COLOR OVERRIDE")
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "Palette Token", func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return colorSwatch(gtx, th, tokenKey)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.colorKey.Layout(gtx, th, config.SectionMenu, paletteKeyOption(tokenKey), *room)
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "Hex Value (#rrggbb[aa])", func(gtx layout.Context) layout.Dimensions {
				fieldW := gtx.Dp(unit.Dp(124))
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = min(fieldW, gtx.Constraints.Max.X)
						gtx.Constraints.Max.X = min(fieldW, gtx.Constraints.Max.X)
						return components.TextField(gtx, th, config.SectionConsole, &m.hexEditor, "#rrggbb")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionMenu, &m.btnApplyColor, "Apply", p.Success, true)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionMenu, &m.btnResetColor, "Reset", p.TextMuted, false)
					}),
				)
			})
		},
	}

	if m.hexErr != "" {
		errMsg := m.hexErr
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionConsole, font.Normal, "Color error: "+errMsg)
				l.Color = p.Danger
				return l.Layout(gtx)
			})
		})
	}
	return rows
}

func (m *SettingsModal) fontRows(th *uitheme.ResolvedTheme, snap app.StateSnapshot, room *components.Room) []layout.Widget {
	sections := config.AllFontSections()
	rows := make([]layout.Widget, 0, 1+len(sections))
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return m.sectionHeading(gtx, th, "PER-SECTION TYPOGRAPHY")
	})
	for i, sec := range sections {
		if i >= len(m.sectionCtrls) {
			break
		}
		sc := &m.sectionCtrls[i]
		fc := snap.Config.FontFor(sec)
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, sec.Label(), func(gtx layout.Context) layout.Dimensions {
				sizeText := fmt.Sprintf("%.1f sp", fc.Size)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					// Flexed, so a narrow dialog shrinks it and not the size buttons.
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return sc.family.Layout(gtx, th, config.SectionMenu, components.Option{Value: fc.Family, Label: fc.Family}, *room)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.stepperControl(gtx, th, &sc.decSize, sizeText, &sc.incSize)
					}),
				)
			})
		})
	}
	return rows
}

func (m *SettingsModal) layoutBody(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	snap app.StateSnapshot,
) layout.Dimensions {
	p := th.Palette
	var room components.Room // around the row being laid out
	var rows []layout.Widget
	switch m.tab {
	case tabKeybindings:
		return m.layoutKeys(gtx, th, snap)
	case tabColors:
		rows = m.colorRows(th, &room)
	case tabFonts:
		rows = m.fontRows(th, snap, &room)
	default:
		rows = m.appearanceRows(th, snap, &room)
	}

	// Bottom warnings & diagnostics footer.
	if len(th.Warnings) > 0 {
		rows = append(rows,
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				})
			},
			func(gtx layout.Context) layout.Dimensions {
				return m.sectionHeading(gtx, th, "WARNINGS")
			},
		)
		for _, w := range th.Warnings {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := th.Label(config.SectionConsole, font.Normal, w)
					l.Color = p.Warning
					return l.Layout(gtx)
				})
			})
		}
	}

	return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(12), Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		m.rowHeights = slices.Grow(m.rowHeights[:0], len(rows))[:len(rows)]
		dims := material.List(th.Material, &m.list).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
			room = components.Room{}
			if i < len(m.rowRoom) {
				room = m.rowRoom[i]
			}
			dims := rows[i](gtx)
			m.rowHeights[i] = dims.Size.Y
			return dims
		})
		m.measureRooms(gtx.Constraints.Max.Y)
		return dims
	})
}

// measureRooms records the space around each row for the next frame: a row's
// position is known only once the whole list is laid out.
func (m *SettingsModal) measureRooms(viewport int) {
	n := len(m.rowHeights)
	m.rowRoom = slices.Grow(m.rowRoom[:0], n)[:n]
	clear(m.rowRoom)
	pos := m.list.Position
	y := -pos.Offset
	for i := pos.First; i < min(pos.First+pos.Count, n); i++ {
		bottom := y + m.rowHeights[i]
		m.rowRoom[i] = components.Room{Above: y, Below: viewport - bottom}
		y = bottom
	}
}

func (m *SettingsModal) sectionHeading(gtx layout.Context, th *uitheme.ResolvedTheme, title string) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := th.Label(config.SectionMenu, font.Bold, title)
		l.Color = th.Palette.Accent
		return l.Layout(gtx)
	})
}

func (m *SettingsModal) settingRow(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	label string,
	control layout.Widget,
) layout.Dimensions {
	gtx = fullWidth(gtx)
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionMenu, font.SemiBold, label)
				l.Color = th.Palette.Text
				return l.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Flexed(1, flexSpacer),
			layout.Rigid(control),
		)
	})
}

func (m *SettingsModal) stepperControl(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	decBtn *widget.Clickable,
	valueText string,
	incBtn *widget.Clickable,
) layout.Dimensions {
	p := th.Palette
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactIconButton(gtx, th, config.SectionMenu, decBtn, components.IconRemove, "Decrease", p.Text, false)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := th.Label(config.SectionConsole, font.SemiBold, valueText)
			l.Color = p.Text
			return l.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactIconButton(gtx, th, config.SectionMenu, incBtn, components.IconAdd, "Increase", p.Text, false)
		}),
	)
}

func colorSwatch(gtx layout.Context, th *uitheme.ResolvedTheme, tokenKey string) layout.Dimensions {
	side := max(gtx.Dp(unit.Dp(16)), 12)
	sz := image.Pt(side, side)
	fill, err := config.ParseHexColor(th.Palette.TokenHex(tokenKey))
	if err != nil {
		fill = th.Palette.PanelBg
	}
	r := gtx.Dp(unit.Dp(3))
	rr := clip.UniformRRect(image.Rectangle{Max: sz}, min(r, side/2))
	paint.FillShape(gtx.Ops, fill, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Palette.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(max(gtx.Dp(unit.Dp(1)), 1))}.Op())
	return layout.Dimensions{Size: sz}
}

func drainPointerEvents(gtx layout.Context, tag event.Tag) {
	for {
		_, ok := gtx.Event(pointer.Filter{
			Target: tag,
			Kinds:  pointer.Press | pointer.Release | pointer.Move | pointer.Scroll | pointer.Enter | pointer.Leave,
		})
		if !ok {
			return
		}
	}
}

// themeOptions returns an option for each of themes, or for the built-in themes
// while no scan has ended.
func themeOptions(themes []config.ThemeInfo) []components.Option {
	if themes == nil {
		themes = config.ListThemeInfo("")
	}
	out := make([]components.Option, len(themes))
	for i, t := range themes {
		out[i] = components.Option{Value: t.ID, Label: t.Name}
	}
	return out
}

// withTheme returns options, adding id under its own name when it is missing,
// so the configured theme is always in the list.
func withTheme(options []components.Option, id string) []components.Option {
	if slices.ContainsFunc(options, func(o components.Option) bool { return o.Value == id }) {
		return options
	}
	return append(slices.Clip(options), components.Option{Value: id, Label: id})
}

// currentTheme returns the option for the configured theme id, labeled with
// the id itself when no such theme is listed.
func (m *SettingsModal) currentTheme(id string) components.Option {
	for _, o := range m.themes {
		if o.Value == id {
			return o
		}
	}
	return components.Option{Value: id, Label: id}
}

func keymapOption(id string) components.Option {
	return components.Option{Value: id, Label: config.KeymapPresetName(id)}
}

func keymapOptions() []components.Option {
	return optionsOf(config.KeymapPresets(), keymapOption)
}

func paletteKeyOption(key string) components.Option {
	return components.Option{Value: key, Label: config.PaletteKeyName(key)}
}

func paletteKeyOptions() []components.Option {
	return optionsOf(config.PaletteKeys(), paletteKeyOption)
}

func optionsOf(values []string, option func(string) components.Option) []components.Option {
	out := make([]components.Option, len(values))
	for i, v := range values {
		out[i] = option(v)
	}
	return out
}

func availableFontFamilies(fonts *uitheme.FontRegistry) []string {
	if fonts != nil {
		if fams := fonts.Families(); len(fams) > 0 {
			return fams
		}
	}
	return []string{"Go", "Go Mono"}
}

func roundStep(v, step float32) float32 {
	if step <= 0 {
		return v
	}
	return float32(math.Round(float64(v/step)) * float64(step))
}
