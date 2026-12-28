package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// mainListing is a GAS listing of main.s from newBreakpointWorkspace.
const mainListing = "   1                \t.include \"lib.inc\"\n" +
	"   1                \tadd_one:\n" + // the included file
	"   2 0000 48FFC0    \t    inc %rax\n" +
	"   3 0003 C3        \t    ret\n" +
	"   2                \t_start:\n" +
	"   3 0004 E8000000  \t    call add_one\n" +
	"   3      00\n"

// buildWithListing makes the fake assembler leave listing text for main.s and
// builds the active tab.
func buildWithListing(t *testing.T, ctrl *Controller, backend *fakeBackend, root, listing string) StateSnapshot {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.lst")
	require.NoError(t, os.WriteFile(path, []byte(listing), 0o600))
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:   toolchain.KindGAS,
			SourcePath:  filepath.Join(root, "main.s"),
			BinarySize:  42,
			ListingPath: path,
		}, nil
	}
	return runBuildAndWait(t, ctrl)
}

var wantCall = []byte{0xE8, 0, 0, 0, 0}

func TestListingPublishedAfterBuild(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	require.False(t, ctrl.Snapshot().ShowListing, "ShowListing should default to false")
	ctrl.ToggleListing()

	snap := buildWithListing(t, ctrl, backend, root, mainListing)
	require.True(t, snap.ShowListing, "ShowListing = false after ToggleListing")
	got := snap.Listing[3]
	require.True(t, slices.Equal(got, wantCall), "Listing[3] = % X, want % X (continuation row joined)", got, wantCall)
	_, ok := snap.Listing[1]
	require.False(t, ok, "Listing[1] = % X, want the included file's row dropped", snap.Listing[1])
}

func TestListingOfIncludedTab(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	buildWithListing(t, ctrl, backend, root, mainListing)
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	require.Equal(t, map[int][]byte{2: {0x48, 0xFF, 0xC0}, 3: {0xC3}}, ctrl.Snapshot().Listing)

	ctrl.UpdateTabContent("lib.inc", ctrl.Snapshot().ActiveContent+"\n")
	require.Empty(t, ctrl.Snapshot().Listing, "bytes beside an edited included file")
	require.NoError(t, ctrl.OpenFile("main.s"))
	require.Equal(t, wantCall, ctrl.Snapshot().Listing[3])
}

func TestListingClearedOnEdit(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	buildWithListing(t, ctrl, backend, root, mainListing)
	text := ctrl.Snapshot().ActiveContent

	ctrl.UpdateTabContent("main.s", text)
	require.NotNil(t, ctrl.Snapshot().Listing, "Listing cleared though the text is unchanged")
	ctrl.UpdateTabContent("main.s", text+"    ret\n")
	require.Nil(t, ctrl.Snapshot().Listing, "Listing kept after the text changed")
}

func TestListingOnlyForBuiltDocument(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	buildWithListing(t, ctrl, backend, root, mainListing)

	require.NoError(t, ctrl.OpenFile("lib.inc"))
	require.NotEqual(t, wantCall, ctrl.Snapshot().Listing[3], "lib.inc shows main.s's machine code")
	require.NoError(t, os.WriteFile(filepath.Join(root, "other.s"), []byte("_start:\n"), 0o600))
	require.NoError(t, ctrl.OpenFile("other.s"))
	require.Nil(t, ctrl.Snapshot().Listing, "a file that was not built shows machine code")
	require.True(t, ctrl.SelectTab("main.s"), "switching back to main.s did not restore its listing")
	require.NotNil(t, ctrl.Snapshot().Listing, "switching back to main.s did not restore its listing")
}

func TestListingClearedOnFailedBuild(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	buildWithListing(t, ctrl, backend, root, mainListing)
	require.NotNil(t, ctrl.Snapshot().Listing, "setup: no listing after the first build")

	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return nil, errors.New("assemble failed")
	}
	snap := runBuildAndWait(t, ctrl)
	require.Nil(t, snap.Listing, "Listing = %v after a failed build, want nil", snap.Listing)
}

func TestABICheckAndMachineCodeTogglesPersist(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	ctrl := NewController(config.DefaultConfig(), cfgPath, "", nil, &fakeDebugEngine{}, nil)
	ctrl.ToggleABICheck()
	ctrl.ToggleListing()
	ctrl.Close()

	cfg, _, err := config.Load(cfgPath)
	require.NoError(t, err, "Load")
	require.False(t, cfg.Debug.ABICheck, "saved abi_check=%v show_machine_code=%v, want false true", cfg.Debug.ABICheck, cfg.Editor.ShowMachineCode)
	require.True(t, cfg.Editor.ShowMachineCode, "saved abi_check=%v show_machine_code=%v, want false true", cfg.Debug.ABICheck, cfg.Editor.ShowMachineCode)
	next := NewController(cfg, cfgPath, "", nil, &fakeDebugEngine{}, nil)
	defer next.Close()
	snap := next.Snapshot()
	require.False(t, snap.ABICheck, "restarted ABICheck=%v ShowListing=%v, want false true", snap.ABICheck, snap.ShowListing)
	require.True(t, snap.ShowListing, "restarted ABICheck=%v ShowListing=%v, want false true", snap.ABICheck, snap.ShowListing)
}
