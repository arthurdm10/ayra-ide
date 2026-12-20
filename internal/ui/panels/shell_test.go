package panels

import (
	"image"
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/oligo/gvcode/gutter"
	"golang.org/x/image/math/fixed"
)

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

			ctrl.ToggleBreakpoint(3)
			ctrl.AppendLog("stdout │ Hello from x86-64 Assembly!", "stderr │ sample warning", "[debug] paused at _start")

			fonts := uitheme.NewFontRegistry()
			shell := NewShell(ctrl, fonts)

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
	if ctrl.Snapshot().ShowDecimal {
		t.Fatal("scrim click should not leak through to underlying View:HEX/DEC button")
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
	if !ctrl.HasBreakpoint(1) {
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
	ops.Reset()
	if got := nasmShell.Layout(newTestLayoutContext(&ops, &router, 1280, 800)); got.Size != image.Pt(1280, 800) {
		t.Errorf("NASM shell dims = %v, want (1280,800)", got.Size)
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

	// Toggle decimal mode and render populated inspector & toolbar directly.
	ctrl.ToggleRegisterDecimal()
	snap := ctrl.Snapshot()
	snap.Debugging = true
	snap.BinarySize = 4896
	snap.StatusKind = "ok"
	snap.StatusText = "Paused @ line 12"
	snap.Debug.Running = true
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

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	shell.editor.SetText("mov rax, 1\n")

	var router input.Router
	var ops op.Ops

	render := func() {
		ops.Reset()
		_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}

	// Render closed frame, then click inside the editor area to give it keyboard focus.
	render()
	edPos := f32.Pt(200, 140)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: edPos},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: edPos},
	)
	render()

	// Sanity check: while modal is closed, typing reaches the focused editor.
	router.Queue(key.EditEvent{Text: ";ok"})
	render()
	beforeModal := shell.editor.Text()
	if beforeModal == "mov rax, 1\n" {
		t.Fatalf("expected focused editor to accept input while modal is closed, text stayed %q", beforeModal)
	}

	// Open Settings modal and send typing, Backspace, and Tab events.
	shell.SetSettingsOpen(true)
	render()

	router.Queue(
		key.EditEvent{Text: "BLOCKED"},
		key.Event{Name: key.NameDeleteBackward, State: key.Press},
		key.Event{Name: key.NameTab, State: key.Press},
	)
	render()

	if got := shell.editor.Text(); got != beforeModal {
		t.Fatalf("editor text changed while Settings modal was open: got %q, want %q", got, beforeModal)
	}
}

func TestSettingsModalControlsAndSameFrameSync(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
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

	// Open modal and verify hexEditor syncs immediately to first palette token ("bg").
	m.SetOpen(true)
	render()

	keys := config.PaletteKeys()
	if got, want := m.hexEditor.Text(), shell.th.Palette.TokenHex(keys[0]); got != want {
		t.Fatalf("initial hexEditor = %q, want %q for token %q", got, want, keys[0])
	}

	// 1. Theme cycling updates config, shell.th, and hexEditor on the same frame.
	initialTheme := ctrl.Snapshot().Config.Theme
	m.btnNextTheme.Click()
	render()
	if got := ctrl.Snapshot().Config.Theme; got == initialTheme {
		t.Fatalf("expected NextTheme to change theme from %q", initialTheme)
	}
	if got, want := shell.th.Palette.ID, ctrl.Snapshot().Config.Theme; got != want {
		t.Fatalf("same-frame shell.th.Palette.ID = %q, want %q", got, want)
	}
	if got, want := m.hexEditor.Text(), shell.th.Palette.TokenHex(keys[0]); got != want {
		t.Fatalf("same-frame hexEditor after theme change = %q, want %q", got, want)
	}

	m.btnPrevTheme.Click()
	render()
	if got := ctrl.Snapshot().Config.Theme; got != initialTheme {
		t.Fatalf("expected PrevTheme to restore %q, got %q", initialTheme, got)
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

	// 4. Color override: cycle token key, reject invalid hex, clear on close/reopen, apply valid hex, reset.
	m.btnNextColorKey.Click()
	render()
	tokenKey := keys[1]
	if got, want := m.hexEditor.Text(), shell.th.Palette.TokenHex(tokenKey); got != want {
		t.Fatalf("hexEditor after NextColorKey (%s) = %q, want %q", tokenKey, got, want)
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
