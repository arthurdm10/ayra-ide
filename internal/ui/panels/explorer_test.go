package panels

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.FailNow(t, fmt.Sprintf("timed out waiting for %s", desc))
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
			require.Equal(t, image.Pt(panelW, panelH), dims.Size, "empty Explorer dims")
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
			require.Equal(t, image.Pt(panelW, panelH), dims.Size, "populated Explorer dims")
			router.Frame(&ops)

			require.Equal(t, 8, len(exp.visibleRows), "visibleRows")

			// Exercise every inline prompt mode with an error banner under narrow 220px width.
			exp.OpenFolderPrompt("/tmp/demo")
			exp.inlineErr = "sample error"
			ops.Reset()
			dims = exp.Layout(newTestLayoutContext(&ops, &router, panelW, panelH), ctrl, th, popSnap)
			require.Equal(t, image.Pt(panelW, panelH), dims.Size, "open-folder prompt dims")
			router.Frame(&ops)

			exp.OpenNewFilePrompt()
			ops.Reset()
			dims = exp.Layout(newTestLayoutContext(&ops, &router, panelW, panelH), ctrl, th, popSnap)
			require.Equal(t, image.Pt(panelW, panelH), dims.Size, "new-file prompt dims")
			router.Frame(&ops)

			exp.OpenRenamePrompt("src/main.s")
			ops.Reset()
			dims = exp.Layout(newTestLayoutContext(&ops, &router, panelW, panelH), ctrl, th, popSnap)
			require.Equal(t, image.Pt(panelW, panelH), dims.Size, "rename prompt dims")
			router.Frame(&ops)
		})
	}
}

func TestExplorerDirectoryCollapseAndFileOpen(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "inc"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "main.s"), []byte(".global _start\n_start:\n    ret\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "inc", "defs.inc"), []byte(".equ SYS_EXIT, 60\n"), 0o644))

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
	require.True(t, hasVisibleRelPath(exp.visibleRows, "src/main.s"), "expected src/main.s in initial visible rows, got %+v", exp.visibleRows)
	if _, ok := exp.rowBtns["src"]; !ok {
		t.Fatal("expected clickable entry for directory src")
	}

	// Click src directory -> src/main.s disappears and its rowBtn is pruned.
	exp.rowBtns["src"].Click()
	render()
	require.False(t, hasVisibleRelPath(exp.visibleRows, "src/main.s"), "expected src/main.s to disappear after collapsing src")
	_, exists := exp.rowBtns["src/main.s"]
	require.False(t, exists, "expected collapsed row button src/main.s to be pruned from rowBtns")

	// Click src directory again -> src/main.s reappears.
	exp.rowBtns["src"].Click()
	render()
	require.True(t, hasVisibleRelPath(exp.visibleRows, "src/main.s"), "expected src/main.s to reappear after expanding src")

	// Click inc/defs.inc -> opens as active tab.
	incBtn, ok := exp.rowBtns["inc/defs.inc"]
	require.True(t, ok, "expected clickable entry for inc/defs.inc")
	incBtn.Click()
	render()
	require.Equal(t, "inc/defs.inc", ctrl.Snapshot().ActiveRelPath, "ActiveRelPath")
}

func TestExplorerInlineOpenFolderNewFileAndRename(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "starter.s"), []byte(".global _start\n"), 0o644))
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
	require.Equal(t, explorerModeOpenFolder, exp.mode, "mode after clicking Open = %v, want explorerModeOpenFolder", exp.mode)
	exp.input.SetText(root)
	exp.btnSubmit.Click()
	render()
	require.Equal(t, explorerModeNone, exp.mode, "expected Open Folder prompt to close on submit, got mode")

	waitForCondition(t, 3*time.Second, "WorkspaceRoot after inline Open Folder", func() bool {
		return ctrl.Snapshot().WorkspaceRoot != ""
	})
	require.Equal(t, evalRoot, ctrl.Snapshot().WorkspaceRoot, "WorkspaceRoot")

	// 2. Open inline New File prompt, cycle template to gas-main.
	render()
	exp.btnNewFile.Click()
	render()
	require.Equal(t, explorerModeNewFile, exp.mode, "mode after clicking +File = %v, want explorerModeNewFile", exp.mode)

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
	require.NotEmpty(t, exp.inlineErr, "expected inline error for path traversal ../escape.s")
	require.Equal(t, explorerModeNewFile, exp.mode, "expected New File prompt to stay open on invalid path, got mode")

	// Create valid demo.s using gas-main template.
	exp.input.SetText("demo.s")
	exp.btnSubmit.Click()
	render()
	require.Empty(t, exp.inlineErr, "unexpected inlineErr creating demo.s")
	require.Equal(t, explorerModeNone, exp.mode, "expected New File prompt to close on success, got mode")

	demoBytes, err := os.ReadFile(filepath.Join(root, "demo.s"))
	require.NoError(t, err, "expected demo.s on disk")
	require.Contains(t, string(demoBytes), "puts", "expected demo.s to contain gas-main puts template")
	require.Equal(t, "demo.s", ctrl.Snapshot().ActiveRelPath, "ActiveRelPath after CreateFile")

	// 3. Open inline Rename prompt, test invalid target, then rename demo.s -> renamed.s.
	render()
	exp.btnRename.Click()
	render()
	require.Equal(t, explorerModeRename, exp.mode, "mode after clicking Ren = %v, want explorerModeRename", exp.mode)
	require.Equal(t, "demo.s", exp.input.Text(), "rename prompt initial text")

	exp.input.SetText("../escape.s")
	exp.btnSubmit.Click()
	render()
	require.NotEmpty(t, exp.inlineErr, "expected inline error for invalid rename path ../escape.s")
	require.Equal(t, explorerModeRename, exp.mode, "expected Rename prompt to stay open on invalid path, got mode")

	exp.input.SetText("renamed.s")
	exp.btnSubmit.Click()
	render()
	require.Empty(t, exp.inlineErr, "unexpected inlineErr renaming demo.s")
	require.Equal(t, explorerModeNone, exp.mode, "expected Rename prompt to close on success, got mode")

	_, err = os.Stat(filepath.Join(root, "renamed.s"))
	require.NoError(t, err, "expected renamed.s on disk")
	_, err = os.Stat(filepath.Join(root, "demo.s"))
	require.ErrorIs(t, err, os.ErrNotExist, "expected demo.s to no longer exist after rename, stat err")
	require.Equal(t, "renamed.s", ctrl.Snapshot().ActiveRelPath, "ActiveRelPath after RenameFile")

	// 4. Pressing Enter (widget.SubmitEvent) submits the inline prompt, and × cancels it.
	exp.OpenNewFilePrompt()
	render()
	exp.input.SetText("enter_created.s")
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	render()
	require.Equal(t, explorerModeNone, exp.mode, "expected Enter to submit and close New File prompt, got mode %v (err=%q)", exp.mode, exp.inlineErr)
	_, err = os.Stat(filepath.Join(root, "enter_created.s"))
	require.NoError(t, err, "expected enter_created.s created via Enter key")

	exp.OpenFolderPrompt(root)
	render()
	exp.btnCancel.Click()
	render()
	require.Equal(t, explorerModeNone, exp.mode, "expected Cancel (×) to close prompt, got mode")

	// 5. Refresh (↻) rescans newly added files on disk.
	require.NoError(t, os.WriteFile(filepath.Join(root, "external.asm"), []byte("section .text\n"), 0o644))
	exp.btnRefresh.Click()
	render()
	waitForCondition(t, 3*time.Second, "workspace refresh to include external.asm", func() bool {
		render()
		return hasVisibleRelPath(exp.visibleRows, "external.asm")
	})

	// 6. Switching workspace root dismisses open workspace-scoped prompts (Rename / NewFile).
	secondRoot := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(secondRoot, "other.s"), []byte(".global _start\n"), 0o644))
	evalSecond, err := filepath.EvalSymlinks(secondRoot)
	if err != nil {
		evalSecond = secondRoot
	}

	exp.OpenRenamePrompt("renamed.s")
	render()
	require.Equal(t, explorerModeRename, exp.mode, "expected explorerModeRename before workspace switch")
	ctrl.OpenFolder(secondRoot)
	waitForCondition(t, 3*time.Second, "switch to secondRoot", func() bool {
		return ctrl.Snapshot().WorkspaceRoot == evalSecond
	})
	render()
	require.Equal(t, explorerModeNone, exp.mode, "expected workspace switch to close Rename prompt, got mode")

	exp.OpenNewFilePrompt()
	render()
	require.Equal(t, explorerModeNewFile, exp.mode, "expected explorerModeNewFile before switching back")
	ctrl.OpenFolder(root)
	waitForCondition(t, 3*time.Second, "switch back to root", func() bool {
		return ctrl.Snapshot().WorkspaceRoot == evalRoot
	})
	render()
	require.Equal(t, explorerModeNone, exp.mode, "expected workspace switch to close New File prompt, got mode")
}

func TestExplorerAsyncBrowsePicker(t *testing.T) {
	t.Parallel()

	t.Run("success and single-flight", func(t *testing.T) {
		t.Parallel()

		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, "main.s"), []byte(".global _start\n"), 0o644))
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
		require.Equal(t, int32(1), calls.Load(), "picker calls while busy")

		close(release)
		waitForCondition(t, 3*time.Second, "async Browse folder open", func() bool {
			return ctrl.Snapshot().WorkspaceRoot == evalRoot && !exp.pickerBusy.Load()
		})

		// Next frame drains asyncResult and closes prompt without error.
		render()
		require.Equal(t, explorerModeNone, exp.mode, "expected Open Folder prompt to close after Browse success, got mode")
		require.Empty(t, exp.inlineErr, "unexpected inlineErr after Browse success")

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

		require.Contains(t, exp.inlineErr, "no native folder picker found", "inlineErr = %q, want picker error message", exp.inlineErr)
		require.True(t, slices.ContainsFunc(ctrl.Snapshot().Logs, func(l string) bool {
			return strings.Contains(l, "no native folder picker found")
		}), "expected picker error in controller logs, got %v", ctrl.Snapshot().Logs)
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

		require.Empty(t, exp.inlineErr, "expected errPickerCanceled to clear inlineErr silently")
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
			require.FailNow(t, "expected Close() to cancel in-flight picker context")
		}
	})
}

func TestSaveAsPromptSavesScratch(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte("_start:\n  ret\n"), 0o644))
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
	require.Equal(t, explorerModeSaveAs, shell.explorer.mode, "explorer mode = %v, want explorerModeSaveAs", shell.explorer.mode)
	require.Equal(t, "main.s", shell.explorer.input.Text(), "prefilled Save As text")

	shell.explorer.setInputText("kept.s")
	shell.explorer.btnSubmit.Click()
	frame()

	require.Equal(t, explorerModeNone, shell.explorer.mode, "expected Save As prompt closed, got mode %v (err=%q)", shell.explorer.mode, shell.explorer.inlineErr)
	require.Equal(t, "kept.s", ctrl.Snapshot().ActiveTabID, "ActiveTabID = %q, want kept.s", ctrl.Snapshot().ActiveTabID)
	data, err := os.ReadFile(filepath.Join(ctrl.Snapshot().WorkspaceRoot, "kept.s"))
	require.NoError(t, err)
	require.Equal(t, "kept content\n", string(data))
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
			assert.Equal(t, explorerTabFiles, exp.activeTab, "activeTab = %d, want explorerTabFiles (%d)", exp.activeTab, explorerTabFiles)
			assert.NotEmpty(t, exp.inlineErr, "expected non-empty inlineErr")
		})
	}
}
