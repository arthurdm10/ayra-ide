package panels

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/lang"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/ui/components"
	uitheme "asm-ide/internal/ui/theme"
	"asm-ide/internal/workspace"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/gutter/providers"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"
	gvwidget "github.com/oligo/gvcode/widget"
)

var (
	placeholderFlagEntries = []debug.FlagEntry{
		{Name: "CF"}, {Name: "PF"}, {Name: "AF"}, {Name: "ZF"},
		{Name: "SF"}, {Name: "DF"}, {Name: "OF"},
	}
	placeholderRegEntries = []debug.RegisterEntry{
		{Name: "RAX"}, {Name: "RBX"}, {Name: "RCX"}, {Name: "RDX"},
		{Name: "RSI"}, {Name: "RDI"}, {Name: "RBP"}, {Name: "RSP"},
		{Name: "R8"}, {Name: "R9"}, {Name: "R10"}, {Name: "R11"},
		{Name: "R12"}, {Name: "R13"}, {Name: "R14"}, {Name: "R15"},
		{Name: "RIP"},
	}
)

// Shell is the top-level Gio UI view for ASM-IDE. It renders the toolbar with
// a persistent syntax-flavor indicator, resizable split panes hosting the
// workspace Explorer sidebar, multi-tab assembly editor with breakpoint gutter,
// register/RFLAGS/stack inspector, console diagnostics panel, status bar, and
// settings modal overlay, delegating all stateful operations and background
// tasks to app.Controller.
//
// Call Close when the host window is destroyed so any background UI worker
// (such as a native folder picker) exits cleanly.
type Shell struct {
	// OnQuit, when set, closes the window after the user confirms quitting
	// from the unsaved-changes prompt.
	OnQuit func()

	ctrl       *app.Controller
	fonts      *uitheme.FontRegistry
	th         *uitheme.ResolvedTheme
	cfgVersion uint64
	knownFonts int

	explorer      *ExplorerPanel
	tabBar        *components.TabBar
	verticalSplit *components.SplitPane
	explorerSplit *components.SplitPane
	editorSplit   *components.SplitPane

	editor           *gvcode.Editor
	bpGutter         *BreakpointGutter
	settings         *SettingsModal
	unsaved          unsavedPrompt
	loadedDocVersion uint64
	loadedTabID      string
	syntaxFlavor     lang.SyntaxFlavor
	syntaxAsm        toolchain.Kind

	// Toolbar, editor & console controls
	btnRun       widget.Clickable
	btnDebug     widget.Clickable
	btnStep      widget.Clickable
	btnNext      widget.Clickable
	btnContinue  widget.Clickable
	btnStop      widget.Clickable
	btnAsm       widget.Clickable
	btnFormat    widget.Clickable
	btnSettings  widget.Clickable
	btnSave      widget.Clickable
	btnClearLogs widget.Clickable

	// Scrollable panel lists
	regList     widget.List
	stackList   widget.List
	consoleList widget.List
}

// NewShell constructs a Shell connected to ctrl and fonts, initializing the
// Explorer sidebar, resizable splits, tab bar, and syntax-highlighted editor
// from ctrl's active document. If fonts is nil, a default FontRegistry backed
// by bundled Go fonts is created.
func NewShell(ctrl *app.Controller, fonts *uitheme.FontRegistry) *Shell {
	if fonts == nil {
		fonts = uitheme.NewFontRegistry()
	}

	snap := ctrl.Snapshot()
	th := uitheme.Resolve(snap.Config, ctrl.ThemesDir(), fonts)
	bpGutter := NewBreakpointGutter(ctrl, th)

	ed := gvwidget.NewEditor(th.Material)
	ed.WithOptions(
		gvcode.WithGutter(providers.NewLineNumberProviderWithMinDigits(3)),
		gvcode.WithGutter(bpGutter),
		gvcode.WithGutterGap(unit.Dp(8)),
	)

	s := &Shell{
		ctrl:       ctrl,
		fonts:      fonts,
		th:         th,
		cfgVersion: snap.ConfigVersion,
		knownFonts: len(fonts.Families()),
		explorer:   NewExplorerPanel(),
		tabBar:     components.NewTabBar(),
		verticalSplit: &components.SplitPane{
			Axis:     layout.Vertical,
			Ratio:    0.74,
			MinRatio: 0.25,
			MaxRatio: 0.88,
		},
		explorerSplit: &components.SplitPane{
			Axis:     layout.Horizontal,
			Ratio:    0.20,
			MinRatio: 0.12,
			MaxRatio: 0.45,
		},
		editorSplit: &components.SplitPane{
			Axis:     layout.Horizontal,
			Ratio:    0.65,
			MinRatio: 0.25,
			MaxRatio: 0.85,
		},
		editor:   ed,
		bpGutter: bpGutter,
		settings: NewSettingsModal(),
	}
	s.regList.Axis = layout.Vertical
	s.stackList.Axis = layout.Vertical
	s.consoleList.Axis = layout.Vertical

	s.applyEditorStyle(snap.Config)
	s.editor.SetText(snap.ActiveContent)
	s.loadedDocVersion = snap.DocVersion
	s.loadedTabID = snap.ActiveTabID
	s.rehighlight()
	s.refreshSyntaxFlavor(snap.Assembler)
	return s
}

// Close releases background resources owned by Shell, canceling any in-flight
// native folder picker goroutine spawned by the Explorer panel.
func (s *Shell) Close() {
	if s.explorer != nil {
		s.explorer.Close()
	}
}

// SetSettingsOpen explicitly opens or closes the Settings modal overlay.
func (s *Shell) SetSettingsOpen(v bool) {
	s.settings.SetOpen(v)
}

// Layout draws the complete IDE window for the current frame, re-resolving
// theme/font snapshots whenever configuration or discovered system fonts change.
func (s *Shell) Layout(gtx layout.Context) layout.Dimensions {
	snap, _ := s.refreshState()
	s.bpGutter.SetActiveLine(snap.ActiveLine)

	wasModalOpen := s.settings.Open() || snap.Unsaved != nil

	// Drain editor edits BEFORE shortcuts and clicks so same-frame typing plus
	// Ctrl+S / Ctrl+N / Ctrl+W / Save / Run / Debug flushes to the active tab
	// before saving, building, or switching tabs.
	if !wasModalOpen {
		edChanged := false
		for {
			evt, ok := s.editor.Update(gtx)
			if !ok {
				break
			}
			if _, changed := evt.(gvcode.ChangeEvent); changed {
				text := s.editor.Text()
				s.ctrl.UpdateActiveContent(text)
				s.rehighlight()
				s.refreshSyntaxFlavor(snap.Assembler)
				edChanged = true
			}
		}
		if edChanged {
			snap, _ = s.refreshState()
		}
	}

	if s.handleShortcuts(gtx, snap) {
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
	}

	// Process active modal actions before rendering the workspace so theme,
	// scale, and close transitions reflect across the entire window on the
	// same frame.
	if s.settings.Open() && s.settings.handleActions(gtx, s.ctrl, s.fonts, snap) {
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
	}
	if snap.Unsaved == nil {
		s.unsaved.focused = false
	} else if choice, ok := s.unsaved.choice(gtx, *snap.Unsaved); ok {
		s.resolveUnsaved(choice)
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
	}

	bgGtx := gtx
	if wasModalOpen || s.settings.Open() || snap.Unsaved != nil {
		bgGtx = gtx.Disabled()
	}

	if s.handleClicks(bgGtx) {
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
	}

	modalOpen := s.settings.Open() || snap.Unsaved != nil
	disableBg := wasModalOpen || modalOpen
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if disableBg {
				gtx = gtx.Disabled()
			}
			if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < math.MaxInt/2 {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
			}
			if gtx.Constraints.Max.Y > 0 && gtx.Constraints.Max.Y < math.MaxInt/2 {
				gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
			}
			p := s.th.Palette
			components.FillRect(gtx, p.Bg)

			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutToolbar(gtx, snap)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.verticalSplit.Layout(gtx, s.th,
						func(gtx layout.Context) layout.Dimensions {
							dims := s.layoutWorkspace(gtx, snap)
							snap, _ = s.refreshState()
							return dims
						},
						func(gtx layout.Context) layout.Dimensions {
							return s.layoutConsole(gtx, snap)
						},
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutStatusBar(gtx, snap)
				}),
			)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if !modalOpen {
				return layout.Dimensions{}
			}
			if snap.Unsaved != nil {
				return s.unsaved.Layout(gtx, s.th, *snap.Unsaved)
			}
			return s.settings.Layout(gtx, s.ctrl, s.th, s.fonts, snap, s.refreshState)
		}),
	)
}

func (s *Shell) refreshState() (app.StateSnapshot, *uitheme.ResolvedTheme) {
	snap := s.ctrl.Snapshot()
	s.syncTheme(snap)
	s.syncDocument(snap)
	return snap, s.th
}

func (s *Shell) syncDocument(snap app.StateSnapshot) {
	if snap.DocVersion != s.loadedDocVersion || snap.ActiveTabID != s.loadedTabID {
		s.editor.SetText(snap.ActiveContent)
		s.loadedDocVersion = snap.DocVersion
		s.loadedTabID = snap.ActiveTabID
		s.rehighlight()
		s.refreshSyntaxFlavor(snap.Assembler)
		return
	}
	if snap.Assembler != s.syntaxAsm {
		s.refreshSyntaxFlavor(snap.Assembler)
	}
}

func (s *Shell) refreshSyntaxFlavor(asm toolchain.Kind) {
	s.syntaxFlavor = lang.DetectSyntaxFlavor(s.editor.Text(), string(asm))
	s.syntaxAsm = asm
}

func (s *Shell) syncTheme(snap app.StateSnapshot) {
	fontCount := len(s.fonts.Families())
	if snap.ConfigVersion == s.cfgVersion && fontCount == s.knownFonts {
		return
	}
	s.th = uitheme.Resolve(snap.Config, s.ctrl.ThemesDir(), s.fonts)
	s.cfgVersion = snap.ConfigVersion
	s.knownFonts = fontCount
	s.bpGutter.SetTheme(s.th)
	s.applyEditorStyle(snap.Config)
	s.rehighlight()
}

func (s *Shell) applyEditorStyle(cfg config.Config) {
	edStyle := s.th.Section(config.SectionEditor)
	s.editor.WithOptions(
		gvcode.WithFont(edStyle.Font),
		gvcode.WithTextSize(edStyle.Size),
		gvcode.WithLineHeight(edStyle.LineHeight, 1.0),
		gvcode.WithTabWidth(cfg.Editor.TabWidth),
		gvcode.WithSoftTab(cfg.Editor.SoftTabs),
		gvcode.WithColorScheme(s.th.EditorColorScheme()),
	)
}

func (s *Shell) rehighlight() {
	raw := lang.TokenizeX86(s.editor.Text())
	tokens := make([]gvsyntax.Token, 0, len(raw))
	for _, t := range raw {
		scope := uitheme.ScopeForToken(t.Kind)
		if scope == "" {
			continue
		}
		tokens = append(tokens, gvsyntax.Token{
			Start: t.Start,
			End:   t.End,
			Scope: scope,
		})
	}
	s.editor.SetSyntaxTokens(tokens...)
}

func (s *Shell) handleShortcuts(gtx layout.Context, snap app.StateSnapshot) bool {
	promptOpen := s.explorer != nil && s.explorer.mode != explorerModeNone
	filters := make([]event.Filter, 0, 5)
	filters = append(filters,
		key.Filter{Name: ",", Required: key.ModCtrl},
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: "S", Required: key.ModCtrl},
	)
	if !promptOpen {
		filters = append(filters,
			key.Filter{Name: "W", Required: key.ModCtrl},
			key.Filter{Name: "N", Required: key.ModCtrl},
		)
	}

	changed := false
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		if snap.Unsaved != nil {
			// Only Escape acts while the unsaved-changes prompt is open.
			if ke.Name == key.NameEscape {
				s.resolveUnsaved(app.UnsavedCancel)
				snap = s.ctrl.Snapshot()
				changed = true
			}
			continue
		}
		switch ke.Name {
		case ",":
			s.settings.Toggle()
		case key.NameEscape:
			if s.settings.Open() {
				s.settings.SetOpen(false)
			} else if s.explorer != nil {
				s.explorer.ClosePrompt()
			}
		case "S":
			if s.settings.Open() {
				continue
			}
			s.saveActiveTab()
			changed = true
		case "W":
			if s.settings.Open() || (s.explorer != nil && s.explorer.mode != explorerModeNone) {
				continue
			}
			// Refresh even when the close is held back, so the
			// unsaved-changes prompt opens on this frame.
			s.ctrl.CloseTab(snap.ActiveTabID)
			snap = s.ctrl.Snapshot()
			changed = true
		case "N":
			if s.settings.Open() || (s.explorer != nil && s.explorer.mode != explorerModeNone) {
				continue
			}
			s.ctrl.NewScratchTab("")
			snap = s.ctrl.Snapshot()
			changed = true
		}
	}
	return changed
}

// resolveUnsaved answers the unsaved-changes prompt, reporting a failed save
// in the Console and closing the window when a held quit was confirmed.
func (s *Shell) resolveUnsaved(choice app.UnsavedChoice) {
	quit, err := s.ctrl.ResolveUnsaved(choice)
	if err != nil {
		s.ctrl.AppendLog(fmt.Sprintf("[workspace] %v", err))
	}
	if quit && s.OnQuit != nil {
		s.OnQuit()
	}
}

func (s *Shell) saveActiveTab() {
	if err := s.ctrl.SaveActiveTab(); err != nil {
		if errors.Is(err, workspace.ErrScratchDocument) {
			s.ctrl.AppendLog("[workspace] open a folder and create a file to save scratch buffers")
			return
		}
		s.ctrl.AppendLog(fmt.Sprintf("[workspace] save failed: %v", err))
	}
}

func (s *Shell) handleClicks(gtx layout.Context) bool {
	changed := false

	if s.btnRun.Clicked(gtx) {
		s.ctrl.RunBuildAndExec(s.editor.Text())
		changed = true
	}
	if s.btnDebug.Clicked(gtx) {
		s.ctrl.StartDebug(s.editor.Text())
		changed = true
	}
	if s.btnStep.Clicked(gtx) {
		s.ctrl.StepDebug("si")
		changed = true
	}
	if s.btnNext.Clicked(gtx) {
		s.ctrl.StepDebug("ni")
		changed = true
	}
	if s.btnContinue.Clicked(gtx) {
		s.ctrl.StepDebug("continue")
		changed = true
	}
	if s.btnStop.Clicked(gtx) {
		s.ctrl.StopDebug()
		changed = true
	}
	if s.btnAsm.Clicked(gtx) {
		if _, ok := s.ctrl.CycleAssembler(); ok {
			changed = true
		}
	}
	if s.btnFormat.Clicked(gtx) {
		s.ctrl.ToggleRegisterDecimal()
		changed = true
	}
	if s.btnSettings.Clicked(gtx) {
		s.settings.Toggle()
	}
	if s.btnSave.Clicked(gtx) {
		s.saveActiveTab()
		changed = true
	}
	if s.btnClearLogs.Clicked(gtx) {
		s.ctrl.ClearLogs()
		changed = true
	}

	return changed
}

func (s *Shell) layoutToolbar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	debugging := snap.Debugging && snap.Debug.Running

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Bold, "ASM-IDE")
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionMenu, "x86-64", p.PanelBg, p.Accent)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnRun, "▶ Run", p.Success, true)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnDebug, "● Debug", p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !debugging {
							return layout.Dimensions{}
						}
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnStep, "Step (si)", p.Warning, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnNext, "Next (ni)", p.Warning, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnContinue, "Continue", p.Success, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnStop, "■ Stop", p.Danger, false)
							}),
						)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := "ASM: " + strings.ToUpper(string(snap.Assembler))
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnAsm, label, p.Directive, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						flavor := cmp.Or(s.syntaxFlavor, lang.SyntaxATT)
						fg := p.Warning
						if flavor == lang.SyntaxIntel {
							fg = p.Accent
						}
						return components.Pill(gtx, s.th, config.SectionMenu, "Syntax: "+string(flavor), p.PanelBg, fg)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						fmtLabel := "View: HEX"
						if snap.ShowDecimal {
							fmtLabel = "View: DEC"
						}
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnFormat, fmtLabel, p.Text, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnSettings, "Settings", p.Accent, s.settings.Open())
					}),
				)
			})
		},
	)
}

func (s *Shell) layoutWorkspace(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	return s.explorerSplit.Layout(gtx, s.th,
		func(gtx layout.Context) layout.Dimensions {
			return s.explorer.Layout(gtx, s.ctrl, s.th, snap)
		},
		func(gtx layout.Context) layout.Dimensions {
			curSnap, _ := s.refreshState()
			return s.editorSplit.Layout(gtx, s.th,
				func(gtx layout.Context) layout.Dimensions {
					return s.layoutEditorPane(gtx, curSnap)
				},
				func(gtx layout.Context) layout.Dimensions {
					return s.layoutInspectorPane(gtx, curSnap)
				},
			)
		},
	)
}

func (s *Shell) layoutEditorPane(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	tabItems := make([]components.TabItem, len(snap.Tabs))
	for i, tab := range snap.Tabs {
		tabItems[i] = components.TabItem{
			ID:      tab.ID,
			Title:   tab.Title,
			Dirty:   tab.Dirty,
			Active:  tab.ID == snap.ActiveTabID,
			IsEntry: tab.IsEntry,
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			dims, act := s.tabBar.Layout(gtx, s.th, tabItems)
			switch act.Kind {
			case components.TabSelect:
				if s.ctrl.SelectTab(act.ID) {
					snap, _ = s.refreshState()
				}
			case components.TabClose:
				if s.ctrl.CloseTab(act.ID) {
					snap, _ = s.refreshState()
				}
			case components.TabNew:
				s.ctrl.NewScratchTab("")
				snap, _ = s.refreshState()
			}
			return dims
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutEditorInfoBar(gtx, snap)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Background{}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					components.FillRect(gtx, p.EditorBg)
					return layout.Dimensions{Size: gtx.Constraints.Max}
				},
				func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(4), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.editor.Layout(gtx, s.th.Shaper)
					})
				},
			)
		}),
	)
}

func (s *Shell) layoutEditorInfoBar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette

	var activeTab app.TabSummary
	hasActive := false
	if idx := slices.IndexFunc(snap.Tabs, func(t app.TabSummary) bool { return t.ID == snap.ActiveTabID }); idx >= 0 {
		activeTab = snap.Tabs[idx]
		hasActive = true
	}

	pathLabel := snap.ActiveRelPath
	if pathLabel == "" {
		if hasActive && activeTab.Title != "" {
			pathLabel = activeTab.Title + " (scratch)"
		} else {
			pathLabel = "scratch"
		}
	}
	showSave := hasActive && !activeTab.Scratch && activeTab.Dirty
	bpLabel := fmt.Sprintf("%d breakpoints", len(snap.Breakpoints))

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				children := []layout.FlexChild{
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionWorkspace, font.SemiBold, pathLabel)
						l.Color = p.Text
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionWorkspace, font.Normal, bpLabel)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
				}
				if showSave {
					children = append(children,
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, s.th, config.SectionWorkspace, &s.btnSave, "Save", p.Success, true)
						}),
					)
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			})
		},
	)
}

func (s *Shell) layoutInspectorPane(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	dbg := snap.Debug

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				// RFLAGS section
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.PanelHeader(gtx, s.th, config.SectionRegisters, "RFLAGS", "Decoded CPU Flags")
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutFlagsStrip(gtx, dbg.Flags)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),

				// Registers section
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					sub := "Idle — click Debug"
					if dbg.Running {
						sub = fmt.Sprintf("RIP 0x%x", dbg.RIP)
					}
					return components.PanelHeader(gtx, s.th, config.SectionRegisters, "REGISTERS", sub)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(0.62, func(gtx layout.Context) layout.Dimensions {
					return s.layoutRegisters(gtx, dbg.Registers, snap.ShowDecimal)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),

				// Stack section
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					sub := "RSP"
					if dbg.RSP != 0 {
						sub = fmt.Sprintf("RSP 0x%x", dbg.RSP)
					}
					return components.PanelHeader(gtx, s.th, config.SectionStack, "STACK", sub)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(0.38, func(gtx layout.Context) layout.Dimensions {
					return s.layoutStack(gtx, dbg.Stack)
				}),
			)
		},
	)
}

func (s *Shell) layoutFlagsStrip(gtx layout.Context, flags []debug.FlagEntry) layout.Dimensions {
	p := s.th.Palette
	if len(flags) == 0 {
		flags = placeholderFlagEntries
	}

	return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(flags)*2)
		for i, f := range flags {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				bg, fg := p.FlagOffBg, p.FlagOffFg
				if f.Set {
					bg, fg = p.FlagOnBg, p.FlagOnFg
				}
				if f.Changed {
					fg = p.RegChanged
				}
				return components.Pill(gtx, s.th, config.SectionRegisters, f.Name, bg, fg)
			}))
			if i < len(flags)-1 {
				children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout))
			}
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

func (s *Shell) layoutRegisters(gtx layout.Context, regs []debug.RegisterEntry, showDecimal bool) layout.Dimensions {
	p := s.th.Palette
	if len(regs) == 0 {
		regs = placeholderRegEntries
	}

	regNameMinW := gtx.Dp(unit.Dp(float32(s.th.Section(config.SectionRegisters).Size) * 3.8))

	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(s.th.Material, &s.regList).Layout(gtx, len(regs), func(gtx layout.Context, i int) layout.Dimensions {
			r := regs[i]
			valStr := fmt.Sprintf("0x%016X", r.Value)
			if showDecimal {
				valStr = fmt.Sprintf("%d", int64(r.Value))
			}
			valColor := p.Text
			if r.Changed {
				valColor = p.RegChanged
			}

			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = min(regNameMinW, gtx.Constraints.Max.X)
						l := s.th.Label(config.SectionRegisters, font.Bold, r.Name)
						l.Color = p.Register
						return l.Layout(gtx)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, valStr)
						l.Color = valColor
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !r.Changed {
							return layout.Dimensions{}
						}
						return components.Pill(gtx, s.th, config.SectionRegisters, "Δ", p.HeaderBg, p.RegChanged)
					}),
				)
			})
		})
	})
}

func (s *Shell) layoutStack(gtx layout.Context, slots []debug.StackSlot) layout.Dimensions {
	p := s.th.Palette
	if len(slots) == 0 {
		return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionStack, font.Normal, "Start Debug to inspect live stack frames.")
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}

	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(s.th.Material, &s.stackList).Layout(gtx, len(slots), func(gtx layout.Context, i int) layout.Dimensions {
			slot := slots[i]
			row := fmt.Sprintf("[rsp+0x%02x]  0x%016X", slot.Offset, slot.Value)
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionStack, font.Normal, row)
				if i == 0 {
					l.Color = p.Accent
				} else {
					l.Color = p.Text
				}
				return l.Layout(gtx)
			})
		})
	})
}

func (s *Shell) layoutConsole(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	badgeFg := p.TextMuted
	switch snap.StatusKind {
	case "ok":
		badgeFg = p.Success
	case "warn":
		badgeFg = p.Warning
	case "err":
		badgeFg = p.Danger
	}

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Background{}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							return fillMinRect(gtx, p.HeaderBg)
						},
						func(gtx layout.Context) layout.Dimensions {
							gtx = fullWidth(gtx)
							return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										l := s.th.Label(config.SectionConsole, font.Bold, "CONSOLE & DIAGNOSTICS")
										l.Color = p.TextMuted
										return l.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.Pill(gtx, s.th, config.SectionConsole, snap.StatusText, p.PanelBg, badgeFg)
									}),
									layout.Flexed(1, flexSpacer),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.CompactButton(gtx, s.th, config.SectionConsole, &s.btnClearLogs, "Clear", p.TextMuted, false)
									}),
								)
							})
						},
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return material.List(s.th.Material, &s.consoleList).Layout(gtx, len(snap.Logs), func(gtx layout.Context, i int) layout.Dimensions {
							line := snap.Logs[i]
							l := s.th.Label(config.SectionConsole, font.Normal, line)
							switch {
							case strings.HasPrefix(line, "stdout │"):
								l.Color = p.Success
							case strings.HasPrefix(line, "stderr │"), strings.Contains(line, "ERROR"):
								l.Color = p.Danger
							case strings.HasPrefix(line, "[debug]"), strings.HasPrefix(line, "[config]"):
								l.Color = p.Warning
							default:
								l.Color = p.Text
							}
							return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
						})
					})
				}),
			)
		},
	)
}

func (s *Shell) layoutStatusBar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	line, col := s.editor.CaretPos()

	binInfo := "ELF64: —"
	if snap.BinarySize > 0 {
		binInfo = fmt.Sprintf("ELF64: %d B", snap.BinarySize)
	}

	flavor := cmp.Or(s.syntaxFlavor, lang.SyntaxATT)
	left := fmt.Sprintf("Ln %d, Col %d  │  %s (%s)  │  %s", line+1, col+1, strings.ToUpper(string(snap.Assembler)), flavor, binInfo)
	right := fmt.Sprintf("Scale %.0f%%  │  %s", s.th.UIScale*100, p.Name)

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Normal, left)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Normal, right)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
				)
			})
		},
	)
}

// fullWidth sets Min.X to Max.X when bounded so horizontal flex rows inside
// layout.Background span the full available width instead of collapsing.
func fullWidth(gtx layout.Context) layout.Context {
	if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < math.MaxInt/2 {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
	}
	return gtx
}

// flexSpacer is a horizontal spacer for layout.Flexed(1, ...) that preserves
// its allocated minimum width so layout.Background never centers the row.
func flexSpacer(gtx layout.Context) layout.Dimensions {
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
}
