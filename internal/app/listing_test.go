package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
)

// mainListing is a GAS listing of main.s from newBreakpointWorkspace.
const mainListing = "   1                \t.include \"lib.inc\"\n" +
	"   1 0000 48FFC0    \t    inc %rax\n" + // a row from the included file
	"   2                \t_start:\n" +
	"   3 0000 E8000000  \t    call add_one\n" +
	"   3      00\n"

// buildWithListing makes the fake assembler leave listing text for main.s and
// builds the active tab.
func buildWithListing(t *testing.T, ctrl *Controller, backend *fakeBackend, root, listing string) StateSnapshot {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.lst")
	if err := os.WriteFile(path, []byte(listing), 0o600); err != nil {
		t.Fatal(err)
	}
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
	if ctrl.Snapshot().ShowListing {
		t.Fatal("ShowListing should default to false")
	}
	ctrl.ToggleListing()

	snap := buildWithListing(t, ctrl, backend, root, mainListing)
	if !snap.ShowListing {
		t.Fatal("ShowListing = false after ToggleListing")
	}
	if got := snap.Listing[3]; !slices.Equal(got, wantCall) {
		t.Fatalf("Listing[3] = % X, want % X (continuation row joined)", got, wantCall)
	}
	if _, ok := snap.Listing[1]; ok {
		t.Fatalf("Listing[1] = % X, want the included file's row dropped", snap.Listing[1])
	}
}

func TestListingClearedOnEdit(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	buildWithListing(t, ctrl, backend, root, mainListing)
	text := ctrl.Snapshot().ActiveContent

	ctrl.UpdateTabContent("main.s", text)
	if ctrl.Snapshot().Listing == nil {
		t.Fatal("Listing cleared though the text is unchanged")
	}
	ctrl.UpdateTabContent("main.s", text+"    ret\n")
	if ctrl.Snapshot().Listing != nil {
		t.Fatal("Listing kept after the text changed")
	}
}

func TestListingOnlyForBuiltDocument(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	buildWithListing(t, ctrl, backend, root, mainListing)

	if err := ctrl.OpenFile("lib.inc"); err != nil {
		t.Fatal(err)
	}
	if ctrl.Snapshot().Listing != nil {
		t.Fatal("lib.inc shows main.s's machine code")
	}
	if !ctrl.SelectTab("main.s") || ctrl.Snapshot().Listing == nil {
		t.Fatal("switching back to main.s did not restore its listing")
	}
}

func TestListingClearedOnFailedBuild(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	buildWithListing(t, ctrl, backend, root, mainListing)
	if ctrl.Snapshot().Listing == nil {
		t.Fatal("setup: no listing after the first build")
	}

	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return nil, errors.New("assemble failed")
	}
	if snap := runBuildAndWait(t, ctrl); snap.Listing != nil {
		t.Fatalf("Listing = %v after a failed build, want nil", snap.Listing)
	}
}

func TestABICheckAndMachineCodeTogglesPersist(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	ctrl := NewController(config.DefaultConfig(), cfgPath, "", nil, &fakeDebugEngine{}, nil)
	ctrl.ToggleABICheck()
	ctrl.ToggleListing()
	ctrl.Close()

	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Debug.ABICheck || !cfg.Editor.ShowMachineCode {
		t.Fatalf("saved abi_check=%v show_machine_code=%v, want false true", cfg.Debug.ABICheck, cfg.Editor.ShowMachineCode)
	}
	next := NewController(cfg, cfgPath, "", nil, &fakeDebugEngine{}, nil)
	defer next.Close()
	if snap := next.Snapshot(); snap.ABICheck || !snap.ShowListing {
		t.Fatalf("restarted ABICheck=%v ShowListing=%v, want false true", snap.ABICheck, snap.ShowListing)
	}
}
