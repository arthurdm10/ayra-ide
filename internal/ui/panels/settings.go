package panels

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/ui/components"
	uitheme "asm-ide/internal/ui/theme"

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
	prevFont widget.Clickable
	nextFont widget.Clickable
	decSize  widget.Clickable
	incSize  widget.Clickable
}

// SettingsModal renders an interactive live-preview overlay for switching
// themes, toggling high-contrast accessibility mode, adjusting global UI scale
// and focus-ring width, overriding individual palette color tokens, and tuning
// per-section font families and sizes.
type SettingsModal struct {
	open bool

	scrimTag int
	panelTag int

	list widget.List

	btnClose         widget.Clickable
	btnResetDefaults widget.Clickable

	btnPrevTheme    widget.Clickable
	btnNextTheme    widget.Clickable
	btnHighContrast widget.Clickable
	btnReduceMotion widget.Clickable
	btnDimUnfocused widget.Clickable
	btnPrevKeymap   widget.Clickable
	btnNextKeymap   widget.Clickable
	btnDecScale     widget.Clickable
	btnIncScale     widget.Clickable
	btnDecFocusRing widget.Clickable
	btnIncFocusRing widget.Clickable
	btnPrevColorKey widget.Clickable
	btnNextColorKey widget.Clickable
	btnApplyColor   widget.Clickable
	btnResetColor   widget.Clickable
	hexEditor       widget.Editor
	colorKeyIdx     int
	lastSyncKey     string
	lastSyncVer     uint64
	hexErr          string
	sectionCtrls    []sectionFontControls
}

// NewSettingsModal returns a closed SettingsModal initialized with controls
// for all typography sections.
func NewSettingsModal() *SettingsModal {
	m := &SettingsModal{
		sectionCtrls: make([]sectionFontControls, len(config.AllFontSections())),
	}
	m.list.Axis = layout.Vertical
	m.hexEditor.SingleLine = true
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
	m.resetTransientState()
}

func (m *SettingsModal) resetTransientState() {
	m.hexErr = ""
	m.lastSyncKey = ""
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
			th = uitheme.Resolve(snap.Config, ctrl.ThemesDir(), fonts)
		}
	}
	if !m.open || th == nil {
		return layout.Dimensions{}
	}

	m.syncHexEditor(th, snap)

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

	keys := config.PaletteKeys()
	if len(keys) > 0 {
		m.colorKeyIdx = ((m.colorKeyIdx % len(keys)) + len(keys)) % len(keys)
	}

	if ctrl == nil {
		return false
	}

	updated := false

	if m.btnResetDefaults.Clicked(gtx) {
		m.resetTransientState()
		ctrl.UpdateConfig(func(c *config.Config) {
			*c = config.DefaultConfig()
		})
		updated = true
	}

	// Theme cycling.
	themes := config.ListThemes(ctrl.ThemesDir())
	if len(themes) > 0 {
		stepTheme := 0
		if m.btnPrevTheme.Clicked(gtx) {
			stepTheme = -1
		} else if m.btnNextTheme.Clicked(gtx) {
			stepTheme = 1
		}
		if stepTheme != 0 {
			idx := slices.Index(themes, snap.Config.Theme)
			if idx < 0 {
				idx = 0
			}
			next := themes[(idx+stepTheme+len(themes))%len(themes)]
			ctrl.UpdateConfig(func(c *config.Config) {
				c.Theme = next
			})
			updated = true
		}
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

	if m.btnPrevKeymap.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) { c.KeymapPreset = cycleKeymap(c.KeymapPreset, -1) })
		updated = true
	}
	if m.btnNextKeymap.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) { c.KeymapPreset = cycleKeymap(c.KeymapPreset, 1) })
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

	// Palette color override controls.
	if len(keys) > 0 {
		if m.btnPrevColorKey.Clicked(gtx) {
			m.colorKeyIdx = (m.colorKeyIdx - 1 + len(keys)) % len(keys)
			m.hexErr = ""
		}
		if m.btnNextColorKey.Clicked(gtx) {
			m.colorKeyIdx = (m.colorKeyIdx + 1) % len(keys)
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
	families := availableFontFamilies(fonts)
	for i, sec := range sections {
		if i >= len(m.sectionCtrls) {
			break
		}
		sc := &m.sectionCtrls[i]
		stepFam := 0
		if sc.prevFont.Clicked(gtx) {
			stepFam = -1
		} else if sc.nextFont.Clicked(gtx) {
			stepFam = 1
		}
		if stepFam != 0 && len(families) > 0 {
			curFam := snap.Config.FontFor(sec).Family
			idx := slices.Index(families, curFam)
			if idx < 0 {
				idx = 0
			}
			nextFam := families[(idx+stepFam+len(families))%len(families)]
			ctrl.UpdateConfig(func(c *config.Config) {
				fc := c.FontFor(sec)
				fc.Family = nextFam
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
	dialogW := min(gtx.Dp(unit.Dp(760)), maxW)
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
			return m.layoutBody(gtx, th, snap)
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

func (m *SettingsModal) layoutBody(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	snap app.StateSnapshot,
) layout.Dimensions {
	p := th.Palette
	keys := config.PaletteKeys()
	tokenKey := ""
	if len(keys) > 0 {
		tokenKey = keys[m.colorKeyIdx%len(keys)]
	}
	sections := config.AllFontSections()

	rows := make([]layout.Widget, 0, 16+len(sections)+len(th.Warnings))

	// Section 1: Theme & Accessibility.
	rows = append(rows,
		func(gtx layout.Context) layout.Dimensions {
			return m.sectionHeading(gtx, th, "THEME & ACCESSIBILITY")
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "Active Theme", func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionMenu, &m.btnPrevTheme, components.IconChevronLeft, p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionMenu, font.SemiBold, th.Palette.Name)
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionMenu, &m.btnNextTheme, components.IconChevronRight, p.Accent, false)
					}),
				)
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
			return m.settingRow(gtx, th, "Keymap Preset", func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionMenu, &m.btnPrevKeymap, components.IconChevronLeft, p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionMenu, font.SemiBold, snap.Config.KeymapPreset)
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionMenu, &m.btnNextKeymap, components.IconChevronRight, p.Accent, false)
					}),
				)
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
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.HDivider(gtx, p.Border)
			})
		},
	)

	// Section 2: Color Override.
	rows = append(rows,
		func(gtx layout.Context) layout.Dimensions {
			return m.sectionHeading(gtx, th, "COLOR OVERRIDE")
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "Palette Token", func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionMenu, &m.btnPrevColorKey, components.IconChevronLeft, p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return colorSwatch(gtx, th, tokenKey)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionConsole, font.SemiBold, tokenKey)
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionMenu, &m.btnNextColorKey, components.IconChevronRight, p.Accent, false)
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
	)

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

	rows = append(rows,
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.HDivider(gtx, p.Border)
			})
		},
		// Section 3: Per-Section Typography.
		func(gtx layout.Context) layout.Dimensions {
			return m.sectionHeading(gtx, th, "PER-SECTION TYPOGRAPHY")
		},
	)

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
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionMenu, &sc.prevFont, components.IconChevronLeft, p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionMenu, font.Normal, fc.Family)
						l.Color = p.Text
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionMenu, &sc.nextFont, components.IconChevronRight, p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.stepperControl(gtx, th, &sc.decSize, sizeText, &sc.incSize)
					}),
				)
			})
		})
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
		return material.List(th.Material, &m.list).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
			return rows[i](gtx)
		})
	})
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
			return components.CompactIconButton(gtx, th, config.SectionMenu, decBtn, components.IconRemove, p.Text, false)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := th.Label(config.SectionConsole, font.SemiBold, valueText)
			l.Color = p.Text
			return l.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactIconButton(gtx, th, config.SectionMenu, incBtn, components.IconAdd, p.Text, false)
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

func availableFontFamilies(fonts *uitheme.FontRegistry) []string {
	if fonts != nil {
		if fams := fonts.Families(); len(fams) > 0 {
			return fams
		}
	}
	return []string{"Go", "Go Mono"}
}

// cycleKeymap returns the preset dir steps from cur in config.KeymapPresets,
// wrapping at both ends.
func cycleKeymap(cur string, dir int) string {
	presets := config.KeymapPresets()
	i := slices.Index(presets, cur)
	return presets[((i+dir)%len(presets)+len(presets))%len(presets)]
}

func roundStep(v, step float32) float32 {
	if step <= 0 {
		return v
	}
	return float32(math.Round(float64(v/step)) * float64(step))
}
