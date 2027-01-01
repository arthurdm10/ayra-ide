package panels

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/stretchr/testify/require"
)

// listingBackend builds nothing but a GAS listing with four bytes on line 2 and
// ten on line 3.
type listingBackend struct {
	stubToolchainBackend
	dir string
}

const listedSource = "_start:\n    mov $1, %eax\n    .quad 1\n"

func (b listingBackend) Build(_ context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
	path := filepath.Join(b.dir, "main.lst")
	lst := "   1                \t_start:\n" +
		"   2 0000 B8010000 \t    mov $1, %eax\n" +
		"   2      00\n" +
		"   3 0005 01000000 \t    .quad 1\n" +
		"   3      00000000 \n" +
		"   3      0000\n"
	if err := os.WriteFile(path, []byte(lst), 0o600); err != nil {
		return nil, err
	}
	return &toolchain.BuildResult{Assembler: b.kind, SourcePath: req.SourcePath, ListingPath: path}, nil
}

// With the column on, the source keeps room to be read at every UI scale and
// desktop scaling, and the column follows the window and the zoom.
func TestShellListingLeavesTheSource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(listedSource), 0o600))
	cfg := config.DefaultConfig()
	cfg.Editor.ShowMachineCode = true
	backend := listingBackend{stubToolchainBackend{kind: toolchain.KindGAS}, t.TempDir()}
	ctrl := app.NewController(cfg, filepath.Join(t.TempDir(), "config.json"), "", []toolchain.Backend{backend}, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "main.s opened", func() bool { return ctrl.Snapshot().ActiveTabID == "main.s" })
	ctrl.RunBuildAndExec("", "main.s")
	waitUntilTrue(t, "listing", func() bool { snap := ctrl.Snapshot(); return !snap.Busy && snap.Listing != nil })
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	shell.inspectorHidden = false // it starts closed
	t.Cleanup(shell.Close)

	var router input.Router
	var ops op.Ops
	// columns lays the window out and returns the digit widths left for the source.
	columns := func(width int, scale float32) int {
		for range 4 {
			ops.Reset()
			gtx := newTestLayoutContext(&ops, &router, width, 800)
			gtx.Metric = unit.Metric{PxPerDp: scale, PxPerSp: scale}
			shell.Layout(gtx)
			router.Frame(&ops)
		}
		g := shell.lstGutter
		if g.bytes == 0 {
			return 0
		}
		return (g.fitted.pane - shell.editor.GutterWidth()) / g.x
	}
	for _, uiScale := range []float32{1, 1.25, 2, 2.5} {
		ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.UIScale = uiScale })
		for _, desktop := range []float32{1, 1.25} {
			for _, width := range []int{1280, 1920, 2560, 3840} {
				n := columns(width, desktop)
				g := shell.lstGutter
				t.Logf("ui %v desktop %v window %d: pane %d, %d bytes, gutter %d, source %d digits", uiScale, desktop, width, g.fitted.pane, g.bytes, shell.editor.GutterWidth(), n)
				if g.bytes > 0 {
					require.GreaterOrEqual(t, n, 20, "source columns")
				}
			}
		}
	}

	columnsAt := func(uiScale float32, width int) int {
		ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.UIScale = uiScale })
		columns(width, 1)
		return shell.lstGutter.bytes
	}
	require.Equal(t, 8, columnsAt(1, 2560), "a wide window")
	require.Zero(t, columnsAt(2, 1280), "200% in 1280x800")
	require.True(t, ctrl.Snapshot().ShowListing, "the option stays on")
	require.Equal(t, 8, columnsAt(1, 2560), "back after zooming out")

	// Editing the line with the longest run leaves the width alone.
	before := shell.editor.GutterWidth()
	edited := strings.Replace(listedSource, ".quad 1", ".quad 2", 1)
	shell.editor.SetText(edited)
	ctrl.UpdateTabContent("main.s", edited)
	columns(2560, 1)
	require.True(t, shell.lstGutter.old)
	require.Equal(t, before, shell.editor.GutterWidth())
}
