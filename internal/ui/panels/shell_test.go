package panels

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/filedialog"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"github.com/oligo/gvcode/gutter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			require.Equal(t, image.Pt(winW, winH), dims.Size, "theme %q (settings closed) dims", themeID)
			router.Frame(&ops)

			// Open settings modal pass (with hex error and theme warning exercised too).
			shell.SetSettingsOpen(true)
			for tab, name := range settingsTabs {
				shell.settings.selectTab(settingsTab(tab))
				shell.settings.hexErr = "invalid hex color \"#zzz\": bad red channel"
				ops.Reset()
				gtx = newTestLayoutContext(&ops, &router, winW, winH)
				dims = shell.Layout(gtx)
				require.Equal(t, image.Pt(winW, winH), dims.Size, "theme %q (settings open on %s) dims", themeID, name)
				router.Frame(&ops)
			}

			// Live config update while open must re-resolve cleanly on next frame.
			ctrl.UpdateConfig(func(c *config.Config) {
				c.Accessibility.HighContrast = !c.Accessibility.HighContrast
				c.Fonts.Editor.Size = 16.0
			})
			ops.Reset()
			gtx = newTestLayoutContext(&ops, &router, winW, winH)
			dims = shell.Layout(gtx)
			require.Equal(t, image.Pt(winW, winH), dims.Size, "theme %q (after live config update) dims", themeID)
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

	require.False(t, shell.settings.Open(), "settings modal should start closed")

	// Ctrl+, opens settings modal.
	router.Queue(key.Event{Name: ",", Modifiers: key.ModCtrl, State: key.Press})
	ops.Reset()
	_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
	router.Frame(&ops)

	require.True(t, shell.settings.Open(), "expected Ctrl+, to open settings modal")

	// Escape closes settings modal.
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	ops.Reset()
	_ = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
	router.Frame(&ops)

	require.False(t, shell.settings.Open(), "expected Escape to close settings modal")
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

	require.True(t, shell.settings.Open(), "scrim click should not leak through to underlying Settings button")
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

	assert.Equal(t, "asm-breakpoints", g.ID(), "ID()")
	assert.Equal(t, 200, g.Priority())
	assert.False(t, g.HandleClick(-1, pointer.Mouse, 1, 0), "HandleClick(-1) should return false")
	require.True(t, g.HandleClick(1, pointer.Mouse, 1, 0), "HandleClick(1) should return true")
	require.True(t, ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 1), "expected breakpoint on 0-based line 1")
	hover := g.HandleHover(1)
	if assert.NotNil(t, hover, "expected hover text for active RIP line") {
		assert.NotEmpty(t, hover.Text, "expected hover text for active RIP line")
	}
	hl := g.HighlightedLines()
	if assert.Len(t, hl, 1) {
		assert.Equal(t, 1, hl[0].Line)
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
	assert.Equal(t, image.Pt(24, 200), dims.Size, "gutter Layout dims")

	// Verify NASM filename rendering branch doesn't panic.
	nasmCfg := config.DefaultConfig()
	nasmCfg.Toolchain.DefaultAssembler = string(toolchain.KindNASM)
	nasmCtrl := app.NewController(nasmCfg, "", "", nil, nil, nil)
	defer nasmCtrl.Close()
	nasmShell := NewShell(nasmCtrl, uitheme.NewFontRegistry())
	defer nasmShell.Close()
	ops.Reset()
	assert.Equal(t, image.Pt(1280, 800), nasmShell.Layout(newTestLayoutContext(&ops, &router, 1280, 800)).Size, "NASM shell dims")
}

// TestBreakpointGutterClickUsesLoadedTab: a click lands on the tab the editor
// holds even after a debugger stop made another tab active.
func TestFlavorLabel(t *testing.T) {
	for _, tt := range []struct {
		source lang.SyntaxFlavor
		disasm string
		want   string
		intel  bool
	}{
		{lang.SyntaxIntel, "", "Intel", true},
		{lang.SyntaxATT, "intel", "Intel", true}, // a session's flavor wins
		{lang.SyntaxIntel, "att", "AT&T", false},
		{"", "", "AT&T", false},
	} {
		label, intel := flavorLabel(tt.source, tt.disasm)
		assert.Equal(t, tt.want, label, "%+v", tt)
		assert.Equal(t, tt.intel, intel, "%+v", tt)
	}
}

func TestBreakpointCountLabel(t *testing.T) {
	ts := newTestShell(t, nil)
	id := ts.ctrl.Snapshot().ActiveTabID
	ts.ctrl.ToggleBreakpoint(id, 0)
	ts.settle()
	assert.Contains(t, labels(&ts.router), "1 breakpoint")
	ts.ctrl.ToggleBreakpoint(id, 1)
	ts.settle()
	assert.Contains(t, labels(&ts.router), "2 breakpoints")
}

func TestMarkerCenters(t *testing.T) {
	bp, rip := markerCenters(18, false)
	assert.Equal(t, []float32{9, 9}, []float32{bp, rip}, "one marker is centered")
	bp, rip = markerCenters(18, true)
	assert.Equal(t, []float32{4.5, 13.5}, []float32{bp, rip}, "two markers share the width")
}

func TestBreakpointGutterDrawsEveryMark(t *testing.T) {
	t.Parallel()

	cfg := config.DefaultConfig()
	ctrl := app.NewController(cfg, "", "", nil, nil, nil)
	defer ctrl.Close()
	id := ctrl.Snapshot().ActiveTabID
	for line, opts := range []app.BreakpointOptions{{}, {Condition: "$rcx == 2"}, {Disabled: true}} {
		require.NoError(t, ctrl.SetBreakpointOptions(id, line, opts))
	}
	g := NewBreakpointGutter(ctrl, uitheme.Resolve(cfg, "", nil))
	g.SetTabID(id)
	g.SetActiveLine(2)

	paragraphs := make([]gutter.Paragraph, 4)
	for i := range paragraphs {
		paragraphs[i] = gutter.Paragraph{Index: i, StartY: 20 + 24*i, Ascent: fixed.I(12), Descent: fixed.I(4)}
	}
	var router input.Router
	var ops op.Ops
	size := image.Pt(18, 200)
	dims := g.Layout(newTestLayoutContext(&ops, &router, size.X, size.Y), gutter.GutterContext{
		Viewport: image.Rectangle{Max: size}, Paragraphs: paragraphs, CurrentLine: 3,
	})
	require.Equal(t, size, dims.Size)
}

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
	require.True(t, ctrl.HasBreakpoint(loaded, 2), "breakpoint on the loaded tab")
	require.False(t, ctrl.HasBreakpoint(other, 2), "breakpoint on the active tab")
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
	require.NotEmpty(t, shell.th.Warnings, "expected theme/font resolution warnings for invalid override and missing font")

	var router input.Router
	var ops op.Ops

	// Render with SettingsModal open displaying warnings.
	shell.SetSettingsOpen(true)
	ops.Reset()
	require.Equal(t, image.Pt(1280, 800), shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800)).Size, "warnings modal dims")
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
	dims := shell.layoutToolbar(gtx, snap)
	assert.Equal(t, 1280, dims.Size.X, "debug toolbar dims")
	assert.Positive(t, dims.Size.Y, "debug toolbar dims")
	ops.Reset()
	gtx = newTestLayoutContext(&ops, &router, 460, 600)
	dims = shell.layoutInspectorPane(gtx, snap)
	assert.Positive(t, dims.Size.X, "inspector pane dims")
	assert.Positive(t, dims.Size.Y, "inspector pane dims")
	ops.Reset()
	gtx = newTestLayoutContext(&ops, &router, 1280, 40)
	dims = shell.layoutStatusBar(gtx, snap)
	assert.Equal(t, 1280, dims.Size.X, "status bar dims")
	assert.Positive(t, dims.Size.Y, "status bar dims")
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
		assert.Equal(t, tt.debug, laidOut(tt.state, tt.running, &shell.btnDebug), "state %d running %v: Debug laid out", tt.state, tt.running)
		assert.Equal(t, tt.step, laidOut(tt.state, tt.running, &shell.btnStep), "state %d running %v: Step laid out", tt.state, tt.running)
		assert.Equal(t, tt.interrupt, laidOut(tt.state, tt.running, &shell.btnInterrupt), "state %d running %v: Interrupt laid out", tt.state, tt.running)
		assert.Equal(t, tt.stopShow, laidOut(tt.state, tt.running, &shell.btnStop), "state %d running %v: Stop laid out", tt.state, tt.running)
	}

	// Run Testcases can be stopped but has no terminal to interrupt.
	testsRunning = true
	if assert.True(t, laidOut(app.DebugIdle, false, &shell.btnStop), "testcases running: want Stop without Interrupt") {
		assert.False(t, laidOut(app.DebugIdle, false, &shell.btnInterrupt), "testcases running: want Stop without Interrupt")
	}
}

// Narrow windows and high zoom leave the debug buttons less width than they need.
func TestDebugToolbarFits(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{1280, 800, 1}, {960, 800, 1}, {860, 540, 1}, {1280, 800, 1.5}, {1280, 800, 2.5}} {
		t.Run(fmt.Sprintf("%dx%d@%v", tt.w, tt.h, tt.scale), func(t *testing.T) {
			ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = tt.scale })
			ts.w, ts.h = tt.w, tt.h
			startStoppedWithRichSnap(t, ts, debug.Snapshot{
				Line:   1,
				RIP:    0x401000,
				Record: debug.RecordStatus{Mode: debug.RecordFull},
			})
			ts.settle()
			window := image.Rect(0, 0, tt.w, tt.h)
			named := func(label, key string) image.Rectangle {
				if slices.Contains(labels(&ts.router), label+key) {
					return ts.lastBounds(label + key) // only an icon shows
				}
				return ts.lastBounds(label)
			}
			step := named("Step", " (F11)")
			for l, key := range map[string]string{"Next": " (F10)", "Continue": " (F5)", "Stop": " (Shift+F5)", "←Cont": ""} {
				b := named(l, key)
				assert.True(t, b.In(window), "%s at %v is outside the window", l, b)
				assert.InDelta(t, step.Dy(), b.Dy(), 4, "%s wraps inside its button", l)
			}
			assert.Less(t, ts.lastBounds("←Cont").Max.Y, tt.h/2, "toolbar takes over the window")
		})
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
		assert.Equal(t, tt.want, consoleInputEnabled(snap), "state %d running %v: enabled", tt.state, tt.running)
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
	require.NoError(t, os.WriteFile(mainPath, []byte(initialSrc), 0o600), "WriteFile(main.s)")

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "workspace main.s opened", func() bool {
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
	require.NotEqual(t, initialSrc, beforeModal, "expected focused editor to accept input while modal is closed, text stayed")
	snapBefore := ctrl.Snapshot()
	require.Len(t, snapBefore.Tabs, 1, "expected active workspace tab to be dirty before modal opens, tabs=%+v", snapBefore.Tabs)
	require.True(t, snapBefore.Tabs[0].Dirty, "expected active workspace tab to be dirty before modal opens, tabs=%+v", snapBefore.Tabs)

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

	require.Equal(t, beforeModal, shell.editor.Text(), "editor text changed while Settings modal was open")
	snapAfter := ctrl.Snapshot()
	require.Len(t, snapAfter.Tabs, 1, "Ctrl+W/Ctrl+N leaked through Settings modal: before=%+v after", snapBefore.Tabs)
	require.Equal(t, snapBefore.ActiveTabID, snapAfter.ActiveTabID, "Ctrl+W/Ctrl+N leaked through Settings modal: before=%+v after", snapBefore.Tabs)
	require.True(t, snapAfter.Tabs[0].Dirty, "Ctrl+S leaked through Settings modal and cleared dirty flag")
	rawDisk, err := os.ReadFile(mainPath)
	require.NoError(t, err, "ReadFile(main.s)")
	require.Equal(t, initialSrc, string(rawDisk), "Ctrl+S wrote to disk while Settings modal was open")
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
		require.Equal(t, image.Pt(1280, 800), dims.Size, "Layout dims")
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
	require.Equal(t, shell.th.Palette.TokenHex(keys[0]), m.hexEditor.Text(), "initial hexEditor for token %q", keys[0])

	// 1. Choosing a theme updates config, shell.th, and hexEditor on the same frame.
	initialTheme := ctrl.Snapshot().Config.Theme
	choose(&m.theme, 1)
	require.NotEqual(t, initialTheme, ctrl.Snapshot().Config.Theme, "expected the next theme to change theme")
	got, want := shell.th.Palette.ID, ctrl.Snapshot().Config.Theme
	require.Equal(t, want, got, "same-frame shell.th.Palette.ID")
	got, want = m.hexEditor.Text(), shell.th.Palette.TokenHex(keys[0])
	require.Equal(t, want, got, "same-frame hexEditor after theme change")

	choose(&m.theme, -1)
	require.Equal(t, initialTheme, ctrl.Snapshot().Config.Theme, "expected the previous theme to restore")

	// 2. High contrast toggle.
	m.btnHighContrast.Click()
	render()
	require.True(t, ctrl.Snapshot().Config.Accessibility.HighContrast, "expected HighContrast to be enabled after toggle")
	require.Equal(t, "high-contrast-dark", shell.th.Palette.ID, "expected same-frame high-contrast-dark palette")
	m.btnHighContrast.Click()
	render()
	require.False(t, ctrl.Snapshot().Config.Accessibility.HighContrast, "expected second HighContrast click to disable it")

	// 3. Global UI scale and focus ring steppers.
	m.btnIncScale.Click()
	render()
	require.Equal(t, float32(1.1), ctrl.Snapshot().Config.Accessibility.UIScale, "UIScale after +0.1")
	m.btnDecScale.Click()
	render()
	require.Equal(t, float32(1.0), ctrl.Snapshot().Config.Accessibility.UIScale, "UIScale after -0.1")

	m.btnIncFocusRing.Click()
	render()
	require.Equal(t, float32(3.0), ctrl.Snapshot().Config.Accessibility.FocusRingWidthDp, "FocusRingWidthDp after +1")
	m.btnDecFocusRing.Click()
	render()
	require.Equal(t, float32(2.0), ctrl.Snapshot().Config.Accessibility.FocusRingWidthDp, "FocusRingWidthDp after -1")

	// 4. Color override: choose token key, reject invalid hex, clear on close/reopen, apply valid hex, reset.
	m.selectTab(tabColors)
	choose(&m.colorKey, 1)
	tokenKey := keys[1]
	got, want = m.hexEditor.Text(), shell.th.Palette.TokenHex(tokenKey)
	require.Equal(t, want, got, "hexEditor after choosing the next token (%s)", tokenKey)

	m.hexEditor.SetText("#zzzzzz")
	m.btnApplyColor.Click()
	render()
	require.NotEmpty(t, m.hexErr, "expected inline hexErr for invalid hex color")
	_, exists := ctrl.Snapshot().Config.ThemeOverrides[tokenKey]
	require.False(t, exists, "invalid hex should not be persisted in ThemeOverrides[%q]", tokenKey)

	// Close and reopen must clear hexErr and re-sync hexEditor to active palette.
	m.SetOpen(false)
	require.Empty(t, m.hexErr, "expected SetOpen(false) to clear hexErr")
	m.SetOpen(true)
	render()
	got, want = m.hexEditor.Text(), shell.th.Palette.TokenHex(tokenKey)
	require.Equal(t, want, got, "hexEditor after reopen")

	// Apply valid hex override and confirm same-frame palette update.
	m.hexEditor.SetText("#123456")
	m.btnApplyColor.Click()
	render()
	require.Empty(t, m.hexErr, "unexpected hexErr for valid hex")
	got = ctrl.Snapshot().Config.ThemeOverrides[tokenKey]
	require.Equal(t, "#123456", got, "ThemeOverrides[%q] = %q, want #123456", tokenKey, got)
	got = shell.th.Palette.TokenHex(tokenKey)
	require.Equal(t, "#123456", got, "same-frame Palette.TokenHex(%q) = %q, want #123456", tokenKey, got)

	// Reset override and confirm same-frame palette + hexEditor restoration.
	m.btnResetColor.Click()
	render()
	_, exists = ctrl.Snapshot().Config.ThemeOverrides[tokenKey]
	require.False(t, exists, "expected Reset to remove ThemeOverrides[%q]", tokenKey)
	require.NotEqual(t, "#123456", shell.th.Palette.TokenHex(tokenKey), "expected same-frame Palette.TokenHex(%q) to revert from override", tokenKey)
	got, want = m.hexEditor.Text(), shell.th.Palette.TokenHex(tokenKey)
	require.Equal(t, want, got, "same-frame hexEditor after Reset")

	// 5. Per-section font size change (SectionEditor is index 2).
	editorIdx := 2
	beforeSize := ctrl.Snapshot().Config.FontFor(config.SectionEditor).Size
	m.sectionCtrls[editorIdx].incSize.Click()
	render()
	afterSize := ctrl.Snapshot().Config.FontFor(config.SectionEditor).Size
	require.Equal(t, beforeSize+0.5, afterSize, "Editor font size after +0.5")
	require.Equal(t, afterSize, float32(shell.th.Section(config.SectionEditor).Size), "same-frame resolved Editor font size")

	// 6. Reset Defaults restores baseline config on the same frame.
	m.btnResetDefaults.Click()
	render()
	require.Equal(t, beforeSize, ctrl.Snapshot().Config.FontFor(config.SectionEditor).Size, "Editor font size after Reset Defaults")

	// 7. Close button closes modal and resets transient state.
	m.hexErr = "stale"
	m.btnClose.Click()
	render()
	require.False(t, m.Open(), "expected Close button to close Settings modal")
	require.Empty(t, m.hexErr, "expected Close to clear transient state, got hexErr")
	require.Empty(t, m.lastSyncKey, "expected Close to clear transient state, got hexErr")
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
	require.NoError(t, os.WriteFile(pathA, []byte(srcA), 0o600), "WriteFile(a.s)")
	require.NoError(t, os.WriteFile(pathB, []byte(srcB), 0o600), "WriteFile(b.s)")

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "workspace a.s opened", func() bool {
		return ctrl.Snapshot().ActiveRelPath == "a.s"
	})

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops

	render := func() {
		ops.Reset()
		dims := shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		require.Equal(t, image.Pt(1280, 800), dims.Size, "Layout dims")
		router.Frame(&ops)
	}

	render()
	require.Equal(t, srcA, shell.editor.Text(), "initial editor text")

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
	require.NotEqual(t, srcA, editedA, "expected editor edit to update buffer")
	require.Contains(t, editedA, "; edited", "expected editor edit to update buffer")
	snap := ctrl.Snapshot()
	require.Len(t, snap.Tabs, 1, "expected a.s tab to be dirty after edit, tabs=%+v", snap.Tabs)
	require.True(t, snap.Tabs[0].Dirty, "expected a.s tab to be dirty after edit, tabs=%+v", snap.Tabs)

	// Ctrl+S saves active file to disk and clears dirty flag.
	router.Queue(key.Event{Name: "S", Modifiers: key.ModCtrl, State: key.Press})
	render()

	diskA, err := os.ReadFile(pathA)
	require.NoError(t, err, "ReadFile(a.s)")
	require.Equal(t, editedA, string(diskA), "a.s on disk")
	snap = ctrl.Snapshot()
	require.Len(t, snap.Tabs, 1, "expected a.s dirty flag cleared after Ctrl+S, tabs=%+v", snap.Tabs)
	require.False(t, snap.Tabs[0].Dirty, "expected a.s dirty flag cleared after Ctrl+S, tabs=%+v", snap.Tabs)

	// Open b.s, edit it, and save via the editor info bar Save button.
	require.NoError(t, ctrl.OpenFile("b.s"), "OpenFile(b.s)")
	render()
	require.Equal(t, srcB, shell.editor.Text(), "editor text after opening b.s")
	require.Len(t, ctrl.Snapshot().Tabs, 2, "expected 2 open tabs")

	router.Queue(key.EditEvent{Text: "; saved-via-btn\n"})
	render()
	editedB := shell.editor.Text()
	require.Contains(t, editedB, "; saved-via-btn", "expected b.s edit to apply")
	shell.btnSave.Click()
	render()
	diskB, err := os.ReadFile(pathB)
	require.NoError(t, err, "ReadFile(b.s)")
	require.Equal(t, editedB, string(diskB), "b.s on disk after btnSave")

	// Switch back to a.s and verify editor restores editedA.
	require.True(t, ctrl.SelectTab("a.s"), "SelectTab(a.s) returned false")
	render()
	require.Equal(t, editedA, shell.editor.Text(), "editor text after switching back to a.s")

	// Ctrl+W closes active tab (a.s) and activates b.s.
	router.Queue(key.Event{Name: "W", Modifiers: key.ModCtrl, State: key.Press})
	render()
	snap = ctrl.Snapshot()
	require.Len(t, snap.Tabs, 1, "expected Ctrl+W to close a.s and leave b.s active, tabs")
	require.Equal(t, "b.s", snap.ActiveTabID, "expected Ctrl+W to close a.s and leave b.s active, tabs")
	require.Equal(t, editedB, shell.editor.Text(), "editor text after Ctrl+W")

	// Ctrl+N opens a new scratch tab.
	router.Queue(key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press})
	render()
	snap = ctrl.Snapshot()
	require.Len(t, snap.Tabs, 2, "expected Ctrl+N to open a new scratch tab, got %d tabs", len(snap.Tabs))
	activeIdx := slices.IndexFunc(snap.Tabs, func(tb app.TabSummary) bool { return tb.ID == snap.ActiveTabID })
	require.GreaterOrEqual(t, activeIdx, 0, "expected newly opened active tab to be scratch, tabs=%+v active=%q", snap.Tabs, snap.ActiveTabID)
	require.True(t, snap.Tabs[activeIdx].Scratch, "expected newly opened active tab to be scratch, tabs=%+v active=%q", snap.Tabs, snap.ActiveTabID)

	// Ctrl+S on a scratch tab inside an open folder opens the Save As dialog.
	asked := answerDialog(shell.explorer, "", filedialog.ErrCanceled)
	router.Queue(key.Event{Name: "S", Modifiers: key.ModCtrl, State: key.Press})
	render()
	require.Equal(t, filedialog.SaveFile, (<-asked).Mode)
	waitDialog(t, shell.explorer)

	// While an Explorer inline prompt is open, Ctrl+W and Ctrl+N must not
	// close or open editor tabs behind the prompt.
	shell.explorer.OpenNewFilePrompt()
	render()
	require.Equal(t, explorerModeNewFile, shell.explorer.mode, "expected explorer new-file prompt open, got mode")
	tabsBeforePrompt := ctrl.Snapshot().Tabs
	activeBeforePrompt := ctrl.Snapshot().ActiveTabID
	router.Queue(
		key.Event{Name: "W", Modifiers: key.ModCtrl, State: key.Press},
		key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press},
	)
	render()
	got := ctrl.Snapshot()
	require.Len(t, got.Tabs, len(tabsBeforePrompt), "Ctrl+W/Ctrl+N fired while Explorer prompt was open: before=%+v after", tabsBeforePrompt)
	require.Equal(t, activeBeforePrompt, got.ActiveTabID, "Ctrl+W/Ctrl+N fired while Explorer prompt was open: before=%+v after", tabsBeforePrompt)

	// Escape closes an active Explorer inline prompt when Settings modal is closed.
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	render()
	require.Equal(t, explorerModeNone, shell.explorer.mode, "expected Escape to close explorer prompt, got mode")
	render() // the window takes clicks again

	// Exercise TabBar click interactions inside Shell (TabSelect, TabClose).
	// Compute TabBar vertical center from measured toolbar height + 1px divider,
	// and horizontal bounds from explorerSplit (20% of 1280 + 5px bar = 260) and
	// editorSplit (58% of 1015 = 588 -> editor right edge = 848).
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

	// 1. TabSelect: click the first tab ("b.s") at the left edge of TabBar.
	click(f32.Pt(280, tabY))
	require.Equal(t, "b.s", ctrl.Snapshot().ActiveTabID, "expected TabBar click on first tab to select b.s")
	require.Equal(t, editedB, shell.editor.Text(), "expected same-frame editor sync on TabSelect to load b.s")

	// 2. TabClose: click the "×" close button on the first tab ("b.s").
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
	require.True(t, closedFirst, "expected TabBar '×' click to close b.s tab, tabs remained %+v", ctrl.Snapshot().Tabs)
	require.False(t, slices.ContainsFunc(ctrl.Snapshot().Tabs, func(tb app.TabSummary) bool { return tb.ID == "b.s" }), "expected b.s to be removed after TabClose, tabs=%+v", ctrl.Snapshot().Tabs)
}

func TestShellSameFrameEditAndShortcuts(t *testing.T) {
	t.Parallel()

	t.Run("EditAndCtrlS", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		const src = ".intel_syntax noprefix\nmov rax, 1\n"
		filePath := filepath.Join(dir, "main.s")
		require.NoError(t, os.WriteFile(filePath, []byte(src), 0o600), "WriteFile(main.s)")

		ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
		defer ctrl.Close()

		ctrl.OpenFolder(dir)
		waitUntilTrue(t, "workspace main.s opened", func() bool {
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
		require.NoError(t, err, "ReadFile(main.s)")
		require.Equal(t, want, string(diskBytes), "same-frame Edit+Ctrl+S wrote")
		snap := ctrl.Snapshot()
		require.Len(t, snap.Tabs, 1, "expected Dirty == false after same-frame Edit+Ctrl+S, tabs=%+v", snap.Tabs)
		require.False(t, snap.Tabs[0].Dirty, "expected Dirty == false after same-frame Edit+Ctrl+S, tabs=%+v", snap.Tabs)
	})

	t.Run("EditAndCtrlN", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		const src = ".intel_syntax noprefix\nmov rax, 1\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(src), 0o600), "WriteFile(main.s)")

		ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
		defer ctrl.Close()

		ctrl.OpenFolder(dir)
		waitUntilTrue(t, "workspace main.s opened", func() bool {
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
		require.Len(t, snap.Tabs, 2, "expected 2 tabs after same-frame Edit+Ctrl+N")
		require.NotContains(t, shell.editor.Text(), ";old", "old tab keystroke leaked into new scratch tab")

		// Switching back to main.s must preserve ";old".
		require.True(t, ctrl.SelectTab("main.s"), "SelectTab(main.s) returned false")
		render()
		want := src + ";old\n"
		require.Equal(t, want, shell.editor.Text(), "old tab main.s text")
	})
}

func TestShellSyntaxFlavorIndicator(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	const (
		intelGAS = ".intel_syntax noprefix\n.global _start\n_start:\n    mov rax, 60\n    syscall\n"
		attGAS   = ".global _start\n_start:\n    movq $1, %rax\n    syscall\n"
	)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "intel.s"), []byte(intelGAS), 0o600), "WriteFile(intel.s)")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "att.s"), []byte(attGAS), 0o600), "WriteFile(att.s)")

	cfg := config.DefaultConfig()
	cfg.Toolchain.DefaultAssembler = string(toolchain.KindGAS)
	backends := []toolchain.Backend{
		stubToolchainBackend{kind: toolchain.KindGAS},
		stubToolchainBackend{kind: toolchain.KindNASM},
	}
	ctrl := app.NewController(cfg, "", "", backends, nil, nil)
	defer ctrl.Close()

	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "workspace opened", func() bool {
		return ctrl.Snapshot().WorkspaceRoot != ""
	})
	require.NoError(t, ctrl.OpenFile("intel.s"), "OpenFile(intel.s)")

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops
	render := func() {
		ops.Reset()
		dims := shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		require.Equal(t, image.Pt(1280, 800), dims.Size, "Layout dims")
		router.Frame(&ops)
	}

	// 1. GAS with .intel_syntax noprefix -> Intel.
	render()
	require.Equal(t, lang.SyntaxIntel, shell.syntaxFlavor, "GAS .intel_syntax flavor")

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
	require.Equal(t, lang.SyntaxATT, shell.syntaxFlavor, "GAS flavor after live AT&T edit (editor text=%q)", shell.editor.Text())

	// 2. Switching to GAS AT&T source -> AT&T.
	require.NoError(t, ctrl.OpenFile("att.s"), "OpenFile(att.s)")
	render()
	require.Equal(t, lang.SyntaxATT, shell.syntaxFlavor, "GAS AT&T flavor")

	// 3. Selecting NASM in the toolbar -> Intel while preserving workspace file text.
	chooseAssembler(shell, &router, render, 1)
	require.Equal(t, toolchain.KindNASM, ctrl.Snapshot().Assembler, "Assembler after choosing NASM")
	require.Equal(t, lang.SyntaxIntel, shell.syntaxFlavor, "NASM flavor")
	require.Equal(t, attGAS, shell.editor.Text(), "choosing NASM should preserve workspace file text")

	// 4. Toolbar & status bar render cleanly with active flavor.
	snap := ctrl.Snapshot()
	ops.Reset()
	dims := shell.layoutToolbar(newTestLayoutContext(&ops, &router, 1280, 800), snap)
	assert.Equal(t, 1280, dims.Size.X, "toolbar dims")
	assert.Positive(t, dims.Size.Y, "toolbar dims")
	ops.Reset()
	dims = shell.layoutStatusBar(newTestLayoutContext(&ops, &router, 1280, 40), snap)
	assert.Equal(t, 1280, dims.Size.X, "status bar dims")
	assert.Positive(t, dims.Size.Y, "status bar dims")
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
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(".intel_syntax noprefix\nmov rax, 1\n"), 0o600), "WriteFile(main.s)")

	for _, themeID := range themes {
		t.Run(themeID, func(t *testing.T) {
			t.Parallel()

			cfg := customFontTestConfig(themeID)
			ctrl := app.NewController(cfg, "", "", nil, nil, nil)
			defer ctrl.Close()

			ctrl.OpenFolder(dir)
			waitUntilTrue(t, "workspace opened", func() bool {
				return ctrl.Snapshot().ActiveRelPath == "main.s"
			})

			shell := NewShell(ctrl, uitheme.NewFontRegistry())
			shell.inspectorHidden = false // it starts closed
			defer shell.Close()

			var router input.Router
			var ops op.Ops

			// Initial split ratios render cleanly.
			ops.Reset()
			dims := shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
			require.Equal(t, image.Pt(1280, 800), dims.Size, "initial split layout dims")
			router.Frame(&ops)

			// Adjust all three split ratios (including extreme values clamped by MinRatio/MaxRatio).
			shell.verticalSplit.Ratio = 0.60
			shell.explorerSplit.Ratio = 0.30
			shell.editorSplit.Ratio = 0.55
			ops.Reset()
			dims = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
			require.Equal(t, image.Pt(1280, 800), dims.Size, "adjusted split layout dims")
			router.Frame(&ops)

			// Out-of-range ratios clamp safely without panicking.
			shell.verticalSplit.Ratio = 0.99
			shell.explorerSplit.Ratio = 0.01
			shell.editorSplit.Ratio = 0.99
			ops.Reset()
			dims = shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
			require.Equal(t, image.Pt(1280, 800), dims.Size, "clamped split layout dims")
			router.Frame(&ops)

			assert.Equal(t, float32(0.88), shell.verticalSplit.Ratio, "verticalSplit.Ratio = %v, want clamped 0.88", shell.verticalSplit.Ratio)
			assert.Equal(t, float32(0.12), shell.explorerSplit.Ratio, "explorerSplit.Ratio = %v, want clamped 0.12", shell.explorerSplit.Ratio)
			assert.Equal(t, float32(0.85), shell.editorSplit.Ratio, "editorSplit.Ratio = %v, want clamped 0.85", shell.editorSplit.Ratio)
		})
	}
}

func TestShellUnsavedChangesPromptGuardsCloseAndQuit(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for _, name := range []string{"a.s", "b.s"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("; saved\n"), 0o600), "WriteFile(%s)", name)
	}

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "workspace a.s opened", func() bool {
		return ctrl.Snapshot().ActiveRelPath == "a.s"
	})
	require.NoError(t, ctrl.OpenFile("b.s"), "OpenFile(b.s)")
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
	require.NotNil(t, snap.Unsaved, "after Ctrl+W on dirty tab")
	require.Len(t, snap.Tabs, 2, "after Ctrl+W on dirty tab")

	// While the prompt is open other shortcuts are ignored; Escape cancels.
	router.Queue(key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press})
	render()
	got := len(ctrl.Snapshot().Tabs)
	require.Equal(t, 2, got, "Ctrl+N ran behind the prompt: %d tabs", got)
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	render()
	snap = ctrl.Snapshot()
	require.Nil(t, snap.Unsaved, "after Escape")
	require.Equal(t, "; edited b\n", snap.ActiveContent, "after Escape")

	// Discard closes the tab without writing it.
	router.Queue(key.Event{Name: "W", Modifiers: key.ModCtrl, State: key.Press})
	render()
	shell.unsaved.btnDiscard.Click()
	render()
	snap = ctrl.Snapshot()
	require.Nil(t, snap.Unsaved, "after Discard")
	require.Len(t, snap.Tabs, 1, "after Discard")
	require.Equal(t, "a.s", snap.ActiveTabID, "after Discard")
	data, err := os.ReadFile(filepath.Join(dir, "b.s"))
	require.NoError(t, err, "b.s on disk = %q", data)
	require.Equal(t, "; saved\n", string(data), "b.s on disk = %q", data)

	// A window close with unsaved edits is held until Save, then quits.
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; edited a\n")
	require.False(t, ctrl.RequestQuit(), "RequestQuit() = true with unsaved edits")
	render()
	shell.unsaved.btnSave.Click()
	render()
	require.Equal(t, 1, quits, "OnQuit calls = %d, want 1 after Save", quits)
	data, err = os.ReadFile(filepath.Join(dir, "a.s"))
	require.NoError(t, err, "a.s on disk = %q", data)
	require.Equal(t, "; edited a\n", string(data), "a.s on disk = %q", data)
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
	got, want := lastVisible(), len(ctrl.Snapshot().Logs)-1
	require.Equal(t, want, got, "at end: last visible line")
	appendLines(50)
	frame()
	got, want = lastVisible(), len(ctrl.Snapshot().Logs)-1
	require.Equal(t, want, got, "after new output: last visible line")

	// Scrolled up to read history: new output must not yank the view.
	shell.consoleList.ScrollTo(10)
	frame()
	appendLines(20)
	frame()
	require.Equal(t, 10, shell.consoleList.Position.First, "scrolled up: first visible line")

	// A short log stays top-aligned.
	ctrl.ClearLogs()
	ctrl.AppendLog("one", "two")
	frame()
	p := shell.consoleList.Position
	require.Equal(t, 0, p.First, "short log position")
	require.Equal(t, 0, p.Offset, "short log position")
}

// The editor closes brackets and quotes as you type, and moves over the closing
// one it added when you type that too.
func TestTypedQuotesStayBalanced(t *testing.T) {
	for asm, typed := range map[toolchain.Kind]string{
		toolchain.KindGAS:  `.ascii "a\"b" '\\' [c]`,
		toolchain.KindNASM: `db 'a', '\', "b\", [c]`,
	} {
		t.Run(string(asm), func(t *testing.T) {
			ts := newTestShell(t, nil)
			ts.ctrl = app.NewController(config.DefaultConfig(), "", "", []toolchain.Backend{stubToolchainBackend{kind: asm}}, ts.dbg, nil)
			t.Cleanup(ts.ctrl.Close)
			ts.shell = NewShell(ts.ctrl, nil)
			t.Cleanup(ts.shell.Close)
			ts.frame()
			require.Equal(t, asm, ts.shell.syntaxAsm)
			ts.focus(ts.shell.editor)
			ts.shell.editor.SetText("")
			typeRune := func(r rune) {
				at, _ := ts.shell.editor.Selection()
				ts.router.Queue(key.EditEvent{Range: key.Range{Start: at, End: at}, Text: string(r)})
				ts.frame()
			}
			for _, r := range typed {
				typeRune(r)
			}
			assert.Equal(t, typed, ts.shell.editor.Text(), "typed text")

			typeRune(' ')
			typeRune('"')
			assert.Equal(t, typed+` ""`, ts.shell.editor.Text(), "an opening quote is closed")
		})
	}
}

func TestConsoleSharesTheEditorColumn(t *testing.T) {
	ts := newTestShell(t, nil)
	assertWholeButtons(t, ts, 1280, 800, "All logs", "Program I/O", "Debugger", "Errors", "Input", "Clear")
	clear := ts.buttonBounds("Clear")
	assert.Less(t, clear.Max.X, ts.buttonBounds("HEX").Min.X, "the inspector runs beside the Console")
	assert.Greater(t, ts.buttonBounds("Console").Min.X, ts.lastBounds("Search").Max.X, "the sidebar runs beside the Console")

	// The smallest window wraps the filters below the tabs.
	ts.w, ts.h = 860, 540
	ts.settle()
	assert.Greater(t, ts.buttonBounds("All logs").Min.Y, ts.buttonBounds("Console").Min.Y)
	assert.Equal(t, ts.buttonBounds("All logs").Min.Y, ts.buttonBounds("Errors").Min.Y)
	assert.LessOrEqual(t, ts.buttonBounds("Errors").Max.X, ts.buttonBounds("HEX").Min.X)

	// At 250% not even that fits, so one line scrolls and the log keeps its room.
	zoomed := memoryShell(t, 1280, 800, 2.5)
	assert.Equal(t, zoomed.buttonBounds("Console").Min.Y, zoomed.buttonBounds("References (0)").Min.Y)
	assert.Positive(t, zoomed.shell.consoleHeader.Position.Count, "the header scrolls")
}
