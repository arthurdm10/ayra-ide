package panels

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/filedialog"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// explorerRig drives an ExplorerPanel on a real folder through a real router.
type explorerRig struct {
	t      *testing.T
	ctrl   *app.Controller
	exp    *ExplorerPanel
	th     *uitheme.ResolvedTheme
	router input.Router
	ops    op.Ops
	root   string
	asked  <-chan filedialog.Request
	h      int
	now    time.Time
}

const explorerRigW = 260

// layoutExplorer draws exp and its dialog as the shell does.
func layoutExplorer(gtx layout.Context, exp *ExplorerPanel, ctrl *app.Controller, th *uitheme.ResolvedTheme) {
	bg := gtx
	if exp.promptOpen() {
		exp.updatePrompt(gtx, ctrl, ctrl.Snapshot())
		bg = gtx.Disabled()
	}
	exp.Layout(bg, ctrl, th, ctrl.Snapshot())
	if exp.promptOpen() {
		exp.layoutPrompt(gtx, th, ctrl.Snapshot())
	}
}

// newExplorerRig opens a folder with the given files; a name ending in "/" is a
// folder.
func newExplorerRig(t *testing.T, files ...string) *explorerRig {
	t.Helper()
	dir := t.TempDir()
	for _, f := range files {
		p := filepath.Join(dir, f)
		if f[len(f)-1] == '/' {
			require.NoError(t, os.MkdirAll(p, 0o755))
			continue
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(f), 0o644))
	}
	cfg := config.DefaultConfig()
	r := &explorerRig{t: t, ctrl: app.NewController(cfg, "", "", nil, nil, nil), exp: NewExplorerPanel(), h: 700}
	t.Cleanup(r.ctrl.Close)
	t.Cleanup(r.exp.Close)
	r.th = uitheme.Resolve(cfg, "", uitheme.NewFontRegistry())
	r.asked = answerDialog(r.exp, "", filedialog.ErrCanceled)
	r.ctrl.OpenFolder(dir)
	waitForCondition(t, 3*time.Second, "folder", func() bool { return r.ctrl.Snapshot().FileTree != nil })
	r.root = r.ctrl.Snapshot().WorkspaceRoot
	r.frame()
	r.frame()
	return r
}

func (r *explorerRig) frame() {
	r.ops.Reset()
	gtx := newTestLayoutContext(&r.ops, &r.router, explorerRigW, r.h)
	gtx.Now = r.now
	layoutExplorer(gtx, r.exp, r.ctrl, r.th)
	r.router.Frame(&r.ops)
}

// settle runs frames until the background work is done and shown.
func (r *explorerRig) settle() {
	r.t.Helper()
	r.frame()
	waitDialog(r.t, r.exp)
	r.frame()
	r.frame()
}

// waitRow waits until rel is, or is not, in the tree.
func (r *explorerRig) waitRow(rel string, want bool) {
	r.t.Helper()
	waitForCondition(r.t, 3*time.Second, "row "+rel, func() bool {
		r.frame()
		return hasVisibleRelPath(r.exp.visibleRows, rel) == want
	})
}

// at returns the window position of the middle of row rel, or of the empty area
// for "".
func (r *explorerRig) at(rel string) image.Point {
	r.t.Helper()
	if rel == "" {
		return image.Pt(100, r.h-5)
	}
	for i, row := range r.exp.visibleRows {
		if row.node.RelPath == rel {
			return image.Pt(100, r.bodyTop()+r.exp.rowTop(i)+r.exp.rowBtns[rel].size.Y/2)
		}
	}
	require.FailNow(r.t, "no row "+rel)
	return image.Point{}
}

func (r *explorerRig) bodyTop() int { return r.h - r.exp.bodySize.Y }

func (r *explorerRig) mouse(kind pointer.Kind, buttons pointer.Buttons, p image.Point) {
	r.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: buttons, Position: f32.Pt(float32(p.X), float32(p.Y))})
}

func (r *explorerRig) rightClick(rel string) {
	r.t.Helper()
	p := r.at(rel)
	r.mouse(pointer.Press, pointer.ButtonSecondary, p)
	r.mouse(pointer.Release, 0, p)
	r.frame()
	r.frame()
	require.True(r.t, r.exp.menu.IsOpen(), "menu on %q", rel)
}

// choose right-clicks rel and picks the item id.
func (r *explorerRig) choose(rel, id string) {
	r.t.Helper()
	r.rightClick(rel)
	r.pick(id)
}

func (r *explorerRig) pick(id string) {
	r.t.Helper()
	for i, it := range r.exp.menuItems() {
		if it.ID == id {
			for range i {
				r.key(key.NameDownArrow)
			}
			r.key(key.NameReturn)
			r.frame()
			require.False(r.t, r.exp.menu.IsOpen())
			return
		}
	}
	require.FailNow(r.t, "no item "+id)
}

func (r *explorerRig) key(name key.Name) {
	r.router.Queue(key.Event{Name: name, State: key.Press}, key.Event{Name: name, State: key.Release})
	r.frame()
}

// submit types text into the prompt and presses Enter.
func (r *explorerRig) submit(text string) {
	r.t.Helper()
	require.True(r.t, r.router.Source().Focused(&r.exp.input), "the prompt has the focus")
	r.exp.input.SetText(text)
	r.key(key.NameReturn)
	r.settle()
}

func menuLabels(items []components.MenuItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Label)
	}
	return out
}

func TestExplorerRightClickMenus(t *testing.T) {
	t.Parallel()
	file := []string{"Open", "Rename…", "Move…", "Duplicate", "Delete", "Copy Path", "Copy Relative Path"}
	folder := []string{"New File…", "New Folder…", "Rename…", "Move…", "Delete", "Copy Path", "Copy Relative Path"}
	empty := []string{"New File…", "New Folder…", "Refresh"}

	r := newExplorerRig(t, "a.s", "src/main.s", "src/notes.txt")
	active := r.ctrl.Snapshot().ActiveTabID
	for rel, want := range map[string][]string{"src/notes.txt": file, "src": folder, "": empty} {
		r.rightClick(rel)
		assert.Equal(t, want, menuLabels(r.exp.menuItems()), "menu of %q", rel)
		assert.Equal(t, active, r.ctrl.Snapshot().ActiveTabID)
		assert.True(t, hasVisibleRelPath(r.exp.visibleRows, "src/main.s"), "src stays expanded")
		r.key(key.NameTab)
		require.False(t, r.exp.menu.IsOpen())
	}

	r = newExplorerRig(t)
	r.rightClick("")
	assert.Equal(t, empty, menuLabels(r.exp.menuItems()), "empty workspace")
}

func TestExplorerMenuCreate(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "src/main.s")
	r.exp.collapsed["src"] = true
	r.frame()

	r.choose("src", "new-file")
	r.submit("a.s")
	require.Empty(t, r.exp.inlineErr)
	assert.FileExists(t, filepath.Join(r.root, "src", "a.s"))
	assert.Equal(t, "src/a.s", r.ctrl.Snapshot().ActiveTabID)
	assert.Equal(t, explorerModeNone, r.exp.mode)
	r.waitRow("src/a.s", true)

	r.exp.collapsed["src"] = true
	r.frame()
	r.choose("src", "new-folder")
	r.submit("sub")
	assert.DirExists(t, filepath.Join(r.root, "src", "sub"))
	r.waitRow("src/sub", true)

	r.choose("", "new-folder")
	r.submit("top")
	assert.DirExists(t, filepath.Join(r.root, "top"))
	assert.Empty(t, r.asked, "no system dialog")
}

func TestExplorerMenuRename(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "src/main.s", "src/taken.s")
	r.choose("src/main.s", "rename")
	assert.Equal(t, "main.s", r.exp.input.Text())
	r.submit("taken.s")
	assert.Contains(t, r.exp.inlineErr, "already exists")
	assert.Equal(t, explorerModeRenameEntry, r.exp.mode, "the prompt stays")
	r.submit("start.s")
	assert.Empty(t, r.exp.inlineErr)
	assert.Equal(t, explorerModeNone, r.exp.mode)
	assert.FileExists(t, filepath.Join(r.root, "src", "start.s"))
	r.waitRow("src/start.s", true)
}

func TestExplorerMenuMove(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "src/main.s", "top.s", "lib/")
	r.choose("top.s", "move")
	assert.Equal(t, ".", r.exp.input.Text())
	r.submit("missing")
	assert.NotEmpty(t, r.exp.inlineErr)
	assert.Equal(t, explorerModeMoveEntry, r.exp.mode)
	r.submit("lib/")
	assert.FileExists(t, filepath.Join(r.root, "lib", "top.s"))

	r.choose("src/main.s", "move")
	assert.Equal(t, "src", r.exp.input.Text())
	r.submit(".")
	assert.FileExists(t, filepath.Join(r.root, "main.s"))
	assert.Equal(t, explorerModeNone, r.exp.mode)
}

func TestExplorerMenuDuplicate(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "main.s")
	r.choose("main.s", "duplicate")
	r.settle()
	assert.FileExists(t, filepath.Join(r.root, "main-copy.s"))
	r.waitRow("main-copy.s", true)
}

func TestExplorerMenuDelete(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "src/main.s")
	require.NoError(t, r.ctrl.OpenFile("src/main.s"))
	r.ctrl.UpdateTabContent("src/main.s", "edited")
	r.frame()

	r.choose("src/main.s", "delete")
	heading, note, submit := r.exp.deletePrompt()
	assert.Equal(t, "Delete src/main.s?", heading)
	assert.Contains(t, note, "1 file has unsaved edits")
	assert.Equal(t, "Move to Trash", submit)
	r.key(key.NameReturn) // Cancel has the focus
	r.frame()
	assert.Equal(t, explorerModeNone, r.exp.mode)
	assert.FileExists(t, filepath.Join(r.root, "src", "main.s"))

	r.choose("src/main.s", "delete")
	r.exp.btnSubmit.Click()
	r.settle()
	_, note, submit = r.exp.deletePrompt()
	assert.Equal(t, "Delete Permanently", submit, "the trash of the tests fails")
	assert.Contains(t, note, "no trash in tests")
	assert.FileExists(t, filepath.Join(r.root, "src", "main.s"))

	r.key(key.NameReturn) // Cancel still has the focus
	r.frame()
	require.Equal(t, explorerModeNone, r.exp.mode)
	r.choose("src/main.s", "delete")
	_, _, submit = r.exp.deletePrompt()
	assert.Equal(t, "Move to Trash", submit, "a new prompt tries the trash again")
	r.exp.btnSubmit.Click()
	r.settle()
	r.exp.btnSubmit.Click()
	r.settle()
	assert.NoFileExists(t, filepath.Join(r.root, "src", "main.s"))
	assert.Equal(t, explorerModeNone, r.exp.mode)
	r.waitRow("src/main.s", false)
}

func TestExplorerPromptClosesOnFolderSwitch(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "main.s")
	r.choose("main.s", "rename")
	require.Equal(t, explorerModeRenameEntry, r.exp.mode)
	r.exp.menu.Show(image.Point{}, r.exp.menuItems())

	other := t.TempDir()
	r.ctrl.OpenFolder(other)
	waitForCondition(t, 3*time.Second, "other folder", func() bool { return r.ctrl.Snapshot().WorkspaceRoot != r.root })
	r.frame()
	assert.Equal(t, explorerModeNone, r.exp.mode)
	assert.False(t, r.exp.menu.IsOpen())
}

// A row that vanished between the menu and the choice shows an error.
func TestExplorerMenuMissingFile(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "main.s")
	r.rightClick("main.s")
	require.NoError(t, os.Remove(filepath.Join(r.root, "main.s")))
	r.pick("duplicate")
	r.settle()
	assert.NotEmpty(t, r.exp.inlineErr)
}

func TestExplorerMenuShortcut(t *testing.T) {
	t.Parallel()
	open := func(t *testing.T, mutate func(*config.Config)) *testShell {
		t.Helper()
		dir := t.TempDir()
		for i := range 60 {
			require.NoError(t, os.WriteFile(filepath.Join(dir, string(rune('a'+i%26))+string(rune('a'+i/26))+".s"), nil, 0o644))
		}
		ts := newTestShell(t, mutate)
		ts.ctrl.OpenFolder(dir)
		waitForCondition(t, 3*time.Second, "folder", func() bool { return ts.ctrl.Snapshot().FileTree != nil })
		require.NoError(t, ts.ctrl.OpenFile("zb.s"))
		ts.frame()
		ts.frame()
		return ts
	}

	ts := open(t, nil)
	exp := ts.shell.explorer
	ts.press(key.NameF10, key.ModShift)
	ts.frame()
	require.True(t, exp.menu.IsOpen())
	assert.Equal(t, "zb.s", exp.menuRel, "the active file")
	assert.NotZero(t, exp.list.Position.First, "scrolled to the active file")
	assert.True(t, ts.focused(ts.shell.panelTag(panelExplorer)) || exp.menu.Focused(newTestLayoutContext(&ts.ops, &ts.router, 1, 1)))
	ts.press(key.NameEscape, 0)
	ts.frame()
	assert.False(t, exp.menu.IsOpen())
	assert.True(t, ts.focused(ts.shell.panelTag(panelExplorer)), "focus stays in the Explorer")

	ts = open(t, func(c *config.Config) { c.KeymapPreset = config.KeymapJetBrains })
	var ran []app.CommandID
	ts.shell.dispatchHook = func(id app.CommandID) { ran = append(ran, id) }
	ts.press(key.NameF10, key.ModShift)
	ts.press(key.NameF10, key.ModShift|key.ModCtrl)
	assert.Equal(t, []app.CommandID{app.CmdRun, app.CmdExplorerMenu}, ran)
}

// The prompt does not block the editor, so its warning follows the edits.
func TestExplorerDeleteWarnsOfNewEdits(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "main.s")
	require.NoError(t, r.ctrl.OpenFile("main.s"))
	r.frame()
	r.choose("main.s", "delete")
	_, note, _ := r.exp.deletePrompt()
	assert.NotContains(t, note, "unsaved")

	r.ctrl.UpdateTabContent("main.s", "edited")
	r.frame()
	_, note, _ = r.exp.deletePrompt()
	assert.Contains(t, note, "1 file has unsaved edits")

	r.exp.btnSubmit.Click()
	r.settle()
	_, note, submit := r.exp.deletePrompt()
	assert.Equal(t, "Delete Permanently", submit)
	assert.Contains(t, note, "1 file has unsaved edits")
}

func TestShellKeepsCaretOnExplorerChange(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, name := range []string{"a.s", "b.s"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("nop\nret\n"), 0o644))
	}
	ts := newTestShell(t, nil)
	ts.ctrl.OpenFolder(dir)
	waitForCondition(t, 3*time.Second, "folder", func() bool { return ts.ctrl.Snapshot().FileTree != nil })
	root := ts.ctrl.Snapshot().WorkspaceRoot
	require.NoError(t, ts.ctrl.OpenFile("a.s"))
	ts.frame()
	ts.shell.editor.SetCaret(5, 5)
	ts.frame()

	require.NoError(t, ts.ctrl.CreateEntry(root, "", "lib", true))
	require.NoError(t, ts.ctrl.MoveEntry(root, "b.s", "lib"))
	require.NoError(t, ts.ctrl.DeleteEntry(root, "lib/b.s", true))
	ts.frame()
	start, end := ts.shell.editor.Selection()
	assert.Equal(t, []int{5, 5}, []int{start, end}, "the text was not loaded again, which also drops undo")
}

func TestShellDeleteIsDialog(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.s"), []byte("nop\n"), 0o644))
	ts := newTestShell(t, nil)
	ts.ctrl.OpenFolder(dir)
	waitForCondition(t, 3*time.Second, "folder", func() bool { return ts.ctrl.Snapshot().FileTree != nil })
	ts.frame()
	ts.frame()
	exp := ts.shell.explorer
	tree := exp.bodySize
	open := func() {
		exp.showPrompt(explorerModeDelete)
		exp.focusInput = true
		exp.entry = entryPrompt{root: ts.ctrl.Snapshot().WorkspaceRoot, rel: "a.s"}
		ts.frame()
		ts.frame()
		require.True(t, ts.shell.modalOpen(ts.ctrl.Snapshot()))
	}

	open()
	assert.Equal(t, tree, exp.bodySize, "nothing is drawn above the tree")
	assert.True(t, ts.router.Source().Focused(&exp.btnCancel))
	tabs := len(ts.ctrl.Snapshot().Tabs)
	ts.press(key.NameEscape, 0)
	assert.Equal(t, explorerModeNone, exp.mode)

	open()
	ts.press("N", key.ModShortcut)
	assert.Len(t, ts.ctrl.Snapshot().Tabs, tabs, "shortcuts wait for the answer")
	exp.btnSubmit.Click()
	ts.frame()
	waitDialog(t, exp)
	ts.frame()
	require.True(t, exp.entry.permanent, "the trash of the tests fails")
	exp.btnSubmit.Click()
	ts.frame()
	waitDialog(t, exp)
	ts.frame()
	assert.NoFileExists(t, filepath.Join(dir, "a.s"))
	assert.False(t, ts.shell.modalOpen(ts.ctrl.Snapshot()))
}

func TestShellPromptsAreDialogs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.s"), []byte("nop\n"), 0o644))
	ts := newTestShell(t, nil)
	ts.ctrl.OpenFolder(dir)
	waitForCondition(t, 3*time.Second, "folder", func() bool { return ts.ctrl.Snapshot().FileTree != nil })
	ts.frame()
	ts.frame()
	exp := ts.shell.explorer
	tree, root := exp.bodySize, ts.ctrl.Snapshot().WorkspaceRoot

	for _, mode := range []explorerMode{
		explorerModeNewFile, explorerModeRenameSymbol, explorerModeCreateFile,
		explorerModeCreateFolder, explorerModeRenameEntry, explorerModeMoveEntry,
	} {
		exp.showPrompt(mode)
		exp.focusInput = true
		exp.entry = entryPrompt{root: root}
		ts.frame()
		ts.frame()
		assert.True(t, ts.shell.modalOpen(ts.ctrl.Snapshot()), "mode %v", mode)
		assert.Equal(t, tree, exp.bodySize, "mode %v: nothing is drawn above the tree", mode)
		ts.press(key.NameEscape, 0)
		assert.Equal(t, explorerModeNone, exp.mode)
	}

	exp.activeTab = explorerTabOutline
	exp.showPrompt(explorerModeRenameEntry)
	exp.focusInput = true
	exp.entry = entryPrompt{root: root, rel: "a.s"}
	ts.frame()
	ts.frame()
	assert.Equal(t, explorerTabOutline, exp.activeTab, "the panel keeps its tab")
	require.True(t, ts.focused(&exp.input))
	exp.input.SetText("no/slash")
	ts.press(key.NameReturn, 0)
	waitDialog(t, exp)
	ts.frame()
	assert.NotEmpty(t, exp.inlineErr)
	assert.Equal(t, explorerModeRenameEntry, exp.mode, "an error keeps the dialog open")
	assert.Equal(t, explorerTabOutline, exp.activeTab, "the dialog shows the error")
	exp.input.SetText("b.s")
	ts.press(key.NameReturn, 0)
	waitDialog(t, exp)
	ts.frame()
	assert.FileExists(t, filepath.Join(dir, "b.s"))
	assert.False(t, ts.shell.modalOpen(ts.ctrl.Snapshot()))
}
