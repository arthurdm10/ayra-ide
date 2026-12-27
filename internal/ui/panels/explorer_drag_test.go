package panels

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// drag presses on row rel and holds the pointer at to.
func (r *explorerRig) drag(rel string, to image.Point) {
	r.t.Helper()
	from := r.at(rel)
	r.mouse(pointer.Move, 0, from)
	r.mouse(pointer.Press, pointer.ButtonPrimary, from)
	r.frame()
	r.mouse(pointer.Move, pointer.ButtonPrimary, from.Add(image.Pt(6, 6)))
	r.frame()
	r.mouse(pointer.Move, pointer.ButtonPrimary, to)
	r.frame()
}

func (r *explorerRig) drop(at image.Point) {
	r.t.Helper()
	r.mouse(pointer.Release, 0, at)
	r.settle()
}

func TestExplorerDragMoves(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, from, onto, want string }{
		{"onto a folder", "src/main.s", "lib", "lib/main.s"},
		{"onto a file", "src/main.s", "lib/x.s", "lib/main.s"},
		{"onto a file in the root", "src/main.s", "top.s", "main.s"},
		{"onto the empty area", "src/main.s", "", "main.s"},
		{"a folder", "src", "lib", "lib/src/main.s"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newExplorerRig(t, "src/main.s", "lib/x.s", "top.s")
			require.NoError(t, r.ctrl.OpenFile("src/main.s"))
			require.NoError(t, r.ctrl.OpenFile("top.s"))
			r.frame()

			to := r.at(tt.onto)
			r.drag(tt.from, to)
			_, ok := r.exp.dropDir()
			assert.True(t, ok)
			r.drop(to)

			assert.Empty(t, r.exp.inlineErr)
			assert.FileExists(t, filepath.Join(r.root, tt.want))
			assert.NoFileExists(t, filepath.Join(r.root, "src", "main.s"))
			assert.Equal(t, "top.s", r.ctrl.Snapshot().ActiveTabID, "the row was not opened")
			assert.True(t, r.ctrl.SelectTab(tt.want), "its tab follows")
			assert.Empty(t, r.exp.collapsed, "no folder was toggled")
			r.waitRow(tt.want, true)
			assert.Empty(t, r.asked)
		})
	}
}

func TestExplorerDragRefused(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "src/main.s", "src/sub/a.s", "top.s")
	for _, tt := range []struct {
		name, from string
		to         image.Point
	}{
		{"the folder it is in", "src/main.s", r.at("src")},
		{"a file of the same folder", "top.s", r.at("")},
		{"itself", "src", r.at("src")},
		{"its own subfolder", "src", r.at("src/sub")},
		{"above the tree", "src/main.s", image.Pt(100, 5)},
		{"beside the tree", "src/main.s", image.Pt(explorerRigW+50, r.h-5)},
	} {
		r.drag(tt.from, tt.to)
		_, ok := r.exp.dropDir()
		assert.False(t, ok, tt.name)
		r.drop(tt.to)
		assert.Empty(t, r.exp.inlineErr, tt.name)
	}

	r.drag("src/main.s", r.at(""))
	_, ok := r.exp.dropDir()
	require.True(t, ok)
	assert.True(t, r.exp.CancelDrag())
	r.frame()
	_, ok = r.exp.dropDir()
	assert.False(t, ok)
	r.drop(r.at(""))
	assert.False(t, r.exp.CancelDrag(), "no drag is left")

	assert.FileExists(t, filepath.Join(r.root, "src", "main.s"))
	assert.FileExists(t, filepath.Join(r.root, "src", "sub", "a.s"))
	assert.FileExists(t, filepath.Join(r.root, "top.s"))
}

func TestExplorerDragSmallMoveIsClick(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "a.s", "b.s")
	for _, rel := range []string{"a.s", "b.s"} {
		p := r.at(rel)
		r.mouse(pointer.Move, 0, p)
		r.mouse(pointer.Press, pointer.ButtonPrimary, p)
		r.frame()
		r.mouse(pointer.Move, pointer.ButtonPrimary, p.Add(image.Pt(1, 1)))
		r.frame()
		r.drop(p.Add(image.Pt(1, 1)))
		assert.Equal(t, rel, r.ctrl.Snapshot().ActiveTabID)
	}
}

func TestExplorerDragNameTaken(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "src/main.s", "main.s")
	r.drag("src/main.s", r.at(""))
	r.drop(r.at(""))
	assert.Contains(t, r.exp.inlineErr, "already exists")
	for _, f := range []string{"src/main.s", "main.s"} {
		got, err := os.ReadFile(filepath.Join(r.root, f))
		require.NoError(t, err)
		assert.Equal(t, f, string(got))
	}
}

func TestExplorerDragScrolls(t *testing.T) {
	t.Parallel()
	files := []string{"zz/"}
	for i := range 80 {
		files = append(files, fmt.Sprintf("d%02d/", i))
	}
	r := newExplorerRig(t, append(files, "d00/a.s")...)
	bottom := image.Pt(100, r.h-8)
	r.drag("d00/a.s", bottom)
	before := r.exp.list.Position.First
	for range 400 {
		r.now = r.now.Add(16 * time.Millisecond)
		r.frame()
	}
	assert.Greater(t, r.exp.list.Position.First, before)
	dir, ok := r.exp.dropDir()
	require.True(t, ok)
	require.Equal(t, "zz", dir, "scrolled to the last row")
	r.drop(bottom)
	assert.FileExists(t, filepath.Join(r.root, "zz", "a.s"))
}

func TestExplorerDragSourceGone(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "src/main.s", "top.s")
	r.drag("src/main.s", r.at(""))
	require.NoError(t, os.Remove(filepath.Join(r.root, "src", "main.s")))
	r.ctrl.RefreshWorkspace()
	r.waitRow("src/main.s", false)
	r.drop(r.at(""))
	assert.NotEmpty(t, r.exp.inlineErr)
	assert.FileExists(t, filepath.Join(r.root, "top.s"))
}

// A press on the scrollbar scrolls; it does not pick up the row beside it.
func TestExplorerDragIgnoresScrollbar(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "src/main.s")
	p := image.Pt(explorerRigW-2, r.at("src/main.s").Y)
	r.mouse(pointer.Press, pointer.ButtonPrimary, p)
	r.frame()
	r.mouse(pointer.Move, pointer.ButtonPrimary, r.at(""))
	r.frame()
	assert.False(t, r.exp.CancelDrag())
}

func TestShellEscapeCancelsDrag(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.s"), nil, 0o644))
	ts := newTestShell(t, nil)
	ts.ctrl.OpenFolder(dir)
	waitForCondition(t, 3*time.Second, "folder", func() bool { return ts.ctrl.Snapshot().FileTree != nil })
	ts.frame()
	ts.shell.explorer.drag = explorerDrag{pressed: true, active: true, rel: "a.s"}
	ts.press(key.NameEscape, 0)
	assert.False(t, ts.shell.explorer.CancelDrag())
}

func TestExplorerDragOtherButtonCancels(t *testing.T) {
	t.Parallel()
	r := newExplorerRig(t, "main.s", "lib/")
	to := r.at("lib")
	r.drag("main.s", to)
	r.mouse(pointer.Press, pointer.ButtonPrimary|pointer.ButtonSecondary, to)
	r.frame()
	assert.False(t, r.exp.drag.pressed)
	assert.False(t, r.exp.menu.IsOpen())
	r.mouse(pointer.Release, pointer.ButtonPrimary, to)
	r.frame()
	r.drop(to)
	assert.FileExists(t, filepath.Join(r.root, "main.s"))
}
