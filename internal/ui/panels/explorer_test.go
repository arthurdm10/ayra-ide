package panels

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	uitheme "asm-ide/internal/ui/theme"
	"asm-ide/internal/workspace"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
)

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func hasVisibleRelPath(rows []explorerRow, rel string) bool {
	return slices.ContainsFunc(rows, func(r explorerRow) bool {
		return r.node != nil && r.node.RelPath == rel
	})
}

func TestExplorerLayoutEmptyAndPopulated(t *testing.T) {
	t.Parallel()

	themes := []string{"tokyo-night", "high-contrast-light"}
	const (
		panelW = 220
		panelH = 700
	)

	tree := &workspace.FileNode{
		Name:  "demo",
		IsDir: true,
		Children: []*workspace.FileNode{
			{
				Name:    "inc",
				RelPath: "inc",
				IsDir:   true,
				Children: []*workspace.FileNode{
					{Name: "defs.inc", RelPath: "inc/defs.inc", IsAsm: true},
				},
			},
			{
				Name:    "src",
				RelPath: "src",
				IsDir:   true,
				Children: []*workspace.FileNode{
					{Name: "lib.asm", RelPath: "src/lib.asm", IsAsm: true},
					{Name: "main.s", RelPath: "src/main.s", IsAsm: true},
					{Name: "startup.S", RelPath: "src/startup.S", IsAsm: true},
				},
			},
			{Name: ".asmide.json", RelPath: ".asmide.json", IsAsm: false},
			{Name: "README.txt", RelPath: "README.txt", IsAsm: false},
		},
	}

	for _, themeID := range themes {
		t.Run(themeID, func(t *testing.T) {
			t.Parallel()

			cfg := customFontTestConfig(themeID)
			ctrl := app.NewController(cfg, "", "", nil, nil, nil)
			defer ctrl.Close()

			th := uitheme.Resolve(cfg, "", uitheme.NewFontRegistry())
			exp := NewExplorerPanel()
			defer exp.Close()

			var router input.Router
			var ops op.Ops

			// Empty state (no folder open).
			emptySnap := ctrl.Snapshot()
			ops.Reset()
			dims := exp.Layout(newTestLayoutContext(&ops, &router, panelW, panelH), ctrl, th, emptySnap)
			if dims.Size != image.Pt(panelW, panelH) {
				t.Fatalf("empty Explorer dims = %v, want (%d,%d)", dims.Size, panelW, panelH)
			}
			router.Frame(&ops)

			// Populated tree with nested dirs, .s/.S/.asm/.inc/.txt, and entry badge.
			popSnap := emptySnap
			popSnap.WorkspaceRoot = "/tmp/demo"
			popSnap.WorkspaceName = "demo"
			popSnap.Project = workspace.ProjectConfig{EntryFile: "src/main.s"}
			popSnap.ActiveRelPath = "src/main.s"
			popSnap.FileTree = tree

			ops.Reset()
			dims = exp.Layout(newTestLayoutContext(&ops, &router, panelW, panelH), ctrl, th, popSnap)
			if dims.Size != image.Pt(panelW, panelH) {
				t.Fatalf("populated Explorer dims = %v, want (%d,%d)", dims.Size, panelW, panelH)
			}
			router.Frame(&ops)

			if got := len(exp.visibleRows); got != 8 {
				t.Fatalf("visibleRows = %d, want 8", got)
			}

			// Exercise every inline prompt mode with an error banner under narrow 220px width.
			exp.OpenFolderPrompt("/tmp/demo")
			exp.inlineErr = "sample error"
			ops.Reset()
			dims = exp.Layout(newTestLayoutContext(&ops, &router, panelW, panelH), ctrl, th, popSnap)
			if dims.Size != image.Pt(panelW, panelH) {
				t.Fatalf("open-folder prompt dims = %v, want (%d,%d)", dims.Size, panelW, panelH)
			}
			router.Frame(&ops)

			exp.OpenNewFilePrompt()
			ops.Reset()
			dims = exp.Layout(newTestLayoutContext(&ops, &router, panelW, panelH), ctrl, th, popSnap)
			if dims.Size != image.Pt(panelW, panelH) {
				t.Fatalf("new-file prompt dims = %v, want (%d,%d)", dims.Size, panelW, panelH)
			}
			router.Frame(&ops)

			exp.OpenRenamePrompt("src/main.s")
			ops.Reset()
			dims = exp.Layout(newTestLayoutContext(&ops, &router, panelW, panelH), ctrl, th, popSnap)
			if dims.Size != image.Pt(panelW, panelH) {
				t.Fatalf("rename prompt dims = %v, want (%d,%d)", dims.Size, panelW, panelH)
			}
			router.Frame(&ops)
		})
	}
}

func TestExplorerDirectoryCollapseAndFileOpen(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "inc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "main.s"), []byte(".global _start\n_start:\n    ret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "inc", "defs.inc"), []byte(".equ SYS_EXIT, 60\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfig()
	ctrl := app.NewController(cfg, "", "", nil, nil, nil)
	defer ctrl.Close()

	ctrl.OpenFolder(root)
	waitForCondition(t, 3*time.Second, "workspace folder load", func() bool {
		return ctrl.Snapshot().FileTree != nil
	})

	th := uitheme.Resolve(cfg, "", uitheme.NewFontRegistry())
	exp := NewExplorerPanel()
	defer exp.Close()

	var router input.Router
	var ops op.Ops

	render := func() {
		ops.Reset()
		_ = exp.Layout(newTestLayoutContext(&ops, &router, 240, 600), ctrl, th, ctrl.Snapshot())
		router.Frame(&ops)
	}

	// Initial render populates visibleRows and rowBtns.
	render()
	if !hasVisibleRelPath(exp.visibleRows, "src/main.s") {
		t.Fatalf("expected src/main.s in initial visible rows, got %+v", exp.visibleRows)
	}
	if _, ok := exp.rowBtns["src"]; !ok {
		t.Fatal("expected clickable entry for directory src")
	}

	// Click src directory -> src/main.s disappears and its rowBtn is pruned.
	exp.rowBtns["src"].Click()
	render()
	if hasVisibleRelPath(exp.visibleRows, "src/main.s") {
		t.Fatal("expected src/main.s to disappear after collapsing src")
	}
	if _, exists := exp.rowBtns["src/main.s"]; exists {
		t.Fatal("expected collapsed row button src/main.s to be pruned from rowBtns")
	}

	// Click src directory again -> src/main.s reappears.
	exp.rowBtns["src"].Click()
	render()
	if !hasVisibleRelPath(exp.visibleRows, "src/main.s") {
		t.Fatal("expected src/main.s to reappear after expanding src")
	}

	// Click inc/defs.inc -> opens as active tab.
	incBtn, ok := exp.rowBtns["inc/defs.inc"]
	if !ok {
		t.Fatal("expected clickable entry for inc/defs.inc")
	}
	incBtn.Click()
	render()
	if got := ctrl.Snapshot().ActiveRelPath; got != "inc/defs.inc" {
		t.Fatalf("ActiveRelPath = %q, want %q", got, "inc/defs.inc")
	}
}

func TestExplorerInlineOpenFolderNewFileAndRename(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "starter.s"), []byte(".global _start\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	evalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		evalRoot = root
	}

	cfg := config.DefaultConfig()
	ctrl := app.NewController(cfg, "", "", nil, nil, nil)
	defer ctrl.Close()

	th := uitheme.Resolve(cfg, "", uitheme.NewFontRegistry())
	exp := NewExplorerPanel()
	defer exp.Close()

	var router input.Router
	var ops op.Ops

	render := func() {
		ops.Reset()
		_ = exp.Layout(newTestLayoutContext(&ops, &router, 260, 700), ctrl, th, ctrl.Snapshot())
		router.Frame(&ops)
	}

	// 1. Open inline Open Folder prompt, type temp dir, click Go.
	render()
	exp.btnOpen.Click()
	render()
	if exp.mode != explorerModeOpenFolder {
		t.Fatalf("mode after clicking Open = %v, want explorerModeOpenFolder", exp.mode)
	}
	exp.input.SetText(root)
	exp.btnSubmit.Click()
	render()
	if exp.mode != explorerModeNone {
		t.Fatalf("expected Open Folder prompt to close on submit, got mode %v", exp.mode)
	}

	waitForCondition(t, 3*time.Second, "WorkspaceRoot after inline Open Folder", func() bool {
		return ctrl.Snapshot().WorkspaceRoot != ""
	})
	if got := ctrl.Snapshot().WorkspaceRoot; got != evalRoot {
		t.Fatalf("WorkspaceRoot = %q, want %q", got, evalRoot)
	}

	// 2. Open inline New File prompt, cycle template to gas-main.
	render()
	exp.btnNewFile.Click()
	render()
	if exp.mode != explorerModeNewFile {
		t.Fatalf("mode after clicking +File = %v, want explorerModeNewFile", exp.mode)
	}

	foundGasMain := false
	for range 10 {
		if exp.selectedTemplateID() == "gas-main" {
			foundGasMain = true
			break
		}
		exp.btnTemplate.Click()
		render()
	}
	if !foundGasMain {
		t.Fatalf("failed to cycle template to gas-main; stuck at %q", exp.selectedTemplateID())
	}

	// Invalid relative path must display inline error without closing prompt.
	exp.input.SetText("../escape.s")
	exp.btnSubmit.Click()
	render()
	if exp.inlineErr == "" {
		t.Fatal("expected inline error for path traversal ../escape.s")
	}
	if exp.mode != explorerModeNewFile {
		t.Fatalf("expected New File prompt to stay open on invalid path, got mode %v", exp.mode)
	}

	// Create valid demo.s using gas-main template.
	exp.input.SetText("demo.s")
	exp.btnSubmit.Click()
	render()
	if exp.inlineErr != "" {
		t.Fatalf("unexpected inlineErr creating demo.s: %q", exp.inlineErr)
	}
	if exp.mode != explorerModeNone {
		t.Fatalf("expected New File prompt to close on success, got mode %v", exp.mode)
	}

	demoBytes, err := os.ReadFile(filepath.Join(root, "demo.s"))
	if err != nil {
		t.Fatalf("expected demo.s on disk: %v", err)
	}
	if !strings.Contains(string(demoBytes), "puts") {
		t.Fatalf("expected demo.s to contain gas-main puts template, got:\n%s", string(demoBytes))
	}
	if got := ctrl.Snapshot().ActiveRelPath; got != "demo.s" {
		t.Fatalf("ActiveRelPath after CreateFile = %q, want %q", got, "demo.s")
	}

	// 3. Open inline Rename prompt, test invalid target, then rename demo.s -> renamed.s.
	render()
	exp.btnRename.Click()
	render()
	if exp.mode != explorerModeRename {
		t.Fatalf("mode after clicking Ren = %v, want explorerModeRename", exp.mode)
	}
	if got := exp.input.Text(); got != "demo.s" {
		t.Fatalf("rename prompt initial text = %q, want %q", got, "demo.s")
	}

	exp.input.SetText("../escape.s")
	exp.btnSubmit.Click()
	render()
	if exp.inlineErr == "" {
		t.Fatal("expected inline error for invalid rename path ../escape.s")
	}
	if exp.mode != explorerModeRename {
		t.Fatalf("expected Rename prompt to stay open on invalid path, got mode %v", exp.mode)
	}

	exp.input.SetText("renamed.s")
	exp.btnSubmit.Click()
	render()
	if exp.inlineErr != "" {
		t.Fatalf("unexpected inlineErr renaming demo.s: %q", exp.inlineErr)
	}
	if exp.mode != explorerModeNone {
		t.Fatalf("expected Rename prompt to close on success, got mode %v", exp.mode)
	}

	if _, err := os.Stat(filepath.Join(root, "renamed.s")); err != nil {
		t.Fatalf("expected renamed.s on disk: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo.s")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected demo.s to no longer exist after rename, stat err = %v", err)
	}
	if got := ctrl.Snapshot().ActiveRelPath; got != "renamed.s" {
		t.Fatalf("ActiveRelPath after RenameFile = %q, want %q", got, "renamed.s")
	}

	// 4. Pressing Enter (widget.SubmitEvent) submits the inline prompt, and × cancels it.
	exp.OpenNewFilePrompt()
	render()
	exp.input.SetText("enter_created.s")
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	render()
	if exp.mode != explorerModeNone {
		t.Fatalf("expected Enter to submit and close New File prompt, got mode %v (err=%q)", exp.mode, exp.inlineErr)
	}
	if _, err := os.Stat(filepath.Join(root, "enter_created.s")); err != nil {
		t.Fatalf("expected enter_created.s created via Enter key: %v", err)
	}

	exp.OpenFolderPrompt(root)
	render()
	exp.btnCancel.Click()
	render()
	if exp.mode != explorerModeNone {
		t.Fatalf("expected Cancel (×) to close prompt, got mode %v", exp.mode)
	}

	// 5. Refresh (↻) rescans newly added files on disk.
	if err := os.WriteFile(filepath.Join(root, "external.asm"), []byte("section .text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exp.btnRefresh.Click()
	render()
	waitForCondition(t, 3*time.Second, "workspace refresh to include external.asm", func() bool {
		render()
		return hasVisibleRelPath(exp.visibleRows, "external.asm")
	})

	// 6. Switching workspace root dismisses open workspace-scoped prompts (Rename / NewFile).
	secondRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(secondRoot, "other.s"), []byte(".global _start\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	evalSecond, err := filepath.EvalSymlinks(secondRoot)
	if err != nil {
		evalSecond = secondRoot
	}

	exp.OpenRenamePrompt("renamed.s")
	render()
	if exp.mode != explorerModeRename {
		t.Fatalf("expected explorerModeRename before workspace switch, got %v", exp.mode)
	}
	ctrl.OpenFolder(secondRoot)
	waitForCondition(t, 3*time.Second, "switch to secondRoot", func() bool {
		return ctrl.Snapshot().WorkspaceRoot == evalSecond
	})
	render()
	if exp.mode != explorerModeNone {
		t.Fatalf("expected workspace switch to close Rename prompt, got mode %v", exp.mode)
	}

	exp.OpenNewFilePrompt()
	render()
	if exp.mode != explorerModeNewFile {
		t.Fatalf("expected explorerModeNewFile before switching back, got %v", exp.mode)
	}
	ctrl.OpenFolder(root)
	waitForCondition(t, 3*time.Second, "switch back to root", func() bool {
		return ctrl.Snapshot().WorkspaceRoot == evalRoot
	})
	render()
	if exp.mode != explorerModeNone {
		t.Fatalf("expected workspace switch to close New File prompt, got mode %v", exp.mode)
	}
}

func TestExplorerAsyncBrowsePicker(t *testing.T) {
	t.Parallel()

	t.Run("success and single-flight", func(t *testing.T) {
		t.Parallel()

		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "main.s"), []byte(".global _start\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		evalRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			evalRoot = root
		}

		cfg := config.DefaultConfig()
		ctrl := app.NewController(cfg, "", "", nil, nil, nil)
		defer ctrl.Close()

		th := uitheme.Resolve(cfg, "", uitheme.NewFontRegistry())
		exp := NewExplorerPanel()

		started := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32
		exp.pickFolder = func(ctx context.Context) (string, error) {
			if calls.Add(1) == 1 {
				close(started)
			}
			select {
			case <-release:
				return root, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}

		var router input.Router
		var ops op.Ops
		render := func() {
			ops.Reset()
			_ = exp.Layout(newTestLayoutContext(&ops, &router, 240, 600), ctrl, th, ctrl.Snapshot())
			router.Frame(&ops)
		}

		exp.OpenFolderPrompt("")
		render()

		// Click Browse -> starts async picker.
		exp.btnBrowse.Click()
		render()
		<-started

		// Repeated Browse click while picker is in-flight must be a no-op.
		exp.btnBrowse.Click()
		render()
		if got := calls.Load(); got != 1 {
			t.Fatalf("picker calls while busy = %d, want 1", got)
		}

		close(release)
		waitForCondition(t, 3*time.Second, "async Browse folder open", func() bool {
			return ctrl.Snapshot().WorkspaceRoot == evalRoot && !exp.pickerBusy.Load()
		})

		// Next frame drains asyncResult and closes prompt without error.
		render()
		if exp.mode != explorerModeNone {
			t.Fatalf("expected Open Folder prompt to close after Browse success, got mode %v", exp.mode)
		}
		if exp.inlineErr != "" {
			t.Fatalf("unexpected inlineErr after Browse success: %q", exp.inlineErr)
		}

		exp.Close()
	})

	t.Run("error surfaced inline and logged", func(t *testing.T) {
		t.Parallel()

		cfg := config.DefaultConfig()
		ctrl := app.NewController(cfg, "", "", nil, nil, nil)
		defer ctrl.Close()

		th := uitheme.Resolve(cfg, "", uitheme.NewFontRegistry())
		exp := NewExplorerPanel()
		defer exp.Close()

		exp.pickFolder = func(context.Context) (string, error) {
			return "", errors.New("no native folder picker found")
		}

		var router input.Router
		var ops op.Ops
		render := func() {
			ops.Reset()
			_ = exp.Layout(newTestLayoutContext(&ops, &router, 240, 600), ctrl, th, ctrl.Snapshot())
			router.Frame(&ops)
		}

		exp.OpenFolderPrompt("")
		render()
		exp.btnBrowse.Click()
		render()

		waitForCondition(t, 3*time.Second, "picker error completion", func() bool {
			return !exp.pickerBusy.Load()
		})
		render()

		if !strings.Contains(exp.inlineErr, "no native folder picker found") {
			t.Fatalf("inlineErr = %q, want picker error message", exp.inlineErr)
		}
		if !slices.ContainsFunc(ctrl.Snapshot().Logs, func(l string) bool {
			return strings.Contains(l, "no native folder picker found")
		}) {
			t.Fatalf("expected picker error in controller logs, got %v", ctrl.Snapshot().Logs)
		}
	})

	t.Run("cancel stays quiet without inline error", func(t *testing.T) {
		t.Parallel()

		cfg := config.DefaultConfig()
		ctrl := app.NewController(cfg, "", "", nil, nil, nil)
		defer ctrl.Close()

		th := uitheme.Resolve(cfg, "", uitheme.NewFontRegistry())
		exp := NewExplorerPanel()
		defer exp.Close()

		exp.pickFolder = func(context.Context) (string, error) {
			return "", errPickerCanceled
		}

		var router input.Router
		var ops op.Ops
		render := func() {
			ops.Reset()
			_ = exp.Layout(newTestLayoutContext(&ops, &router, 240, 600), ctrl, th, ctrl.Snapshot())
			router.Frame(&ops)
		}

		beforeLogs := len(ctrl.Snapshot().Logs)
		exp.OpenFolderPrompt("")
		exp.inlineErr = "stale error"
		render()
		exp.btnBrowse.Click()
		render()

		waitForCondition(t, 3*time.Second, "picker cancel completion", func() bool {
			return !exp.pickerBusy.Load()
		})
		render()

		if exp.inlineErr != "" {
			t.Fatalf("expected errPickerCanceled to clear inlineErr silently, got %q", exp.inlineErr)
		}
		if got := len(ctrl.Snapshot().Logs); got != beforeLogs {
			t.Fatalf("expected errPickerCanceled not to log errors, logs grew from %d to %d: %v", beforeLogs, got, ctrl.Snapshot().Logs)
		}
	})

	t.Run("Close cancels in-flight picker cleanly", func(t *testing.T) {
		t.Parallel()

		cfg := config.DefaultConfig()
		ctrl := app.NewController(cfg, "", "", nil, nil, nil)
		defer ctrl.Close()

		th := uitheme.Resolve(cfg, "", uitheme.NewFontRegistry())
		exp := NewExplorerPanel()

		started := make(chan struct{})
		canceled := make(chan struct{})
		exp.pickFolder = func(ctx context.Context) (string, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			return "", ctx.Err()
		}

		var router input.Router
		var ops op.Ops
		exp.OpenFolderPrompt("")
		ops.Reset()
		_ = exp.Layout(newTestLayoutContext(&ops, &router, 240, 600), ctrl, th, ctrl.Snapshot())
		router.Frame(&ops)

		exp.btnBrowse.Click()
		ops.Reset()
		_ = exp.Layout(newTestLayoutContext(&ops, &router, 240, 600), ctrl, th, ctrl.Snapshot())
		router.Frame(&ops)

		<-started
		exp.Close()

		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatal("expected Close() to cancel in-flight picker context")
		}
	})
}

func TestSaveAsPromptSavesScratch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte("_start:\n  ret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "main.s opened", func() bool {
		return ctrl.Snapshot().ActiveTabID == "main.s"
	})
	ctrl.NewScratchTab("")
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "kept content\n")

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
	frame()
	router.Source().Execute(key.FocusCmd{Tag: shell.editor})
	frame()

	router.Queue(key.Event{Name: "S", Modifiers: key.ModCtrl | key.ModShift, State: key.Press})
	frame()
	if shell.explorer.mode != explorerModeSaveAs {
		t.Fatalf("explorer mode = %v, want explorerModeSaveAs", shell.explorer.mode)
	}
	if got := shell.explorer.input.Text(); got != "main.s" {
		t.Fatalf("prefilled Save As text = %q, want %q", got, "main.s")
	}

	shell.explorer.setInputText("kept.s")
	shell.explorer.btnSubmit.Click()
	frame()

	if shell.explorer.mode != explorerModeNone {
		t.Fatalf("expected Save As prompt closed, got mode %v (err=%q)", shell.explorer.mode, shell.explorer.inlineErr)
	}
	if ctrl.Snapshot().ActiveTabID != "kept.s" {
		t.Fatalf("ActiveTabID = %q, want kept.s", ctrl.Snapshot().ActiveTabID)
	}
	data, err := os.ReadFile(filepath.Join(ctrl.Snapshot().WorkspaceRoot, "kept.s"))
	if err != nil || string(data) != "kept content\n" {
		t.Fatalf("kept.s = %q (err=%v), want %q", string(data), err, "kept content\n")
	}
}

func TestExplorerErrorSwitchesToFilesTab(t *testing.T) {
	t.Parallel()

	snap := app.StateSnapshot{}
	for _, tc := range []struct {
		name  string
		start explorerTab
		call  func(e *ExplorerPanel)
	}{
		{"RequestNewFile from Outline", explorerTabOutline, func(e *ExplorerPanel) { e.RequestNewFile(snap) }},
		{"RequestRename from Search", explorerTabSearch, func(e *ExplorerPanel) { e.RequestRename(snap) }},
		{"Refresh from Outline", explorerTabOutline, func(e *ExplorerPanel) { e.Refresh(nil, snap) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			exp := NewExplorerPanel()
			defer exp.Close()
			exp.activeTab = tc.start

			tc.call(exp)
			if exp.activeTab != explorerTabFiles {
				t.Errorf("activeTab = %d, want explorerTabFiles (%d)", exp.activeTab, explorerTabFiles)
			}
			if exp.inlineErr == "" {
				t.Error("expected non-empty inlineErr")
			}
		})
	}
}
