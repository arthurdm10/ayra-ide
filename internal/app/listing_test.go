package app

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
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
	ctrl.ToggleListing()
	buildWithListing(t, ctrl, backend, root, mainListing)
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	require.Equal(t, map[int][]byte{2: {0x48, 0xFF, 0xC0}, 3: {0xC3}}, ctrl.Snapshot().Listing)

	text := ctrl.Snapshot().ActiveContent
	ctrl.UpdateTabContent("lib.inc", strings.Replace(text, "inc %rax", "inc %rbx", 1))
	require.Equal(t, map[int][]byte{3: {0xC3}}, ctrl.Snapshot().Listing, "bytes beside an edited included line")
	ctrl.UpdateTabContent("lib.inc", "\n"+text)
	require.Equal(t, map[int][]byte{3: {0x48, 0xFF, 0xC0}, 4: {0xC3}}, ctrl.Snapshot().Listing, "bytes after a line added above")
	ctrl.UpdateTabContent("lib.inc", text)
	require.Equal(t, map[int][]byte{2: {0x48, 0xFF, 0xC0}, 3: {0xC3}}, ctrl.Snapshot().Listing, "bytes after undo")
	require.NoError(t, ctrl.OpenFile("main.s"))
	require.Equal(t, wantCall, ctrl.Snapshot().Listing[3])
}

func TestListingFollowsEdits(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.ToggleListing()
	buildWithListing(t, ctrl, backend, root, mainListing)
	text := ctrl.Snapshot().ActiveContent

	ctrl.UpdateTabContent("main.s", strings.Replace(text, "call add_one", "call add_two", 1))
	require.Empty(t, ctrl.Snapshot().Listing, "bytes beside an edited line")
	ctrl.UpdateTabContent("main.s", "# top\n"+text+"    ret\n")
	require.Equal(t, map[int][]byte{4: wantCall}, ctrl.Snapshot().Listing)
	ctrl.UpdateTabContent("main.s", text)
	require.Equal(t, map[int][]byte{3: wantCall}, ctrl.Snapshot().Listing, "bytes after undo")
}

func TestListingOnlyWhileShown(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	snap := buildWithListing(t, ctrl, backend, root, mainListing)
	require.Nil(t, snap.Listing, "bytes with the column hidden")
	ctrl.UpdateTabContent("main.s", "\n"+snap.ActiveContent)
	ctrl.ToggleListing()
	require.Equal(t, map[int][]byte{4: wantCall}, ctrl.Snapshot().Listing)
}

func TestBuiltListingLinesOf(t *testing.T) {
	const built = "a\nb\nc\nd\ne\n"
	of := func(lines ...int) map[int][]byte { // bytes are the built line number
		m := map[int][]byte{}
		for i := 0; i < len(lines); i += 2 {
			m[lines[i]] = []byte{byte(lines[i+1])}
		}
		return m
	}
	all := of(1, 1, 2, 2, 3, 3, 4, 4, 5, 5)
	for _, tc := range []struct {
		name, text string
		want       map[int][]byte
	}{
		{"same text", built, all},
		{"edit within a line", "a\nb\nC\nd\ne\n", of(1, 1, 2, 2, 4, 4, 5, 5)},
		{"line added", "a\nb\nx\nc\nd\ne\n", of(1, 1, 2, 2, 4, 3, 5, 4, 6, 5)},
		{"line removed", "a\nc\nd\ne\n", of(1, 1, 2, 3, 3, 4, 4, 5)},
		// lineEdit.shift calls the first two lines of such a span kept.
		{"two lines became three", "a\nx\ny\nz\nd\ne\n", of(1, 1, 5, 4, 6, 5)},
		{"separate edits", "x\na\nB\nc\nd\ny\ne\n", of(2, 1, 4, 3, 5, 4, 7, 5)},
		{"duplicated line", "a\nb\nb\nc\nd\ne\n", of(1, 1, 2, 2, 4, 3, 5, 4, 6, 5)},
		{"line changed into its neighbor", "a\nc\nc\nd\ne\n", of(1, 1, 3, 3, 4, 4, 5, 5)},
		{"nothing left", "z", of()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &builtListing{docID: "main.s", text: built, lines: all}
			require.Equal(t, tc.want, l.linesOf("main.s", tc.text))
		})
	}
}

// Whatever the edits, a line shows bytes only with the text they were built from.
func TestListingBytesStayWithTheirText(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	words := []string{"", "a", "b", "ab", "    ret", "label:", strings.Repeat("x", 5000)}
	random := func(n int) []string {
		lines := make([]string, n)
		for i := range lines {
			lines[i] = words[rng.IntN(len(words))]
		}
		return lines
	}
	for range 2000 {
		built := random(1 + rng.IntN(12))
		now := slices.Clone(built)
		for range 1 + rng.IntN(3) {
			at := rng.IntN(len(now) + 1)
			now = slices.Replace(now, at, at+rng.IntN(len(now)-at+1), random(rng.IntN(3))...)
		}
		all := map[int][]byte{}
		for i := range built {
			all[i+1] = []byte{byte(i)}
		}
		text := strings.Join(now, "\n")
		now = strings.Split(text, "\n") // no lines at all is one empty line
		l := &builtListing{docID: "main.s", text: strings.Join(built, "\n"), lines: all}
		for line, b := range l.linesOf("main.s", text) {
			require.True(t, line >= 1 && line <= len(now), "line %d of %q, built from %q", line, text, l.text)
			require.Equal(t, built[b[0]], now[line-1], "line %d of %q, built from %q", line, text, l.text)
		}
	}
}

func TestListingLinesOfAllocs(t *testing.T) {
	l := &builtListing{docID: "main.s", text: "a\nb\n", lines: map[int][]byte{2: {0xC3}}}
	for _, text := range []string{l.text, "x\na\nb\n"} {
		l.linesOf("main.s", text)
		require.Zero(t, testing.AllocsPerRun(10, func() { l.linesOf("main.s", text) }), "text %q compared again", text)
	}
}

// BenchmarkListingAfterEdit is the first Snapshot after a key in a 50,000-line
// file: typing in the one changed line, adding or removing a line, and typing
// with a second change at the far end.
func BenchmarkListingAfterEdit(b *testing.B) {
	lines := make([]string, 50_000)
	bytes := make(map[int][]byte, len(lines))
	for i := range lines {
		// Every other line repeats, as instructions do.
		lines[i] = []string{fmt.Sprintf("label_%d:", i), "    mov rax, rbx"}[i%2]
		bytes[i+1] = []byte{0x48, 0x89, 0xD8}
	}
	built := strings.Join(lines, "\n")
	edit := func(line int, typed string) string {
		label := fmt.Sprintf("label_%d:", line)
		return strings.Replace(built, label, label+typed, 1)
	}
	for name, texts := range map[string][2]string{
		"one edit":  {edit(25000, " "), edit(25000, "  ")},
		"new line":  {edit(25000, " "), edit(25000, "\n")},
		"two edits": {"; a\n" + edit(49998, " "), "; a\n" + edit(49998, "  ")},
	} {
		b.Run(name, func(b *testing.B) {
			l := &builtListing{docID: "main.s", text: built, lines: bytes}
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				l.linesOf("main.s", texts[i%2])
			}
		})
	}
}

func TestListingOnlyForBuiltDocument(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.ToggleListing()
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
	ctrl.ToggleListing()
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

// The bytes are marked old while any text of the build differs from what was
// built, and the column keeps the width of the built file's longest run.
func TestListingMarkedOldAfterEdit(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.ToggleListing()
	snap := buildWithListing(t, ctrl, backend, root, mainListing)
	require.False(t, snap.ListingOld, "old right after the build")
	require.Equal(t, len(wantCall), snap.ListingBytes, "longest run")
	built := snap.ActiveContent

	ctrl.UpdateTabContent("main.s", strings.Replace(built, "call add_one", "nop", 1))
	snap = ctrl.Snapshot()
	require.True(t, snap.ListingOld, "not old after an edit")
	require.Empty(t, snap.Listing, "the changed line keeps its bytes")
	require.NotNil(t, snap.Listing, "a built document whose byte lines all changed")
	require.Equal(t, len(wantCall), snap.ListingBytes, "the width follows the edit")

	ctrl.UpdateTabContent("main.s", strings.Clone(built))
	require.False(t, ctrl.Snapshot().ListingOld, "still old after the built text is back")

	// An include is read from disk: its unsaved edit marks its own bytes only,
	// and a build leaves the others unmarked. Saved, it marks every file.
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	require.False(t, ctrl.Snapshot().ListingOld, "an unedited include")
	ctrl.UpdateTabContent("lib.inc", ctrl.Snapshot().ActiveContent+"    nop\n")
	require.True(t, ctrl.Snapshot().ListingOld, "not old in the edited include")
	require.True(t, ctrl.SelectTab("main.s"))
	require.False(t, ctrl.Snapshot().ListingOld, "main.s old for an edit no build would read")
	require.False(t, buildWithListing(t, ctrl, backend, root, mainListing).ListingOld, "old right after a build")

	require.True(t, ctrl.SelectTab("lib.inc"))
	require.True(t, ctrl.Snapshot().ListingOld, "the unsaved include shows the bytes of the saved one")
	require.NoError(t, ctrl.SaveTab("lib.inc"))
	require.True(t, ctrl.SelectTab("main.s"))
	require.True(t, ctrl.Snapshot().ListingOld, "main.s not old after its include was saved")

	ctrl.UpdateTabContent("main.s", built+"    nop\n")
	snap = buildWithListing(t, ctrl, backend, root, mainListing)
	require.False(t, snap.ListingOld, "old after a new build")
}

// A tab that is no part of the build does not make the bytes old.
func TestListingNotOldForOtherTabs(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.ToggleListing()
	buildWithListing(t, ctrl, backend, root, mainListing)

	require.NoError(t, os.WriteFile(filepath.Join(root, "other.s"), []byte("nop\n"), 0o600))
	require.NoError(t, ctrl.OpenFile("other.s"))
	ctrl.UpdateTabContent("other.s", "ret\n")
	require.False(t, ctrl.Snapshot().ListingOld, "a file with no bytes")
	require.True(t, ctrl.SelectTab("main.s"))
	require.False(t, ctrl.Snapshot().ListingOld)
}

func TestListingOldAllocs(t *testing.T) {
	built := "a\nb\n"
	l := &builtListing{docID: "main.s", text: built}
	docs := []workspace.Document{{ID: "main.s", Content: strings.Clone(built) + "c"}}
	require.True(t, l.old("main.s", docs, nil, nil))
	require.Zero(t, testing.AllocsPerRun(10, func() { l.old("main.s", docs, nil, nil) }))

	// An include with a tab, one in the disk cache and one of a closed tab,
	// each with an equal text that is not the built string.
	inc := func(id string) lang.IncludedSource { return lang.IncludedSource{DocID: id, Text: built} }
	l = &builtListing{
		docID: "main.s", text: built, assembler: toolchain.KindGAS, asmFlags: []string{"-g"},
		included: []lang.IncludedSource{inc("open.inc"), inc("cached.inc"), inc("closed.h")},
		names:    []string{"open.inc", "cached.inc", "closed.h"},
	}
	docs = []workspace.Document{{ID: "open.inc", Content: strings.Clone(built), SavedContent: strings.Clone(built)}}
	disk := map[string]string{"cached.inc": strings.Clone(built)}
	closed := map[string]string{"closed.h": strings.Clone(built)}
	flags := []string{"-g"}
	require.False(t, l.old("open.inc", docs, disk, closed))
	require.False(t, l.builtWithOther(toolchain.KindGAS, nil, flags))
	require.Zero(t, testing.AllocsPerRun(10, func() {
		l.old("open.inc", docs, disk, closed)
		l.builtWithOther(toolchain.KindGAS, nil, flags)
	}))
}

// builtWithInclude builds main.s with the listing column on and lib.inc not
// open, the state each staleness test starts from.
func builtWithInclude(t *testing.T) (*Controller, *fakeBackend, string) {
	t.Helper()
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.ToggleListing()
	require.False(t, buildWithListing(t, ctrl, backend, root, mainListing).ListingOld, "old right after the build")
	return ctrl, backend, root
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
}

func listingOld(t *testing.T, ctrl *Controller) bool {
	t.Helper()
	require.True(t, ctrl.SelectTab("main.s"))
	return ctrl.Snapshot().ListingOld
}

// editInclude saves text as lib.inc in a tab and closes it.
func editInclude(t *testing.T, ctrl *Controller, text string) {
	t.Helper()
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	ctrl.UpdateTabContent("lib.inc", text)
	require.NoError(t, ctrl.SaveTab("lib.inc"))
	ctrl.CloseTab("lib.inc")
}

func TestListingOldAfterClosedIncludeSaved(t *testing.T) {
	for _, name := range []string{"lib.inc", "lib.h"} { // in the disk cache or not
		t.Run(name, func(t *testing.T) {
			ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
			ctrl.ToggleListing()
			lib := readFile(t, filepath.Join(root, "lib.inc"))
			writeFile(t, filepath.Join(root, name), lib)
			main := strings.Replace(readFile(t, filepath.Join(root, "main.s")), "lib.inc", name, 1)
			writeFile(t, filepath.Join(root, "main.s"), main)
			ctrl.CloseTab("main.s")
			require.NoError(t, ctrl.OpenFile("main.s"))
			listing := strings.Replace(mainListing, "lib.inc", name, 1)
			require.False(t, buildWithListing(t, ctrl, backend, root, listing).ListingOld)

			for _, step := range []struct {
				text string
				old  bool
			}{{lib + "    nop\n", true}, {lib, false}} {
				require.NoError(t, ctrl.OpenFile(name))
				ctrl.UpdateTabContent(name, step.text)
				require.NoError(t, ctrl.SaveTab(name))
				ctrl.CloseTab(name)
				require.Equal(t, step.old, listingOld(t, ctrl), "after saving %q and closing", step.text)
			}
		})
	}
}

// Without a snapshot between them, closing a tab is the only sign of the edit.
func TestListingOldAfterIncludeSavedDuringNoFrame(t *testing.T) {
	ctrl, _, root := builtWithInclude(t)
	editInclude(t, ctrl, readFile(t, filepath.Join(root, "lib.inc"))+"    nop\n")
	require.True(t, listingOld(t, ctrl))
}

// An outside change of a closed file is seen when the folder is rescanned.
func TestListingOldAfterIncludeChangedOutside(t *testing.T) {
	ctrl, backend, root := builtWithInclude(t)
	path := filepath.Join(root, "lib.inc")
	lib := readFile(t, path)
	refresh := func() {
		ctrl.RefreshWorkspace()
		ctrl.wg.Wait()
	}

	writeFile(t, path, lib+"    nop\n")
	refresh()
	require.True(t, listingOld(t, ctrl), "changed")
	writeFile(t, path, lib)
	refresh()
	require.False(t, listingOld(t, ctrl), "changed back")
	require.NoError(t, os.Remove(path))
	refresh()
	require.True(t, listingOld(t, ctrl), "deleted")

	// A change the IDE did not see before the build is part of the build.
	writeFile(t, path, lib+"    nop\n")
	cached := ctrl.diskAsmFiles["lib.inc"]
	require.False(t, buildWithListing(t, ctrl, backend, root, mainListing).ListingOld, "old right after a build")
	require.Equal(t, cached, ctrl.diskAsmFiles["lib.inc"], "a build changed the texts Rename and the index read")
	writeFile(t, path, lib)
	refresh()
	require.True(t, listingOld(t, ctrl), "back to what the IDE had seen before the build")
}

// A scan that began before a build read the files before the assembler did.
func TestListingNotOldForIncludeChangedDuringScan(t *testing.T) {
	ctrl, backend, root := builtWithInclude(t)
	path := filepath.Join(root, "lib.inc")
	ctrl.mu.Lock()
	built, tree := ctrl.listing, ctrl.ws.Tree()
	ctrl.mu.Unlock()
	files, paths := collectDiskAsmFiles(root, tree)

	writeFile(t, path, readFile(t, path)+"    nop\n")
	require.False(t, buildWithListing(t, ctrl, backend, root, mainListing).ListingOld, "old right after the build")
	ctrl.mu.Lock()
	ctrl.applyDiskScanLocked(built, tree, files, paths)
	ctrl.mu.Unlock()
	require.False(t, listingOld(t, ctrl), "old by the text the scan read before the build")

	ctrl.RefreshWorkspace()
	ctrl.wg.Wait()
	require.False(t, listingOld(t, ctrl), "old after a scan of the built text")
}

func TestListingNotOldForIncludeChangedBeforeBuild(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.ToggleListing()
	path := filepath.Join(root, "lib.inc")
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	ctrl.CloseTab("lib.inc")
	writeFile(t, path, readFile(t, path)+"    nop\n")
	require.True(t, ctrl.SelectTab("main.s"))
	require.False(t, buildWithListing(t, ctrl, backend, root, mainListing).ListingOld)
}

func TestListingOldAfterOpenIncludeDeleted(t *testing.T) {
	ctrl, _, root := builtWithInclude(t)
	path := filepath.Join(root, "lib.inc")
	lib := readFile(t, path)
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	require.NoError(t, os.Remove(path))
	ctrl.CheckDisk()
	require.True(t, listingOld(t, ctrl), "deleted, tab open")
	require.True(t, ctrl.closeTab("lib.inc", true), "discard the deleted file's tab")
	require.True(t, listingOld(t, ctrl), "deleted, tab closed")
	writeFile(t, path, lib)
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	require.False(t, listingOld(t, ctrl), "restored")
}

// A dirty tab does not hide that the saved file is not the built one.
func TestListingOldForSavedThenEditedInclude(t *testing.T) {
	ctrl, _, _ := builtWithInclude(t)
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	text := ctrl.Snapshot().ActiveContent
	ctrl.UpdateTabContent("lib.inc", text+"    nop\n")
	require.NoError(t, ctrl.SaveTab("lib.inc"))
	ctrl.UpdateTabContent("lib.inc", text)
	require.True(t, ctrl.Snapshot().ListingOld, "in the include")
	require.True(t, listingOld(t, ctrl), "in main.s")
}

func TestListingOldAfterBuildInputsChange(t *testing.T) {
	ctrl, _, root := builtWithInclude(t)
	project := filepath.Join(root, workspace.ProjectFileName)
	set := func(json string) bool {
		writeFile(t, project, json)
		ctrl.RefreshWorkspace()
		ctrl.wg.Wait()
		return ctrl.Snapshot().ListingOld
	}
	require.True(t, set(`{"extra_asm_flags": ["--defsym", "A=1"]}`), "assembler flags")
	require.True(t, set(`{"include_paths": ["inc"]}`), "include paths")
	require.False(t, set(`{"extra_link_flags": ["-s"], "link_libc": true}`), "link options")

	ctrl.assemblerList = append(ctrl.assemblerList, toolchain.KindNASM)
	ctrl.CycleAssembler()
	require.True(t, ctrl.Snapshot().ListingOld, "another assembler")
	ctrl.CycleAssembler()
	require.False(t, ctrl.Snapshot().ListingOld, "the built assembler again")
}

// The bytes of a renamed include are still those of its lines, so they stay,
// marked old: the build may not find the file under its new name.
func TestListingFollowsRenamedInclude(t *testing.T) {
	for name, rename := range map[string]func(*Controller, string, string) error{
		"RenameFile": (*Controller).RenameFile,
		"RenameEntry": func(c *Controller, from, to string) error {
			return c.RenameEntry(c.Snapshot().WorkspaceRoot, from, to)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, _, _ := builtWithInclude(t)
			bytes := map[int][]byte{2: {0x48, 0xFF, 0xC0}, 3: {0xC3}}
			require.NoError(t, rename(ctrl, "lib.inc", "util.inc"))
			ctrl.wg.Wait()
			require.NoError(t, ctrl.OpenFile("util.inc"))
			snap := ctrl.Snapshot()
			require.Equal(t, bytes, snap.Listing)
			require.True(t, snap.ListingOld)

			require.NoError(t, rename(ctrl, "util.inc", "lib.inc"))
			ctrl.wg.Wait()
			// The include line the rename rewrote is an unsaved edit of main.s.
			require.True(t, ctrl.SelectTab("main.s"))
			ctrl.UpdateTabContent("main.s", strings.Replace(ctrl.Snapshot().ActiveContent, "util.inc", "lib.inc", 1))
			require.True(t, ctrl.SelectTab("lib.inc"))
			snap = ctrl.Snapshot()
			require.Equal(t, bytes, snap.Listing)
			require.False(t, snap.ListingOld, "old under the built name again")
		})
	}
}

// Save As leaves the included file where it was, so the build is as before.
func TestListingNotOldAfterIncludeSavedAs(t *testing.T) {
	ctrl, _, _ := builtWithInclude(t)
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	require.NoError(t, ctrl.SaveAs("lib.inc", "copy.inc"))
	require.False(t, listingOld(t, ctrl), "in main.s")
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	snap := ctrl.Snapshot()
	require.False(t, snap.ListingOld, "in the include")
	require.Equal(t, map[int][]byte{2: {0x48, 0xFF, 0xC0}, 3: {0xC3}}, snap.Listing)
}

// No frame runs between the deletion and the closing of the tab.
func TestListingOldAfterDeletedIncludeClosedAndRestored(t *testing.T) {
	ctrl, _, root := builtWithInclude(t)
	path := filepath.Join(root, "lib.inc")
	lib := readFile(t, path)
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	require.NoError(t, os.Remove(path))
	ctrl.CheckDisk()
	require.True(t, ctrl.closeTab("lib.inc", true))
	require.True(t, listingOld(t, ctrl), "deleted")

	writeFile(t, path, lib)
	ctrl.RefreshWorkspace()
	ctrl.wg.Wait()
	require.False(t, listingOld(t, ctrl), "restored")
}

// Another file moved onto an include counts by its text.
func TestListingComparesFileMovedOntoInclude(t *testing.T) {
	ctrl, _, root := builtWithInclude(t)
	writeFile(t, filepath.Join(root, "same.inc"), readFile(t, filepath.Join(root, "lib.inc")))
	require.NoError(t, ctrl.RenameFile("same.inc", "lib.inc"))
	ctrl.wg.Wait()
	require.False(t, listingOld(t, ctrl))
}
