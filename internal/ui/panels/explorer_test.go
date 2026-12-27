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

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/filedialog"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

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
			{Name: ".ayra.json", RelPath: ".ayra.json", IsAsm: false},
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

			require.Len(t, exp.visibleRows, 8, "visibleRows")

			// Exercise every inline prompt mode with an error banner under narrow 220px width.
			exp.OpenRenameSymbolPrompt("src/main.s", 0, "loop")
			exp.inlineErr = "sample error"
			ops.Reset()
			dims = exp.Layout(newTestLayoutContext(&ops, &router, panelW, panelH), ctrl, th, popSnap)
			require.Equal(t, image.Pt(panelW, panelH), dims.Size, "rename-symbol prompt dims")
			router.Frame(&ops)

			exp.OpenNewFilePrompt()
			ops.Reset()
			dims = exp.Layout(newTestLayoutContext(&ops, &router, panelW, panelH), ctrl, th, popSnap)
			require.Equal(t, image.Pt(panelW, panelH), dims.Size, "new-file prompt dims")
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
	require.Contains(t, exp.rowBtns, "src", "expected clickable entry for directory src")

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

func TestExplorerOpenFolderNewFileAndRename(t *testing.T) {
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
		layoutExplorer(newTestLayoutContext(&ops, &router, 260, 700), exp, ctrl, th)
		router.Frame(&ops)
	}

	// choose answers the file dialog with path and shows the result.
	choose := func(ask func(), path string) filedialog.Request {
		t.Helper()
		asked := answerDialog(exp, path, nil)
		ask()
		render()
		waitDialog(t, exp)
		render()
		require.Len(t, asked, 1, "dialogs shown")
		return <-asked
	}

	rename := func() { exp.RequestRename(ctrl, ctrl.Snapshot().WorkspaceRoot, ctrl.Snapshot().ActiveRelPath) }

	// 1. Open asks for a folder at once.
	render()
	req := choose(exp.btnOpen.Click, root)
	require.Equal(t, filedialog.OpenFolder, req.Mode)

	waitForCondition(t, 3*time.Second, "WorkspaceRoot after Open Folder", func() bool {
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
	require.True(t, foundGasMain, "failed to cycle template to gas-main; stuck at %q", exp.selectedTemplateID())

	// Backing out of the dialog keeps the template choice on screen.
	answerDialog(exp, "", filedialog.ErrCanceled)
	exp.btnSubmit.Click()
	render()
	waitDialog(t, exp)
	render()
	require.Equal(t, explorerModeNewFile, exp.mode, "prompt after canceling the dialog")
	require.Empty(t, exp.inlineErr)

	req = choose(exp.btnSubmit.Click, filepath.Join(root, "demo.s"))
	require.Equal(t, filedialog.SaveFile, req.Mode)
	require.Equal(t, evalRoot, req.Dir)
	require.Empty(t, exp.inlineErr, "unexpected inlineErr creating demo.s")
	require.Equal(t, explorerModeNone, exp.mode, "expected New File prompt to close on success, got mode")

	demoBytes, err := os.ReadFile(filepath.Join(root, "demo.s"))
	require.NoError(t, err, "expected demo.s on disk")
	require.Contains(t, string(demoBytes), "puts", "expected demo.s to contain gas-main puts template")
	require.Equal(t, "demo.s", ctrl.Snapshot().ActiveRelPath, "ActiveRelPath after CreateFile")

	// 3. Rename starts at the file, and stays in the folder.
	render()
	req = choose(rename, filepath.Join(t.TempDir(), "escape.s"))
	require.Equal(t, filedialog.Request{Mode: filedialog.SaveFile, Title: "Rename demo.s", Dir: evalRoot, Name: "demo.s"}, req)
	require.Contains(t, exp.inlineErr, "must stay in the open folder")
	require.FileExists(t, filepath.Join(root, "demo.s"))

	choose(rename, filepath.Join(root, "renamed.s"))
	require.Empty(t, exp.inlineErr, "unexpected inlineErr renaming demo.s")

	_, err = os.Stat(filepath.Join(root, "renamed.s"))
	require.NoError(t, err, "expected renamed.s on disk")
	_, err = os.Stat(filepath.Join(root, "demo.s"))
	require.ErrorIs(t, err, os.ErrNotExist, "expected demo.s to no longer exist after rename, stat err")
	require.Equal(t, "renamed.s", ctrl.Snapshot().ActiveRelPath, "ActiveRelPath after RenameFile")

	// 4. Enter on the focused button goes on to the dialog, and × cancels the prompt.
	exp.OpenNewFilePrompt()
	render()
	render()
	answerDialog(exp, filepath.Join(root, "enter_created.s"), nil)
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	render()
	waitDialog(t, exp)
	render()
	require.Equal(t, explorerModeNone, exp.mode, "mode after Enter (err=%q)", exp.inlineErr)
	require.FileExists(t, filepath.Join(root, "enter_created.s"))

	exp.OpenNewFilePrompt()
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

	// 6. Switching workspace root dismisses open workspace-scoped prompts (Rename Symbol / NewFile).
	secondRoot := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(secondRoot, "other.s"), []byte(".global _start\n"), 0o644))
	evalSecond, err := filepath.EvalSymlinks(secondRoot)
	if err != nil {
		evalSecond = secondRoot
	}

	exp.OpenRenameSymbolPrompt("renamed.s", 0, "main")
	render()
	require.Equal(t, explorerModeRenameSymbol, exp.mode, "expected explorerModeRenameSymbol before workspace switch")
	ctrl.OpenFolder(secondRoot)
	waitForCondition(t, 3*time.Second, "switch to secondRoot", func() bool {
		return ctrl.Snapshot().WorkspaceRoot == evalSecond
	})
	render()
	require.Equal(t, explorerModeNone, exp.mode, "expected workspace switch to close Rename Symbol prompt, got mode")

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

func TestExplorerFileDialog(t *testing.T) {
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
		exp.dialog = func(ctx context.Context, _ filedialog.Request) (string, error) {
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

		render()

		// Click Open -> starts async picker.
		exp.btnOpen.Click()
		render()
		<-started

		// Repeated click while picker is in-flight must be a no-op.
		exp.btnOpen.Click()
		render()
		require.Equal(t, int32(1), calls.Load(), "picker calls while busy")

		close(release)
		waitForCondition(t, 3*time.Second, "folder open", func() bool {
			return ctrl.Snapshot().WorkspaceRoot == evalRoot && !exp.pickerBusy.Load()
		})

		render()
		require.Empty(t, exp.inlineErr, "unexpected inlineErr after success")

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

		exp.dialog = func(context.Context, filedialog.Request) (string, error) {
			return "", errors.New("no native folder picker found")
		}

		var router input.Router
		var ops op.Ops
		render := func() {
			ops.Reset()
			_ = exp.Layout(newTestLayoutContext(&ops, &router, 240, 600), ctrl, th, ctrl.Snapshot())
			router.Frame(&ops)
		}

		render()
		exp.btnOpen.Click()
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

		exp.dialog = func(context.Context, filedialog.Request) (string, error) {
			return "", filedialog.ErrCanceled
		}

		var router input.Router
		var ops op.Ops
		render := func() {
			ops.Reset()
			_ = exp.Layout(newTestLayoutContext(&ops, &router, 240, 600), ctrl, th, ctrl.Snapshot())
			router.Frame(&ops)
		}

		beforeLogs := len(ctrl.Snapshot().Logs)
		exp.inlineErr = "stale error"
		render()
		exp.btnOpen.Click()
		render()

		waitForCondition(t, 3*time.Second, "picker cancel completion", func() bool {
			return !exp.pickerBusy.Load()
		})
		render()

		require.Empty(t, exp.inlineErr, "expected ErrCanceled to clear inlineErr silently")
		require.Len(t, ctrl.Snapshot().Logs, beforeLogs, "expected ErrCanceled not to log errors")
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
		exp.dialog = func(ctx context.Context, _ filedialog.Request) (string, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			return "", ctx.Err()
		}

		var router input.Router
		var ops op.Ops
		ops.Reset()
		_ = exp.Layout(newTestLayoutContext(&ops, &router, 240, 600), ctrl, th, ctrl.Snapshot())
		router.Frame(&ops)

		exp.btnOpen.Click()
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

func TestSaveAsSavesScratch(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte("_start:\n  ret\n"), 0o644))
	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "main.s opened", func() bool {
		return ctrl.Snapshot().ActiveTabID == "main.s"
	})
	ctrl.NewScratchTab("gas-start")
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

	root := ctrl.Snapshot().WorkspaceRoot
	asked := answerDialog(shell.explorer, filepath.Join(root, "kept.s"), nil)
	router.Queue(key.Event{Name: "S", Modifiers: key.ModCtrl | key.ModShift, State: key.Press})
	frame()
	waitDialog(t, shell.explorer)
	frame()
	require.Empty(t, shell.explorer.inlineErr)
	require.Equal(t, filedialog.Request{Mode: filedialog.SaveFile, Title: "Save As", Dir: root, Name: "main.s"}, <-asked)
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
		{"RequestRename from Search", explorerTabSearch, func(e *ExplorerPanel) { e.RequestRename(nil, snap.WorkspaceRoot, snap.ActiveRelPath) }},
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

// A tab cannot be saved under a folder that was swapped while the dialog was open:
// its ID may name another tab there.
func TestDialogOutlivedByFolder(t *testing.T) {
	ts := newTestShell(t, nil)
	first, second := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(first, "main.s"), []byte("first\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(second, "main.s"), []byte("second\n"), 0o644))
	open := func(dir string) {
		ts.ctrl.OpenFolder(dir)
		waitUntilTrue(t, "folder open", func() bool { return ts.ctrl.Snapshot().WorkspaceName == filepath.Base(dir) })
		ts.settle()
	}
	open(first)

	target := filepath.Join(first, "copy.s")
	asked, release := make(chan struct{}), make(chan struct{})
	ts.shell.explorer.dialog = func(context.Context, filedialog.Request) (string, error) {
		close(asked)
		<-release
		return target, nil
	}
	ts.command(app.CmdFileSaveAs)
	<-asked
	open(second)
	close(release)
	waitDialog(t, ts.shell.explorer)
	ts.settle()
	assert.Equal(t, app.ErrFolderChanged.Error(), ts.shell.explorer.inlineErr)
	assert.NoFileExists(t, target)
}

// With no folder open, a new tab can still be saved: its folder opens.
func TestSaveWithoutFolder(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.command(app.CmdTabNew)
	ts.settle()
	ts.ctrl.UpdateTabContent(ts.ctrl.Snapshot().ActiveTabID, "nop\n")
	ts.settle()
	path := filepath.Join(t.TempDir(), "new.s")
	asked := answerDialog(ts.shell.explorer, path, nil)
	ts.press("S", key.ModCtrl)
	waitUntilTrue(t, "saved file open", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().ActiveRelPath == "new.s"
	})
	assert.Empty(t, (<-asked).Name, "suggested name")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "nop\n", string(data))
}
