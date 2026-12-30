package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func numberedLines(n int, eol string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "    mov eax, %d%s", i, eol)
	}
	return b.String()
}

func newFileWorkspace(t *testing.T, dbg *fakeDebugEngine, files map[string]string) (*Controller, *fakeBackend, string) {
	t.Helper()
	if dbg == nil {
		dbg = &fakeDebugEngine{available: true}
	}
	root := t.TempDir()
	for name, text := range files {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0o644))
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	c := newTestController(t, config.DefaultConfig(), []toolchain.Backend{fb}, dbg)
	waitForWorkspaceOpen(t, c, root)
	return c, fb, root
}

func discardClose(t *testing.T, c *Controller, id string) {
	t.Helper()
	require.False(t, c.CloseTab(id), "a dirty tab is held")
	_, err := c.ResolveUnsaved(UnsavedDiscard)
	require.NoError(t, err)
	_, open := c.TabContent(id)
	require.False(t, open)
}

// editPanics reports a panic of UpdateTabContent, which leaves c.mu locked.
func editPanics(c *Controller, id, text string) (panicked any) {
	defer func() {
		if panicked = recover(); panicked != nil {
			c.mu.Unlock()
		}
	}()
	c.UpdateTabContent(id, text)
	return nil
}

// The table of built lines must follow a text that changes with its tab closed.
func TestBuiltLinesAfterTabClosed(t *testing.T) {
	src := numberedLines(40, "\n")
	addNearEnd := strings.Replace(src, "    mov eax, 39\n", "    mov eax, 39\n    nop\n", 1)
	start := func(t *testing.T) (*Controller, *fakeDebugEngine, string) {
		dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
		c, _, root := newFileWorkspace(t, dbg, map[string]string{"main.s": src})
		require.NoError(t, c.OpenFile("main.s"))
		c.StartDebug(src, "main.s")
		waitUntil(t, 5*time.Second, "stop", func() bool { return c.Snapshot().DebugState == DebugStopped })
		return c, dbg, root
	}
	t.Run("control_no_discard", func(t *testing.T) {
		c, _, _ := start(t)
		assert.Nil(t, editPanics(c, "main.s", numberedLines(5, "\n")))
		assert.Nil(t, editPanics(c, "main.s", addNearEnd))
	})
	for _, ended := range []bool{false, true} {
		t.Run(fmt.Sprintf("discard_program_ended=%v", ended), func(t *testing.T) {
			c, dbg, _ := start(t)
			if ended {
				dbg.closeEvents()
				waitUntil(t, 5*time.Second, "idle", func() bool { return c.Snapshot().DebugState == DebugIdle })
			}
			require.Nil(t, editPanics(c, "main.s", numberedLines(5, "\n")))
			discardClose(t, c, "main.s")
			require.NoError(t, c.OpenFile("main.s"))
			assert.Nil(t, editPanics(c, "main.s", addNearEnd), "PANIC")
		})
	}
	t.Run("closed_file_changes_on_disk", func(t *testing.T) {
		c, _, root := start(t)
		require.Nil(t, editPanics(c, "main.s", numberedLines(5, "\n")))
		require.NoError(t, c.SaveTab("main.s"))
		require.True(t, c.CloseTab("main.s"))
		require.NoError(t, os.WriteFile(filepath.Join(root, "main.s"), []byte(src), 0o644))
		require.NoError(t, c.OpenFile("main.s"))
		assert.Nil(t, editPanics(c, "main.s", addNearEnd), "PANIC")
	})
}

// So it must when another file takes the path.
func TestBuiltLinesOfReplacedFile(t *testing.T) {
	src := numberedLines(40, "\n")
	for _, how := range []string{"create_over_open_tab", "delete_and_recreate", "save_as_over_closed"} {
		t.Run(how, func(t *testing.T) {
			dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
			c, _, root := newFileWorkspace(t, dbg, map[string]string{"main.s": src})
			require.NoError(t, c.OpenFile("main.s"))
			c.StartDebug(src, "main.s")
			waitUntil(t, 5*time.Second, "stop", func() bool { return c.Snapshot().DebugState == DebugStopped })
			require.Nil(t, editPanics(c, "main.s", "nop\n"))
			require.NoError(t, c.SaveTab("main.s"))
			switch how {
			case "delete_and_recreate":
				require.NoError(t, c.DeleteEntry(root, "main.s", true))
				require.NoError(t, c.CreateEntry(root, "", "main.s", false))
				require.Nil(t, editPanics(c, "main.s", src)) // paste a program
			case "save_as_over_closed":
				require.True(t, c.CloseTab("main.s"))
				id := c.NewScratchTab(toolchain.Templates()[0].ID).ID
				require.NoError(t, c.SaveAs(id, "main.s"))
			default:
				require.NoError(t, c.CreateFile("main.s", toolchain.Templates()[0].ID))
			}
			text := c.Snapshot().ActiveContent
			require.Greater(t, strings.Count(text, "\n"), 4)
			assert.Nil(t, editPanics(c, "main.s", text+"nop\n"), "PANIC")
			c.mu.Lock()
			defer c.mu.Unlock()
			if table, ok := c.builtLines["main.s"]; ok {
				assert.Len(t, table, strings.Count(text, "\n")+2, "table length against the lines of the text")
			}
		})
	}
}

func TestDiscardMovesBreakpointsBack(t *testing.T) {
	c, _, _ := newFileWorkspace(t, nil, map[string]string{"main.s": numberedLines(40, "\n")})
	require.NoError(t, c.OpenFile("main.s"))
	c.ToggleBreakpoint("main.s", 29)
	require.Equal(t, []int{30}, c.Snapshot().Breakpoints)
	all := strings.SplitAfter(numberedLines(40, "\n"), "\n")
	c.UpdateTabContent("main.s", strings.Join(all[23:], "")) // drop 23 lines
	require.Equal(t, []int{7}, c.Snapshot().Breakpoints)
	discardClose(t, c, "main.s")
	require.NoError(t, c.OpenFile("main.s"))
	require.Equal(t, numberedLines(40, "\n"), c.Snapshot().ActiveContent)
	assert.Equal(t, []int{30}, c.Snapshot().Breakpoints)
}

func TestBreakpointsOfCRLFFile(t *testing.T) {
	for name, eol := range map[string]string{"control_LF": "\n", "CRLF": "\r\n"} {
		t.Run(name, func(t *testing.T) {
			c, _, _ := newFileWorkspace(t, nil, map[string]string{"main.s": numberedLines(30, eol)})
			require.NoError(t, c.OpenFile("main.s"))
			require.Equal(t, numberedLines(30, eol), c.Snapshot().ActiveContent)
			c.ToggleBreakpoint("main.s", 19)
			// The editor's text always has LF.
			edited := strings.Replace(numberedLines(30, "\n"), "mov eax, 4\n", "mov eax, 4\n    nop\n", 1)
			c.UpdateTabContent("main.s", edited)
			assert.Equal(t, []int{21}, c.Snapshot().Breakpoints)

			c.UpdateTabContent("main.s", "nop\n")
			c.UpdateTabContent("main.s", edited)
			assert.Equal(t, []int{21}, c.Snapshot().Breakpoints, "after undo")
		})
	}
}

// The bytes of a CRLF file stay beside their lines after the first edit.
func TestListingOfCRLFFile(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.ToggleListing()
	text := ctrl.Snapshot().ActiveContent
	require.True(t, ctrl.CloseTab("main.s"))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.s"), []byte(strings.ReplaceAll(text, "\n", "\r\n")), 0o644))
	require.NoError(t, ctrl.OpenFile("main.s"))
	snap := buildWithListing(t, ctrl, backend, root, mainListing)
	require.Equal(t, map[int][]byte{3: wantCall}, snap.Listing)
	require.False(t, snap.ListingOld)

	ctrl.UpdateTabContent("main.s", "\n"+text)
	require.Equal(t, map[int][]byte{4: wantCall}, ctrl.Snapshot().Listing)
}

func TestTestcasesOfReplacedLesson(t *testing.T) {
	for _, switchLesson := range []bool{false, true} {
		t.Run(fmt.Sprintf("switch=%v", switchLesson), func(t *testing.T) {
			dir := t.TempDir()
			prog := filepath.Join(dir, "progress.json")
			c, fb := newTutorialController(t, filepath.Join(dir, "lessons"), prog, 42, &fakeDebugEngine{available: true})
			started, gate := filepath.Join(dir, "started"), filepath.Join(dir, "gate")
			bin := filepath.Join(dir, "slow")
			require.NoError(t, os.WriteFile(bin, fmt.Appendf(nil, "#!/bin/sh\n: > %s\nwhile [ ! -e %s ]; do sleep 0.02; done\nexit 42\n", started, gate), 0o755))
			fb.buildFn = func(_ context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
				return &toolchain.BuildResult{Assembler: toolchain.KindGAS, SourcePath: req.SourcePath, BinaryPath: bin}, nil
			}
			startLessonAndWait(t, c, "first-steps", "first-program", "gas")
			c.RunTestcases("", "")
			waitUntil(t, 5*time.Second, "program runs", func() bool { _, err := os.Stat(started); return err == nil })

			if switchLesson {
				c.StartLesson("first-steps", "registers-arithmetic", "gas")
				waitUntil(t, 5*time.Second, "lesson B", func() bool {
					s := c.Snapshot()
					return s.Tutorial.Active != nil && strings.Contains(s.WorkspaceRoot, "registers-arithmetic")
				})
				for i := range 20 { // go to B's step with the tests objective
					c.LessonGoto(i)
					if _, ok := objectiveByID(c.Snapshot().Tutorial.Active, "result"); ok {
						break
					}
				}
				o, ok := objectiveByID(c.Snapshot().Tutorial.Active, "result")
				require.True(t, ok)
				require.False(t, o.Passed)
				require.Nil(t, c.Snapshot().Tests)
			}
			require.NoError(t, os.WriteFile(gate, nil, 0o644))
			waitUntil(t, 10*time.Second, "batch done", func() bool { return !c.Snapshot().Busy })
			if !switchLesson {
				require.NotNil(t, c.Snapshot().Tests, "control")
				return
			}
			assert.Nil(t, c.Snapshot().Tests, "lesson B shows lesson A's results")
			o, _ := objectiveByID(c.Snapshot().Tutorial.Active, "result")
			assert.False(t, o.Passed, "lesson B's objective passed by lesson A's tests")
		})
	}
}

func TestBuildOfReplacedWorkspace(t *testing.T) {
	c, fb, _ := newFileWorkspace(t, nil, map[string]string{"main.s": "bogus\n"})
	require.NoError(t, c.OpenFile("main.s"))
	entered, gate := make(chan struct{}), make(chan struct{})
	fb.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		close(entered)
		<-gate
		return &toolchain.BuildResult{Assembler: toolchain.KindGAS, SourcePath: "main.s", BuildLog: "main.s:1: Error: no such instruction\n"}, fmt.Errorf("as failed")
	}
	c.RunBuildAndExec("", "main.s")
	<-entered
	other := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(other, "main.s"), []byte("nop\n"), 0o644))
	waitForWorkspaceOpen(t, c, other)
	close(gate)
	waitUntil(t, 5*time.Second, "idle", func() bool { return !c.Snapshot().Busy })
	for _, d := range c.Snapshot().Diagnostics {
		assert.NotContains(t, d.Message, "no such instruction", "folder B shows folder A's error on %s:%d", d.DocID, d.Line)
	}
}

func TestStopDuringRunBuild(t *testing.T) {
	c, fb, root := newFileWorkspace(t, nil, map[string]string{"main.s": "nop\n"})
	require.NoError(t, c.OpenFile("main.s"))
	marker, bin := filepath.Join(root, "ran"), filepath.Join(t.TempDir(), "prog")
	require.NoError(t, os.WriteFile(bin, fmt.Appendf(nil, "#!/bin/sh\n: > %s\n", marker), 0o755))
	entered := make(chan struct{})
	fb.buildFn = func(ctx context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		close(entered)
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done(): // the build ends all the same, as if it was just done
		}
		return &toolchain.BuildResult{Assembler: toolchain.KindGAS, SourcePath: req.SourcePath, BinaryPath: bin}, nil
	}
	c.RunBuildAndExec("", "main.s")
	<-entered
	c.StopDebug()
	waitUntil(t, 10*time.Second, "idle", func() bool { return !c.Snapshot().Busy })
	assert.Equal(t, "Run stopped", c.Snapshot().StatusText)
	assert.NoFileExists(t, marker, "the program ran after Stop")
}

func TestListingClearedWithWorkspace(t *testing.T) {
	c, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	c.ToggleListing()
	require.NotEmpty(t, buildWithListing(t, c, backend, root, mainListing).Listing)
	other := t.TempDir()
	// add_one is somewhere else here, and nothing was built.
	require.NoError(t, os.WriteFile(filepath.Join(other, "main.s"), []byte("nop\n_start:\n    call add_one\n"), 0o644))
	waitForWorkspaceOpen(t, c, other)
	require.NoError(t, c.OpenFile("main.s"))
	s := c.Snapshot()
	require.Equal(t, other, s.WorkspaceRoot)
	assert.Empty(t, s.Listing, "bytes of the previous folder")
}

func TestDefinitionInSavedAndClosedFile(t *testing.T) {
	for _, closeIt := range []bool{false, true} {
		t.Run(fmt.Sprintf("closed=%v", closeIt), func(t *testing.T) {
			mainSrc := "    call foo\n    call helper\n"
			util := "foo:\n    ret\n"
			c, _, root := newFileWorkspace(t, nil, map[string]string{"main.s": mainSrc, "util.s": util})
			require.NoError(t, c.OpenFile("main.s"))
			require.NoError(t, c.OpenFile("util.s"))
			c.UpdateTabContent("util.s", "helper:\n    ret\n"+numberedLines(20, "\n")+util)
			require.NoError(t, c.SaveTab("util.s"))
			if closeIt {
				require.True(t, c.CloseTab("util.s"))
			}
			disk, err := os.ReadFile(filepath.Join(root, "util.s"))
			require.NoError(t, err)
			require.Contains(t, string(disk), "helper:")
			assert.True(t, c.GotoDefinition("main.s", strings.Index(mainSrc, "helper")+1), "helper not found")
			if closeIt {
				c.CloseTab("util.s")
			}
			require.True(t, c.GotoDefinition("main.s", strings.Index(mainSrc, "foo")+1))
			assert.Equal(t, 23, c.Snapshot().Reveal.Line, "line of foo")
		})
	}
}

// Opening a file or a folder raises wsGen before it is known whether the
// workspace is replaced; a search of the one that stays must still end.
func TestSearchEndsWhenNoFolderIsOpened(t *testing.T) {
	files := map[string]string{"main.s": "needle\n"}
	for i := range 200 { // so that the search is still running below
		files[fmt.Sprintf("f%03d.s", i)] = strings.Repeat("    nop\n", 4000)
	}
	c, _, root := newFileWorkspace(t, nil, files)
	c.SearchWorkspace("needle", lang.SearchOptions{})
	c.OpenFolder(filepath.Join(root, "missing"))
	waitUntil(t, 10*time.Second, "search ends", func() bool { return !c.Snapshot().SearchBusy })
	assert.Len(t, c.Snapshot().SearchResults, 1)
}
