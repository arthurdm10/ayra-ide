package panels

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/lang"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/ui/components"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"github.com/oligo/gvcode/gutter"
	"golang.org/x/image/math/fixed"
)

type stubToolchainBackend struct {
	kind toolchain.Kind
}

func (b stubToolchainBackend) Kind() toolchain.Kind { return b.kind }
func (b stubToolchainBackend) Available() bool      { return true }
func (b stubToolchainBackend) Build(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
	return &toolchain.BuildResult{Assembler: b.kind, SourcePath: "/tmp/stub-main.s"}, nil
}

func newTestLayoutContext(ops *op.Ops, router *input.Router, w, h int) layout.Context {
	return layout.Context{
		Ops:    ops,
		Source: router.Source(),
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{
			Max: image.Pt(w, h),
		},
	}
}

func customFontTestConfig(themeID string) config.Config {
	cfg := config.DefaultConfig()
	cfg.Theme = themeID
	cfg.Accessibility.UIScale = 1.25
	cfg.Accessibility.FocusRingWidthDp = 3.0
	cfg.Fonts.Menu = config.FontConfig{Family: "Go", Size: 13.0, LineHeight: 1.3}
	cfg.Fonts.Workspace = config.FontConfig{Family: "Go", Size: 12.5, LineHeight: 1.35}
	cfg.Fonts.Editor = config.FontConfig{Family: "Go Mono", Size: 15.0, LineHeight: 1.5}
	cfg.Fonts.Registers = config.FontConfig{Family: "Go Mono", Size: 13.0, LineHeight: 1.35}
	cfg.Fonts.Stack = config.FontConfig{Family: "Go Mono", Size: 12.0, LineHeight: 1.3}
	cfg.Fonts.Memory = config.FontConfig{Family: "Go Mono", Size: 11.5, LineHeight: 1.3}
	cfg.Fonts.Console = config.FontConfig{Family: "Go Mono", Size: 12.5, LineHeight: 1.4}
	cfg.ThemeOverrides = map[string]string{
		"accent": "#7aa2f7",
	}
	return cfg
}

func TestShellLayoutSmokeAcrossThemesAndSettings(t *testing.T) {
	t.Parallel()

	themes := []string{
		"tokyo-night",
		"gruvbox-dark",
		"paper-light",
		"high-contrast-dark",
		"high-contrast-light",
	}

	const (
		winW = 1280
		winH = 800
	)

	for _, themeID := range themes {
		t.Run(themeID, func(t *testing.T) {
			t.Parallel()

			cfg := customFontTestConfig(themeID)
			ctrl := app.NewController(cfg, "", "", nil, nil, nil)
			defer ctrl.Close()

			ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 3)
			ctrl.AppendLog("│ Hello from x86-64 Assembly!", "│ sample warning", "[debug] paused at _start")

			fonts := uitheme.NewFontRegistry()
			shell := NewShell(ctrl, fonts)
			defer shell.Close()

			var router input.Router
			var ops op.Ops

			// Closed settings modal pass.
			shell.SetSettingsOpen(false)
			ops.Reset()
			gtx := newTestLayoutContext(&ops, &router, winW, winH)
			dims := shell.Layout(gtx)
			if dims.Size != image.Pt(winW, winH) {
				t.Fatalf("theme %q (settings closed) dims = %v, want (%d,%d)", themeID, dims.Size, winW, winH)
			}
			router.Frame(&ops)

			// Open settings modal pass (with hex error and theme warning exercised too).
			shell.SetSettingsOpen(true)
			shell.settings.hexErr = "invalid hex color \"#zzz\": bad red channel"
			ops.Reset()
			gtx = newTestLayoutContext(&ops, &router, winW, winH)
			dims = shell.Layout(gtx)
			if dims.Size != image.Pt(winW, winH) {
				t.Fatalf("theme %q (settings open) dims = %v, want (%d,%d)", themeID, dims.Size, winW, winH)
			}
			router.Frame(&ops)

			// Live config update while open must re-resolve cleanly on next frame.
			ctrl.UpdateConfig(func(c *config.Config) {
				c.Accessibility.HighContrast = !c.Accessibility.HighContrast
				c.Fonts.Editor.Size = 16.0
			})
			ops.Reset()
			gtx = newTestLayoutContext(&ops, &router, winW, winH)
			dims = shell.Layout(gtx)
			if dims.Size != image.Pt(winW, winH) {
				t.Fatalf("theme %q (after live config update) dims = %v, want (%d,%d)", themeID, dims.Size, winW, winH)
			}
			router.Frame(&ops)
		})
	}
}

func TestShellKeyboardShortcutsToggleSettings(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops

	// Initial frame registers key filters.
	ops.Reset()
	_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
	router.Frame(&ops)

	if shell.settings.Open() {
		t.Fatal("settings modal should start closed")
	}

	// Ctrl+, opens settings modal.
	router.Queue(key.Event{Name: ",", Modifiers: key.ModCtrl, State: key.Press})
	ops.Reset()
	_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
	router.Frame(&ops)

	if !shell.settings.Open() {
		t.Fatal("expected Ctrl+, to open settings modal")
	}

	// Escape closes settings modal.
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	ops.Reset()
	_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
	router.Frame(&ops)

	if shell.settings.Open() {
		t.Fatal("expected Escape to close settings modal")
	}
}

func TestSettingsModalBlocksClicksToToolbar(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()
	shell.SetSettingsOpen(true)

	var router input.Router
	var ops op.Ops

	// Render one frame with modal open so scrim/panel hit areas are registered.
	ops.Reset()
	_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
	router.Frame(&ops)

	// Click near top-right toolbar area (outside centered dialog, on the scrim).
	pos := f32.Pt(1180, 18)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos},
	)
	ops.Reset()
	_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
	router.Frame(&ops)

	if !shell.settings.Open() {
		t.Fatal("scrim click should not leak through to underlying Settings button")
	}
	if ctrl.Snapshot().RegisterFormat != app.RegFmtHex {
		t.Fatal("scrim click should not leak through to underlying View:HEX button")
	}
}

func TestBreakpointGutterInteractionAndLayout(t *testing.T) {
	t.Parallel()

	cfg := config.DefaultConfig()
	cfg.Accessibility.UIScale = 1.25
	ctrl := app.NewController(cfg, "", "", nil, nil, nil)
	defer ctrl.Close()

	th := uitheme.Resolve(cfg, "", nil)
	g := NewBreakpointGutter(ctrl, th)
	g.SetActiveLine(2)
	g.SetTabID(ctrl.Snapshot().ActiveTabID)

	if g.ID() != "asm-breakpoints" {
		t.Errorf("ID() = %q, want asm-breakpoints", g.ID())
	}
	if g.Priority() != 200 {
		t.Errorf("Priority() = %d, want 200", g.Priority())
	}
	if g.HandleClick(-1, pointer.Mouse, 1, 0) {
		t.Error("HandleClick(-1) should return false")
	}
	if !g.HandleClick(1, pointer.Mouse, 1, 0) {
		t.Fatal("HandleClick(1) should return true")
	}
	if !ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 1) {
		t.Fatal("expected breakpoint on 0-based line 1")
	}
	if hover := g.HandleHover(1); hover == nil || hover.Text == "" {
		t.Errorf("expected hover text for active RIP line, got %+v", hover)
	}
	if hl := g.HighlightedLines(); len(hl) != 1 || hl[0].Line != 1 {
		t.Errorf("HighlightedLines() = %+v, want single highlight on line 1", hl)
	}

	var router input.Router
	var ops op.Ops
	gtx := newTestLayoutContext(&ops, &router, 24, 200)
	dims := g.Layout(gtx, gutter.GutterContext{
		Viewport: image.Rect(0, 0, 24, 200),
		Paragraphs: []gutter.Paragraph{
			{Index: 0, StartY: 20, Ascent: fixed.I(12), Descent: fixed.I(4)},
			{Index: 1, StartY: 44, Ascent: fixed.I(12), Descent: fixed.I(4)},
		},
	})
	if dims.Size != image.Pt(24, 200) {
		t.Errorf("gutter Layout dims = %v, want (24,200)", dims.Size)
	}

	// Verify NASM filename rendering branch doesn't panic.
	nasmCfg := config.DefaultConfig()
	nasmCfg.Toolchain.DefaultAssembler = string(toolchain.KindNASM)
	nasmCtrl := app.NewController(nasmCfg, "", "", nil, nil, nil)
	defer nasmCtrl.Close()
	nasmShell := NewShell(nasmCtrl, uitheme.NewFontRegistry())
	defer nasmShell.Close()
	ops.Reset()
	if got := nasmShell.Layout(newTestLayoutContext(&ops, &router, 1280, 800)); got.Size != image.Pt(1280, 800) {
		t.Errorf("NASM shell dims = %v, want (1280,800)", got.Size)
	}
}

// TestBreakpointGutterClickUsesLoadedTab: a click lands on the tab the editor
// holds even after a debugger stop made another tab active.
func TestBreakpointGutterClickUsesLoadedTab(t *testing.T) {
	t.Parallel()

	cfg := config.DefaultConfig()
	ctrl := app.NewController(cfg, "", "", nil, nil, nil)
	defer ctrl.Close()
	g := NewBreakpointGutter(ctrl, uitheme.Resolve(cfg, "", nil))

	loaded := ctrl.Snapshot().ActiveTabID
	g.SetTabID(loaded)
	other := ctrl.NewScratchTab("").ID // becomes the active tab
	g.HandleClick(2, pointer.Mouse, 1, 0)
	if !ctrl.HasBreakpoint(loaded, 2) || ctrl.HasBreakpoint(other, 2) {
		t.Fatalf("breakpoint on loaded %v / active %v, want true / false", ctrl.HasBreakpoint(loaded, 2), ctrl.HasBreakpoint(other, 2))
	}
}

func TestShellRenderPopulatedDebugAndWarnings(t *testing.T) {
	t.Parallel()

	// Configure a missing font + invalid override to exercise th.Warnings in SettingsModal.
	cfg := config.DefaultConfig()
	cfg.Fonts.Editor.Family = "NonExistentFontFamily"
	cfg.ThemeOverrides = map[string]string{"bg": "not-a-hex"}
	ctrl := app.NewController(cfg, "", "", nil, nil, nil)
	defer ctrl.Close()

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()
	if len(shell.th.Warnings) == 0 {
		t.Fatal("expected theme/font resolution warnings for invalid override and missing font")
	}

	var router input.Router
	var ops op.Ops

	// Render with SettingsModal open displaying warnings.
	shell.SetSettingsOpen(true)
	ops.Reset()
	if got := shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800)); got.Size != image.Pt(1280, 800) {
		t.Fatalf("warnings modal dims = %v, want (1280,800)", got.Size)
	}
	router.Frame(&ops)

	// Cycle register mode and render populated inspector & toolbar directly.
	ctrl.CycleRegisterFormat()
	snap := ctrl.Snapshot()
	snap.DebugState = app.DebugStopped
	snap.BinarySize = 4896
	snap.StatusKind = "ok"
	snap.StatusText = "Paused @ line 12"
	snap.Debug.RIP = 0x401000
	snap.Debug.RSP = 0x7fffffffe000
	snap.Debug.Flags = append(snap.Debug.Flags,
		debugFlag("CF", true, true),
		debugFlag("ZF", false, false),
	)
	snap.Debug.Registers = append(snap.Debug.Registers,
		debugReg("RAX", 15, true),
		debugReg("RCX", 0, false),
	)
	snap.Debug.Stack = append(snap.Debug.Stack,
		debugStack(0, 0x7fffffffe000, 0x0f),
		debugStack(8, 0x7fffffffe008, 0x401020),
	)

	ops.Reset()
	gtx := newTestLayoutContext(&ops, &router, 1280, 800)
	if dims := shell.layoutToolbar(gtx, snap); dims.Size.X != 1280 || dims.Size.Y <= 0 {
		t.Errorf("debug toolbar dims = %v, want (1280, >0)", dims.Size)
	}
	ops.Reset()
	gtx = newTestLayoutContext(&ops, &router, 460, 600)
	if dims := shell.layoutInspectorPane(gtx, snap); dims.Size.X <= 0 || dims.Size.Y <= 0 {
		t.Errorf("inspector pane dims = %v, want non-zero", dims.Size)
	}
	ops.Reset()
	gtx = newTestLayoutContext(&ops, &router, 1280, 40)
	if dims := shell.layoutStatusBar(gtx, snap); dims.Size.X != 1280 || dims.Size.Y <= 0 {
		t.Errorf("status bar dims = %v, want (1280, >0)", dims.Size)
	}
}

func TestToolbarDebugControlsFollowDebugState(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	// laidOut probes whether the toolbar lays out btn in state: the router
	// keeps focus on a tag across a frame only if that frame registered it.
	testsRunning := false
	laidOut := func(state app.DebugState, running bool, btn *widget.Clickable) bool {
		var router input.Router
		var ops op.Ops
		snap := ctrl.Snapshot()
		snap.DebugState = state
		snap.ProgramRunning = running
		snap.TestsRunning = testsRunning
		frame := func() {
			ops.Reset()
			shell.layoutToolbar(newTestLayoutContext(&ops, &router, 1280, 800), snap)
			router.Frame(&ops)
		}
		frame()
		router.Source().Execute(key.FocusCmd{Tag: btn})
		frame()
		return router.Source().Focused(btn)
	}

	// Debug shows only while idle: in a session F5 continues and the button
	// would start over from the active tab.
	tests := []struct {
		state                            app.DebugState
		running                          bool // a Run's program executes
		debug, step, interrupt, stopShow bool
	}{
		{app.DebugIdle, false, true, false, false, false},
		{app.DebugStarting, false, false, false, false, true},
		{app.DebugStopped, false, false, true, false, true},
		{app.DebugRunning, false, false, false, true, true},
		{app.DebugIdle, true, true, false, true, true},
	}
	for _, tt := range tests {
		if got := laidOut(tt.state, tt.running, &shell.btnDebug); got != tt.debug {
			t.Errorf("state %d running %v: Debug laid out = %v, want %v", tt.state, tt.running, got, tt.debug)
		}
		if got := laidOut(tt.state, tt.running, &shell.btnStep); got != tt.step {
			t.Errorf("state %d running %v: Step laid out = %v, want %v", tt.state, tt.running, got, tt.step)
		}
		if got := laidOut(tt.state, tt.running, &shell.btnInterrupt); got != tt.interrupt {
			t.Errorf("state %d running %v: Interrupt laid out = %v, want %v", tt.state, tt.running, got, tt.interrupt)
		}
		if got := laidOut(tt.state, tt.running, &shell.btnStop); got != tt.stopShow {
			t.Errorf("state %d running %v: Stop laid out = %v, want %v", tt.state, tt.running, got, tt.stopShow)
		}
	}

	// Run Testcases can be stopped but has no terminal to interrupt.
	testsRunning = true
	if !laidOut(app.DebugIdle, false, &shell.btnStop) || laidOut(app.DebugIdle, false, &shell.btnInterrupt) {
		t.Error("testcases running: want Stop without Interrupt")
	}
}

func TestConsoleInputEnabledOnlyWithProgram(t *testing.T) {
	t.Parallel()

	tests := []struct {
		state   app.DebugState
		running bool
		want    bool
	}{
		{app.DebugIdle, false, false},
		{app.DebugIdle, true, true}, // a Run's program executes
		{app.DebugStarting, false, false},
		{app.DebugStopped, false, true},
		{app.DebugRunning, false, true},
	}
	for _, tt := range tests {
		snap := app.StateSnapshot{DebugState: tt.state, ProgramRunning: tt.running}
		if got := consoleInputEnabled(snap); got != tt.want {
			t.Errorf("state %d running %v: enabled = %v, want %v", tt.state, tt.running, got, tt.want)
		}
	}
}

func debugFlag(name string, set, changed bool) debug.FlagEntry {
	return debug.FlagEntry{Name: name, Set: set, Changed: changed}
}

func debugReg(name string, val uint64, changed bool) debug.RegisterEntry {
	return debug.RegisterEntry{Name: name, Value: val, Changed: changed}
}

func debugStack(offset int, addr, val uint64) debug.StackSlot {
	return debug.StackSlot{Offset: offset, Address: addr, Value: val}
}

func TestShellModalIsolatesEditorKeyboardInput(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	const initialSrc = "mov rax, 1\n"
	mainPath := filepath.Join(dir, "main.s")
	if err := os.WriteFile(mainPath, []byte(initialSrc), 0o600); err != nil {
		t.Fatalf("WriteFile(main.s): %v", err)
	}

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	ctrl.OpenFolder(dir)
	waitForCondition(t, 2*time.Second, "workspace main.s opened", func() bool {
		return ctrl.Snapshot().ActiveRelPath == "main.s"
	})

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops

	render := func() {
		ops.Reset()
		_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}

	// Render closed frame, then click inside the editor area (right of the
	// Explorer sidebar) to give it keyboard focus.
	render()
	edPos := f32.Pt(450, 160)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: edPos},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: edPos},
	)
	render()

	// Sanity check: while modal is closed, typing reaches the focused editor
	// and marks the workspace tab dirty.
	router.Queue(key.EditEvent{Text: ";ok"})
	render()
	beforeModal := shell.editor.Text()
	if beforeModal == initialSrc {
		t.Fatalf("expected focused editor to accept input while modal is closed, text stayed %q", beforeModal)
	}
	snapBefore := ctrl.Snapshot()
	if len(snapBefore.Tabs) != 1 || !snapBefore.Tabs[0].Dirty {
		t.Fatalf("expected active workspace tab to be dirty before modal opens, tabs=%+v", snapBefore.Tabs)
	}

	// Open Settings modal and send typing, Backspace, Tab, and workspace
	// shortcuts (Ctrl+S, Ctrl+W, Ctrl+N).
	shell.SetSettingsOpen(true)
	render()

	router.Queue(
		key.EditEvent{Text: "BLOCKED"},
		key.Event{Name: key.NameDeleteBackward, State: key.Press},
		key.Event{Name: key.NameTab, State: key.Press},
		key.Event{Name: "S", Modifiers: key.ModCtrl, State: key.Press},
		key.Event{Name: "W", Modifiers: key.ModCtrl, State: key.Press},
		key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press},
	)
	render()

	if got := shell.editor.Text(); got != beforeModal {
		t.Fatalf("editor text changed while Settings modal was open: got %q, want %q", got, beforeModal)
	}
	snapAfter := ctrl.Snapshot()
	if len(snapAfter.Tabs) != 1 || snapAfter.ActiveTabID != snapBefore.ActiveTabID {
		t.Fatalf("Ctrl+W/Ctrl+N leaked through Settings modal: before=%+v after=%+v", snapBefore.Tabs, snapAfter.Tabs)
	}
	if !snapAfter.Tabs[0].Dirty {
		t.Fatal("Ctrl+S leaked through Settings modal and cleared dirty flag")
	}
	rawDisk, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatalf("ReadFile(main.s): %v", err)
	}
	if string(rawDisk) != initialSrc {
		t.Fatalf("Ctrl+S wrote to disk while Settings modal was open: got %q, want %q", string(rawDisk), initialSrc)
	}
}

func TestSettingsModalControlsAndSameFrameSync(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()
	m := shell.settings

	var router input.Router
	var ops op.Ops

	render := func() {
		ops.Reset()
		dims := shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		if dims.Size != image.Pt(1280, 800) {
			t.Fatalf("Layout dims = %v, want (1280,800)", dims.Size)
		}
		router.Frame(&ops)
	}

	// choose opens d and picks the item steps rows from the current one.
	choose := func(d *components.Dropdown, steps int) {
		t.Helper()
		d.Open()
		render()
		name := key.NameDownArrow
		if steps < 0 {
			name, steps = key.NameUpArrow, -steps
		}
		for range steps {
			router.Queue(key.Event{Name: name, State: key.Press})
		}
		router.Queue(key.Event{Name: key.NameEnter, State: key.Press})
		render()
	}

	// Open modal and verify hexEditor syncs immediately to first palette token ("bg").
	m.SetOpen(true)
	render()

	keys := config.PaletteKeys()
	if got, want := m.hexEditor.Text(), shell.th.Palette.TokenHex(keys[0]); got != want {
		t.Fatalf("initial hexEditor = %q, want %q for token %q", got, want, keys[0])
	}

	// 1. Choosing a theme updates config, shell.th, and hexEditor on the same frame.
	initialTheme := ctrl.Snapshot().Config.Theme
	choose(&m.theme, 1)
	if got := ctrl.Snapshot().Config.Theme; got == initialTheme {
		t.Fatalf("expected the next theme to change theme from %q", initialTheme)
	}
	if got, want := shell.th.Palette.ID, ctrl.Snapshot().Config.Theme; got != want {
		t.Fatalf("same-frame shell.th.Palette.ID = %q, want %q", got, want)
	}
	if got, want := m.hexEditor.Text(), shell.th.Palette.TokenHex(keys[0]); got != want {
		t.Fatalf("same-frame hexEditor after theme change = %q, want %q", got, want)
	}

	choose(&m.theme, -1)
	if got := ctrl.Snapshot().Config.Theme; got != initialTheme {
		t.Fatalf("expected the previous theme to restore %q, got %q", initialTheme, got)
	}

	// 2. High contrast toggle.
	m.btnHighContrast.Click()
	render()
	if !ctrl.Snapshot().Config.Accessibility.HighContrast {
		t.Fatal("expected HighContrast to be enabled after toggle")
	}
	if shell.th.Palette.ID != "high-contrast-dark" {
		t.Fatalf("expected same-frame high-contrast-dark palette, got %q", shell.th.Palette.ID)
	}
	m.btnHighContrast.Click()
	render()
	if ctrl.Snapshot().Config.Accessibility.HighContrast {
		t.Fatal("expected second HighContrast click to disable it")
	}

	// 3. Global UI scale and focus ring steppers.
	m.btnIncScale.Click()
	render()
	if got := ctrl.Snapshot().Config.Accessibility.UIScale; got != 1.1 {
		t.Fatalf("UIScale after +0.1 = %v, want 1.1", got)
	}
	m.btnDecScale.Click()
	render()
	if got := ctrl.Snapshot().Config.Accessibility.UIScale; got != 1.0 {
		t.Fatalf("UIScale after -0.1 = %v, want 1.0", got)
	}

	m.btnIncFocusRing.Click()
	render()
	if got := ctrl.Snapshot().Config.Accessibility.FocusRingWidthDp; got != 3.0 {
		t.Fatalf("FocusRingWidthDp after +1 = %v, want 3.0", got)
	}
	m.btnDecFocusRing.Click()
	render()
	if got := ctrl.Snapshot().Config.Accessibility.FocusRingWidthDp; got != 2.0 {
		t.Fatalf("FocusRingWidthDp after -1 = %v, want 2.0", got)
	}

	// 4. Color override: choose token key, reject invalid hex, clear on close/reopen, apply valid hex, reset.
	choose(&m.colorKey, 1)
	tokenKey := keys[1]
	if got, want := m.hexEditor.Text(), shell.th.Palette.TokenHex(tokenKey); got != want {
		t.Fatalf("hexEditor after choosing the next token (%s) = %q, want %q", tokenKey, got, want)
	}

	m.hexEditor.SetText("#zzzzzz")
	m.btnApplyColor.Click()
	render()
	if m.hexErr == "" {
		t.Fatal("expected inline hexErr for invalid hex color")
	}
	if _, exists := ctrl.Snapshot().Config.ThemeOverrides[tokenKey]; exists {
		t.Fatalf("invalid hex should not be persisted in ThemeOverrides[%q]", tokenKey)
	}

	// Close and reopen must clear hexErr and re-sync hexEditor to active palette.
	m.SetOpen(false)
	if m.hexErr != "" {
		t.Fatalf("expected SetOpen(false) to clear hexErr, got %q", m.hexErr)
	}
	m.SetOpen(true)
	render()
	if got, want := m.hexEditor.Text(), shell.th.Palette.TokenHex(tokenKey); got != want {
		t.Fatalf("hexEditor after reopen = %q, want %q", got, want)
	}

	// Apply valid hex override and confirm same-frame palette update.
	m.hexEditor.SetText("#123456")
	m.btnApplyColor.Click()
	render()
	if m.hexErr != "" {
		t.Fatalf("unexpected hexErr for valid hex: %q", m.hexErr)
	}
	if got := ctrl.Snapshot().Config.ThemeOverrides[tokenKey]; got != "#123456" {
		t.Fatalf("ThemeOverrides[%q] = %q, want #123456", tokenKey, got)
	}
	if got := shell.th.Palette.TokenHex(tokenKey); got != "#123456" {
		t.Fatalf("same-frame Palette.TokenHex(%q) = %q, want #123456", tokenKey, got)
	}

	// Reset override and confirm same-frame palette + hexEditor restoration.
	m.btnResetColor.Click()
	render()
	if _, exists := ctrl.Snapshot().Config.ThemeOverrides[tokenKey]; exists {
		t.Fatalf("expected Reset to remove ThemeOverrides[%q]", tokenKey)
	}
	if got := shell.th.Palette.TokenHex(tokenKey); got == "#123456" {
		t.Fatalf("expected same-frame Palette.TokenHex(%q) to revert from override", tokenKey)
	}
	if got, want := m.hexEditor.Text(), shell.th.Palette.TokenHex(tokenKey); got != want {
		t.Fatalf("same-frame hexEditor after Reset = %q, want %q", got, want)
	}

	// 5. Per-section font size change (SectionEditor is index 2).
	editorIdx := 2
	beforeSize := ctrl.Snapshot().Config.FontFor(config.SectionEditor).Size
	m.sectionCtrls[editorIdx].incSize.Click()
	render()
	afterSize := ctrl.Snapshot().Config.FontFor(config.SectionEditor).Size
	if afterSize != beforeSize+0.5 {
		t.Fatalf("Editor font size after +0.5 = %v, want %v", afterSize, beforeSize+0.5)
	}
	if got := float32(shell.th.Section(config.SectionEditor).Size); got != afterSize {
		t.Fatalf("same-frame resolved Editor font size = %v, want %v", got, afterSize)
	}

	// 6. Reset Defaults restores baseline config on the same frame.
	m.btnResetDefaults.Click()
	render()
	if got := ctrl.Snapshot().Config.FontFor(config.SectionEditor).Size; got != beforeSize {
		t.Fatalf("Editor font size after Reset Defaults = %v, want %v", got, beforeSize)
	}

	// 7. Close button closes modal and resets transient state.
	m.hexErr = "stale"
	m.btnClose.Click()
	render()
	if m.Open() {
		t.Fatal("expected Close button to close Settings modal")
	}
	if m.hexErr != "" || m.lastSyncKey != "" {
		t.Fatalf("expected Close to clear transient state, got hexErr=%q lastSyncKey=%q", m.hexErr, m.lastSyncKey)
	}
}

func TestShellMultiTabSyncSaveAndClose(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	const (
		srcA = ".intel_syntax noprefix\nmov rax, 1\n"
		srcB = ".intel_syntax noprefix\nmov rbx, 2\n"
	)
	pathA := filepath.Join(dir, "a.s")
	pathB := filepath.Join(dir, "b.s")
	if err := os.WriteFile(pathA, []byte(srcA), 0o600); err != nil {
		t.Fatalf("WriteFile(a.s): %v", err)
	}
	if err := os.WriteFile(pathB, []byte(srcB), 0o600); err != nil {
		t.Fatalf("WriteFile(b.s): %v", err)
	}

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	ctrl.OpenFolder(dir)
	waitForCondition(t, 2*time.Second, "workspace a.s opened", func() bool {
		return ctrl.Snapshot().ActiveRelPath == "a.s"
	})

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops

	render := func() {
		ops.Reset()
		dims := shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		if dims.Size != image.Pt(1280, 800) {
			t.Fatalf("Layout dims = %v, want (1280,800)", dims.Size)
		}
		router.Frame(&ops)
	}

	render()
	if got := shell.editor.Text(); got != srcA {
		t.Fatalf("initial editor text = %q, want %q", got, srcA)
	}

	// Focus editor and type to make a.s dirty.
	edPos := f32.Pt(450, 160)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: edPos},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: edPos},
	)
	render()

	router.Queue(key.EditEvent{Text: "; edited\n"})
	render()

	editedA := shell.editor.Text()
	if editedA == srcA || !strings.Contains(editedA, "; edited") {
		t.Fatalf("expected editor edit to update buffer, got %q", editedA)
	}
	snap := ctrl.Snapshot()
	if len(snap.Tabs) != 1 || !snap.Tabs[0].Dirty {
		t.Fatalf("expected a.s tab to be dirty after edit, tabs=%+v", snap.Tabs)
	}

	// Ctrl+S saves active file to disk and clears dirty flag.
	router.Queue(key.Event{Name: "S", Modifiers: key.ModCtrl, State: key.Press})
	render()

	diskA, err := os.ReadFile(pathA)
	if err != nil {
		t.Fatalf("ReadFile(a.s): %v", err)
	}
	if string(diskA) != editedA {
		t.Fatalf("a.s on disk = %q, want %q", string(diskA), editedA)
	}
	snap = ctrl.Snapshot()
	if len(snap.Tabs) != 1 || snap.Tabs[0].Dirty {
		t.Fatalf("expected a.s dirty flag cleared after Ctrl+S, tabs=%+v", snap.Tabs)
	}

	// Open b.s, edit it, and save via the editor info bar Save button.
	if err := ctrl.OpenFile("b.s"); err != nil {
		t.Fatalf("OpenFile(b.s): %v", err)
	}
	render()
	if got := shell.editor.Text(); got != srcB {
		t.Fatalf("editor text after opening b.s = %q, want %q", got, srcB)
	}
	if len(ctrl.Snapshot().Tabs) != 2 {
		t.Fatalf("expected 2 open tabs, got %d", len(ctrl.Snapshot().Tabs))
	}

	router.Queue(key.EditEvent{Text: "; saved-via-btn\n"})
	render()
	editedB := shell.editor.Text()
	if !strings.Contains(editedB, "; saved-via-btn") {
		t.Fatalf("expected b.s edit to apply, got %q", editedB)
	}
	shell.btnSave.Click()
	render()
	diskB, err := os.ReadFile(pathB)
	if err != nil {
		t.Fatalf("ReadFile(b.s): %v", err)
	}
	if string(diskB) != editedB {
		t.Fatalf("b.s on disk after btnSave = %q, want %q", string(diskB), editedB)
	}

	// Switch back to a.s and verify editor restores editedA.
	if !ctrl.SelectTab("a.s") {
		t.Fatal("SelectTab(a.s) returned false")
	}
	render()
	if got := shell.editor.Text(); got != editedA {
		t.Fatalf("editor text after switching back to a.s = %q, want %q", got, editedA)
	}

	// Ctrl+W closes active tab (a.s) and activates b.s.
	router.Queue(key.Event{Name: "W", Modifiers: key.ModCtrl, State: key.Press})
	render()
	snap = ctrl.Snapshot()
	if len(snap.Tabs) != 1 || snap.ActiveTabID != "b.s" {
		t.Fatalf("expected Ctrl+W to close a.s and leave b.s active, tabs=%+v active=%q", snap.Tabs, snap.ActiveTabID)
	}
	if got := shell.editor.Text(); got != editedB {
		t.Fatalf("editor text after Ctrl+W = %q, want %q", got, editedB)
	}

	// Ctrl+N opens a new scratch tab.
	router.Queue(key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press})
	render()
	snap = ctrl.Snapshot()
	if len(snap.Tabs) != 2 {
		t.Fatalf("expected Ctrl+N to open a new scratch tab, got %d tabs", len(snap.Tabs))
	}
	activeIdx := slices.IndexFunc(snap.Tabs, func(tb app.TabSummary) bool { return tb.ID == snap.ActiveTabID })
	if activeIdx < 0 || !snap.Tabs[activeIdx].Scratch {
		t.Fatalf("expected newly opened active tab to be scratch, tabs=%+v active=%q", snap.Tabs, snap.ActiveTabID)
	}

	// Ctrl+S on a scratch tab inside an open folder opens the Save As prompt.
	router.Queue(key.Event{Name: "S", Modifiers: key.ModCtrl, State: key.Press})
	render()
	if shell.explorer.mode != explorerModeSaveAs {
		t.Fatalf("expected Ctrl+S on scratch tab to open Save As prompt, got mode %v", shell.explorer.mode)
	}
	shell.explorer.ClosePrompt()

	// While an Explorer inline prompt is open, Ctrl+W and Ctrl+N must not
	// close or open editor tabs behind the prompt.
	shell.explorer.OpenNewFilePrompt()
	render()
	if shell.explorer.mode != explorerModeNewFile {
		t.Fatalf("expected explorer new-file prompt open, got mode=%v", shell.explorer.mode)
	}
	tabsBeforePrompt := ctrl.Snapshot().Tabs
	activeBeforePrompt := ctrl.Snapshot().ActiveTabID
	router.Queue(
		key.Event{Name: "W", Modifiers: key.ModCtrl, State: key.Press},
		key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press},
	)
	render()
	if got := ctrl.Snapshot(); len(got.Tabs) != len(tabsBeforePrompt) || got.ActiveTabID != activeBeforePrompt {
		t.Fatalf("Ctrl+W/Ctrl+N fired while Explorer prompt was open: before=%+v after=%+v", tabsBeforePrompt, got.Tabs)
	}

	// Escape closes an active Explorer inline prompt when Settings modal is closed.
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	render()
	if shell.explorer.mode != explorerModeNone {
		t.Fatalf("expected Escape to close explorer prompt, got mode=%v", shell.explorer.mode)
	}

	// Exercise TabBar click interactions inside Shell (TabNew, TabSelect, TabClose).
	// Compute TabBar vertical center from measured toolbar height + 1px divider,
	// and horizontal bounds from explorerSplit (20% of 1280 + 5px bar = 260) and
	// editorSplit (65% of 1015 = 660 -> editor right edge = 920).
	var measureOps op.Ops
	var measureRouter input.Router
	toolbarH := shell.layoutToolbar(newTestLayoutContext(&measureOps, &measureRouter, 1280, 800), ctrl.Snapshot()).Size.Y
	tabY := float32(toolbarH + 1 + 14)

	click := func(pt f32.Point) {
		router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pt},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pt},
		)
		render()
	}

	// 1. TabNew: click trailing "+" button at far right of TabBar (inside x=[260,920]).
	tabsBeforeNew := len(ctrl.Snapshot().Tabs)
	click(f32.Pt(904, tabY))
	if got := len(ctrl.Snapshot().Tabs); got != tabsBeforeNew+1 {
		t.Fatalf("expected TabBar '+' click to open new tab: got %d tabs, want %d", got, tabsBeforeNew+1)
	}

	// 2. TabSelect: click the first tab ("b.s") at the left edge of TabBar.
	click(f32.Pt(280, tabY))
	if got := ctrl.Snapshot().ActiveTabID; got != "b.s" {
		t.Fatalf("expected TabBar click on first tab to select b.s, got %q", got)
	}
	if got := shell.editor.Text(); got != editedB {
		t.Fatalf("expected same-frame editor sync on TabSelect to load b.s, got %q", got)
	}

	// 3. TabClose: click the "×" close button on the first tab ("b.s").
	// Scan across the first tab's trailing edge (using exact rendered layout) or
	// measure its right edge via a click just right of "b.s" text.
	tabsBeforeClose := len(ctrl.Snapshot().Tabs)
	closedFirst := false
	for x := float32(298); x <= 340; x += 6 {
		click(f32.Pt(x, tabY))
		if len(ctrl.Snapshot().Tabs) == tabsBeforeClose-1 {
			closedFirst = true
			break
		}
	}
	if !closedFirst {
		t.Fatalf("expected TabBar '×' click to close b.s tab, tabs remained %+v", ctrl.Snapshot().Tabs)
	}
	if slices.ContainsFunc(ctrl.Snapshot().Tabs, func(tb app.TabSummary) bool { return tb.ID == "b.s" }) {
		t.Fatalf("expected b.s to be removed after TabClose, tabs=%+v", ctrl.Snapshot().Tabs)
	}
}

func TestShellSameFrameEditAndShortcuts(t *testing.T) {
	t.Parallel()

	t.Run("EditAndCtrlS", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		const src = ".intel_syntax noprefix\nmov rax, 1\n"
		filePath := filepath.Join(dir, "main.s")
		if err := os.WriteFile(filePath, []byte(src), 0o600); err != nil {
			t.Fatalf("WriteFile(main.s): %v", err)
		}

		ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
		defer ctrl.Close()

		ctrl.OpenFolder(dir)
		waitForCondition(t, 2*time.Second, "workspace main.s opened", func() bool {
			return ctrl.Snapshot().ActiveRelPath == "main.s"
		})

		shell := NewShell(ctrl, uitheme.NewFontRegistry())
		defer shell.Close()

		var router input.Router
		var ops op.Ops
		render := func() {
			ops.Reset()
			_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
			router.Frame(&ops)
		}

		render()
		edPos := f32.Pt(450, 160)
		router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: edPos},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: edPos},
		)
		render()

		// Queue typing AND Ctrl+S on the exact same frame.
		router.Queue(
			key.EditEvent{Range: key.Range{Start: len(src), End: len(src)}, Text: ";tail\n"},
			key.Event{Name: "S", Modifiers: key.ModCtrl, State: key.Press},
		)
		render()

		want := src + ";tail\n"
		diskBytes, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("ReadFile(main.s): %v", err)
		}
		if string(diskBytes) != want {
			t.Fatalf("same-frame Edit+Ctrl+S wrote %q, want %q", string(diskBytes), want)
		}
		snap := ctrl.Snapshot()
		if len(snap.Tabs) != 1 || snap.Tabs[0].Dirty {
			t.Fatalf("expected Dirty == false after same-frame Edit+Ctrl+S, tabs=%+v", snap.Tabs)
		}
	})

	t.Run("EditAndCtrlN", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		const src = ".intel_syntax noprefix\nmov rax, 1\n"
		if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte(src), 0o600); err != nil {
			t.Fatalf("WriteFile(main.s): %v", err)
		}

		ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
		defer ctrl.Close()

		ctrl.OpenFolder(dir)
		waitForCondition(t, 2*time.Second, "workspace main.s opened", func() bool {
			return ctrl.Snapshot().ActiveRelPath == "main.s"
		})

		shell := NewShell(ctrl, uitheme.NewFontRegistry())
		defer shell.Close()

		var router input.Router
		var ops op.Ops
		render := func() {
			ops.Reset()
			_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
			router.Frame(&ops)
		}

		render()
		edPos := f32.Pt(450, 160)
		router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: edPos},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: edPos},
		)
		render()

		// Queue typing AND Ctrl+N on the exact same frame.
		router.Queue(
			key.EditEvent{Range: key.Range{Start: len(src), End: len(src)}, Text: ";old\n"},
			key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press},
		)
		render()

		// New scratch tab must be active and must NOT contain ";old".
		snap := ctrl.Snapshot()
		if len(snap.Tabs) != 2 {
			t.Fatalf("expected 2 tabs after same-frame Edit+Ctrl+N, got %d", len(snap.Tabs))
		}
		if strings.Contains(shell.editor.Text(), ";old") {
			t.Fatalf("old tab keystroke leaked into new scratch tab: %q", shell.editor.Text())
		}

		// Switching back to main.s must preserve ";old".
		if !ctrl.SelectTab("main.s") {
			t.Fatal("SelectTab(main.s) returned false")
		}
		render()
		if want := src + ";old\n"; shell.editor.Text() != want {
			t.Fatalf("old tab main.s text = %q, want %q", shell.editor.Text(), want)
		}
	})
}

func TestShellSyntaxFlavorIndicator(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	const (
		intelGAS = ".intel_syntax noprefix\n.global _start\n_start:\n    mov rax, 60\n    syscall\n"
		attGAS   = ".global _start\n_start:\n    movq $1, %rax\n    syscall\n"
	)
	if err := os.WriteFile(filepath.Join(dir, "intel.s"), []byte(intelGAS), 0o600); err != nil {
		t.Fatalf("WriteFile(intel.s): %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "att.s"), []byte(attGAS), 0o600); err != nil {
		t.Fatalf("WriteFile(att.s): %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.Toolchain.DefaultAssembler = string(toolchain.KindGAS)
	backends := []toolchain.Backend{
		stubToolchainBackend{kind: toolchain.KindGAS},
		stubToolchainBackend{kind: toolchain.KindNASM},
	}
	ctrl := app.NewController(cfg, "", "", backends, nil, nil)
	defer ctrl.Close()

	ctrl.OpenFolder(dir)
	waitForCondition(t, 2*time.Second, "workspace opened", func() bool {
		return ctrl.Snapshot().WorkspaceRoot != ""
	})
	if err := ctrl.OpenFile("intel.s"); err != nil {
		t.Fatalf("OpenFile(intel.s): %v", err)
	}

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops
	render := func() {
		ops.Reset()
		dims := shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		if dims.Size != image.Pt(1280, 800) {
			t.Fatalf("Layout dims = %v, want (1280,800)", dims.Size)
		}
		router.Frame(&ops)
	}

	// 1. GAS with .intel_syntax noprefix -> Intel.
	render()
	if shell.syntaxFlavor != lang.SyntaxIntel {
		t.Fatalf("GAS .intel_syntax flavor = %q, want %q", shell.syntaxFlavor, lang.SyntaxIntel)
	}

	// 1b. Live edit replacing buffer with AT&T source flips cached flavor via ChangeEvent.
	edPos := f32.Pt(450, 160)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: edPos},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: edPos},
	)
	render()
	router.Queue(key.EditEvent{
		Range: key.Range{Start: 0, End: len(intelGAS)},
		Text:  "movq $1, %rax\n",
	})
	render()
	if shell.syntaxFlavor != lang.SyntaxATT {
		t.Fatalf("GAS flavor after live AT&T edit = %q, want %q (editor text=%q)", shell.syntaxFlavor, lang.SyntaxATT, shell.editor.Text())
	}

	// 2. Switching to GAS AT&T source -> AT&T.
	if err := ctrl.OpenFile("att.s"); err != nil {
		t.Fatalf("OpenFile(att.s): %v", err)
	}
	render()
	if shell.syntaxFlavor != lang.SyntaxATT {
		t.Fatalf("GAS AT&T flavor = %q, want %q", shell.syntaxFlavor, lang.SyntaxATT)
	}

	// 3. Cycling assembler via toolbar button to NASM -> Intel while preserving workspace file text.
	shell.btnAsm.Click()
	render()
	if got := ctrl.Snapshot().Assembler; got != toolchain.KindNASM {
		t.Fatalf("Assembler after btnAsm click = %q, want %q", got, toolchain.KindNASM)
	}
	if shell.syntaxFlavor != lang.SyntaxIntel {
		t.Fatalf("NASM flavor = %q, want %q", shell.syntaxFlavor, lang.SyntaxIntel)
	}
	if got := shell.editor.Text(); got != attGAS {
		t.Fatalf("btnAsm click should preserve workspace file text, got %q want %q", got, attGAS)
	}

	// 4. Toolbar & status bar render cleanly with active flavor.
	snap := ctrl.Snapshot()
	ops.Reset()
	if dims := shell.layoutToolbar(newTestLayoutContext(&ops, &router, 1280, 800), snap); dims.Size.X != 1280 || dims.Size.Y <= 0 {
		t.Errorf("toolbar dims = %v, want (1280, >0)", dims.Size)
	}
	ops.Reset()
	if dims := shell.layoutStatusBar(newTestLayoutContext(&ops, &router, 1280, 40), snap); dims.Size.X != 1280 || dims.Size.Y <= 0 {
		t.Errorf("status bar dims = %v, want (1280, >0)", dims.Size)
	}
}

func TestShellResizableSplitsLayout(t *testing.T) {
	t.Parallel()

	themes := []string{
		"tokyo-night",
		"gruvbox-dark",
		"paper-light",
		"high-contrast-dark",
		"high-contrast-light",
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte(".intel_syntax noprefix\nmov rax, 1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(main.s): %v", err)
	}

	for _, themeID := range themes {
		t.Run(themeID, func(t *testing.T) {
			t.Parallel()

			cfg := customFontTestConfig(themeID)
			ctrl := app.NewController(cfg, "", "", nil, nil, nil)
			defer ctrl.Close()

			ctrl.OpenFolder(dir)
			waitForCondition(t, 2*time.Second, "workspace opened", func() bool {
				return ctrl.Snapshot().ActiveRelPath == "main.s"
			})

			shell := NewShell(ctrl, uitheme.NewFontRegistry())
			defer shell.Close()

			var router input.Router
			var ops op.Ops

			// Initial split ratios render cleanly.
			ops.Reset()
			dims := shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
			if dims.Size != image.Pt(1280, 800) {
				t.Fatalf("initial split layout dims = %v, want (1280,800)", dims.Size)
			}
			router.Frame(&ops)

			// Adjust all three split ratios (including extreme values clamped by MinRatio/MaxRatio).
			shell.verticalSplit.Ratio = 0.60
			shell.explorerSplit.Ratio = 0.30
			shell.editorSplit.Ratio = 0.55
			ops.Reset()
			dims = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
			if dims.Size != image.Pt(1280, 800) {
				t.Fatalf("adjusted split layout dims = %v, want (1280,800)", dims.Size)
			}
			router.Frame(&ops)

			// Out-of-range ratios clamp safely without panicking.
			shell.verticalSplit.Ratio = 0.99
			shell.explorerSplit.Ratio = 0.01
			shell.editorSplit.Ratio = 0.99
			ops.Reset()
			dims = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
			if dims.Size != image.Pt(1280, 800) {
				t.Fatalf("clamped split layout dims = %v, want (1280,800)", dims.Size)
			}
			router.Frame(&ops)

			if shell.verticalSplit.Ratio != 0.88 {
				t.Errorf("verticalSplit.Ratio = %v, want clamped 0.88", shell.verticalSplit.Ratio)
			}
			if shell.explorerSplit.Ratio != 0.12 {
				t.Errorf("explorerSplit.Ratio = %v, want clamped 0.12", shell.explorerSplit.Ratio)
			}
			if shell.editorSplit.Ratio != 0.85 {
				t.Errorf("editorSplit.Ratio = %v, want clamped 0.85", shell.editorSplit.Ratio)
			}
		})
	}
}

func TestShellUnsavedChangesPromptGuardsCloseAndQuit(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for _, name := range []string{"a.s", "b.s"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("; saved\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.OpenFolder(dir)
	waitForCondition(t, 2*time.Second, "workspace a.s opened", func() bool {
		return ctrl.Snapshot().ActiveRelPath == "a.s"
	})
	if err := ctrl.OpenFile("b.s"); err != nil {
		t.Fatalf("OpenFile(b.s): %v", err)
	}
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; edited b\n")

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()
	quits := 0
	shell.OnQuit = func() { quits++ }

	var router input.Router
	var ops op.Ops
	render := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
	render()

	// Ctrl+W on the dirty tab opens the prompt instead of closing it.
	router.Queue(key.Event{Name: "W", Modifiers: key.ModCtrl, State: key.Press})
	render()
	snap := ctrl.Snapshot()
	if snap.Unsaved == nil || len(snap.Tabs) != 2 {
		t.Fatalf("after Ctrl+W on dirty tab: unsaved=%+v tabs=%d, want prompt and both tabs", snap.Unsaved, len(snap.Tabs))
	}

	// While the prompt is open other shortcuts are ignored; Escape cancels.
	router.Queue(key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press})
	render()
	if got := len(ctrl.Snapshot().Tabs); got != 2 {
		t.Fatalf("Ctrl+N ran behind the prompt: %d tabs", got)
	}
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	render()
	snap = ctrl.Snapshot()
	if snap.Unsaved != nil || snap.ActiveContent != "; edited b\n" {
		t.Fatalf("after Escape: unsaved=%+v content=%q, want prompt gone and edits kept", snap.Unsaved, snap.ActiveContent)
	}

	// Discard closes the tab without writing it.
	router.Queue(key.Event{Name: "W", Modifiers: key.ModCtrl, State: key.Press})
	render()
	shell.unsaved.btnDiscard.Click()
	render()
	snap = ctrl.Snapshot()
	if snap.Unsaved != nil || len(snap.Tabs) != 1 || snap.ActiveTabID != "a.s" {
		t.Fatalf("after Discard: unsaved=%+v tabs=%+v", snap.Unsaved, snap.Tabs)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "b.s")); err != nil || string(data) != "; saved\n" {
		t.Fatalf("b.s on disk = %q, %v; want it untouched", data, err)
	}

	// A window close with unsaved edits is held until Save, then quits.
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; edited a\n")
	if ctrl.RequestQuit() {
		t.Fatal("RequestQuit() = true with unsaved edits")
	}
	render()
	shell.unsaved.btnSave.Click()
	render()
	if quits != 1 {
		t.Fatalf("OnQuit calls = %d, want 1 after Save", quits)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "a.s")); err != nil || string(data) != "; edited a\n" {
		t.Fatalf("a.s on disk = %q, %v; want the saved edit", data, err)
	}
}

func TestConsoleFollowsNewOutputOnlyAtEnd(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
	lastVisible := func() int {
		p := shell.consoleList.Position
		return p.First + p.Count - 1
	}
	appendLines := func(n int) {
		for i := range n {
			ctrl.AppendLog(strings.Repeat("x", i%7))
		}
	}

	ctrl.ClearLogs()
	frame()
	appendLines(200)
	frame()
	if got, want := lastVisible(), len(ctrl.Snapshot().Logs)-1; got != want {
		t.Fatalf("at end: last visible line = %d, want %d", got, want)
	}
	appendLines(50)
	frame()
	if got, want := lastVisible(), len(ctrl.Snapshot().Logs)-1; got != want {
		t.Fatalf("after new output: last visible line = %d, want %d", got, want)
	}

	// Scrolled up to read history: new output must not yank the view.
	shell.consoleList.ScrollTo(10)
	frame()
	appendLines(20)
	frame()
	if got := shell.consoleList.Position.First; got != 10 {
		t.Fatalf("scrolled up: first visible line = %d, want 10", got)
	}

	// A short log stays top-aligned.
	ctrl.ClearLogs()
	ctrl.AppendLog("one", "two")
	frame()
	if p := shell.consoleList.Position; p.First != 0 || p.Offset != 0 {
		t.Fatalf("short log position = %+v, want top-aligned", p)
	}
}

// gvcode closes brackets as you type and skips over the one it added. For quotes
// it adds one but never skips it, which leaves an extra quote, so that is off.
func TestTypedQuotesStayBalanced(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.frame()
	ts.focus(ts.shell.editor)
	ts.frame()
	const typed = `cmp al, 'a' "b" [c]`
	ts.shell.editor.SetText("")
	for _, r := range typed {
		at, _ := ts.shell.editor.Selection()
		ts.router.Queue(key.EditEvent{Range: key.Range{Start: at, End: at}, Text: string(r)})
		ts.frame()
	}
	if got := ts.shell.editor.Text(); got != typed {
		t.Errorf("typed %q, editor holds %q", typed, got)
	}
}
