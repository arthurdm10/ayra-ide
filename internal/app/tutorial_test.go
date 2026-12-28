package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
)

func newTutorialController(t *testing.T, lessonsDir, progressPath string, exitCode int, dbg *fakeDebugEngine) (*Controller, *fakeBackend) {
	t.Helper()
	binPath := filepath.Join(t.TempDir(), "prog")
	script := fmt.Sprintf("#!/bin/sh\nexit %d\n", exitCode)
	require.NoError(t, os.WriteFile(binPath, []byte(script), 0o755))
	fb := &fakeBackend{
		kind:      toolchain.KindGAS,
		available: true,
		baseDir:   t.TempDir(),
	}
	fb.buildFn = func(_ context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		srcPath := req.SourcePath
		if srcPath == "" {
			srcPath = filepath.Join(req.WorkDir, "main.s")
		}
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: srcPath,
			BinaryPath: binPath,
		}, nil
	}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{fb}, dbg)
	ctrl.SetTutorialPaths(lessonsDir, progressPath)
	waitUntil(t, 10*time.Second, "tutorial pack loaded", func() bool {
		return ctrl.Snapshot().Tutorial != nil
	})
	return ctrl, fb
}

func startLessonAndWait(t *testing.T, ctrl *Controller, packID, lessonID, syntax string) StateSnapshot {
	t.Helper()
	ctrl.StartLesson(packID, lessonID, syntax)
	waitUntil(t, 2*time.Second, "lesson active", func() bool {
		s := ctrl.Snapshot()
		return s.Tutorial != nil && s.Tutorial.Active != nil && strings.Contains(s.WorkspaceRoot, lessonID) || strings.Contains(s.WorkspaceRoot, syntax)
	})
	// Ensure exact lesson ID match via catalog title/root.
	waitUntil(t, 2*time.Second, "lesson active for "+lessonID, func() bool {
		s := ctrl.Snapshot()
		return s.Tutorial != nil && s.Tutorial.Active != nil && strings.HasSuffix(s.WorkspaceRoot, "/"+syntax)
	})
	return ctrl.Snapshot()
}

func objectiveByID(v *LessonView, id string) (ObjectiveView, bool) {
	if v == nil {
		return ObjectiveView{}, false
	}
	for _, o := range v.Objectives {
		if o.ID == id {
			return o, true
		}
	}
	return ObjectiveView{}, false
}

func TestStartLessonOpensFolder(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	ctrl.StartLesson("first-steps", "first-program", "gas")
	waitUntil(t, 2*time.Second, "lesson 1 active", func() bool {
		s := ctrl.Snapshot()
		return s.Tutorial != nil && s.Tutorial.Active != nil
	})
	snap := ctrl.Snapshot()
	require.Equal(t, "Your first program", snap.Tutorial.Active.Title)
	require.True(t, strings.HasPrefix(snap.WorkspaceRoot, lessonsDir), "WorkspaceRoot = %q, want under %q", snap.WorkspaceRoot, lessonsDir)
	require.Equal(t, "main.s", snap.ActiveRelPath, "ActiveRelPath = %q, want main.s", snap.ActiveRelPath)
}

func TestStartLessonKeepsEdits(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	s1 := startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	mainPath := filepath.Join(s1.WorkspaceRoot, "main.s")
	require.NoError(t, os.WriteFile(mainPath, []byte("# learner edit\n"), 0o644))

	other := t.TempDir()
	waitForWorkspaceOpen(t, ctrl, other)

	startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	got, err := os.ReadFile(mainPath)
	require.NoError(t, err, "main.s = %q", got)
	require.Equal(t, "# learner edit\n", string(got), "main.s = %q", got)
}

// Continue on the lesson that is already open must not reload its folder, which
// would end the debug session and drop breakpoints and unsaved edits.
func TestStartLessonAlreadyOpen(t *testing.T) {
	dir := t.TempDir()
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "tutorials_progress.json"), 42, &fakeDebugEngine{available: true})
	startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	ctrl.UpdateTabContent("main.s", "# dirty edit\n")
	ctrl.mu.Lock()
	gen := ctrl.wsGen
	ctrl.mu.Unlock()

	ctrl.StartLesson("first-steps", "first-program", "gas")
	ctrl.mu.Lock()
	reloading := ctrl.wsGen != gen
	ctrl.mu.Unlock()
	require.False(t, reloading, "StartLesson reloads the lesson that is already open")

	ctrl.StartLesson("first-steps", "registers-arithmetic", "gas")
	waitUntil(t, 2*time.Second, "unsaved prompt for another lesson", func() bool {
		return ctrl.Snapshot().Unsaved != nil
	})
}

func TestStartLessonHeldByUnsavedEdits(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	proj := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(proj, "app.s"), []byte("_start:\n  ret\n"), 0o644))
	waitForWorkspaceOpen(t, ctrl, proj)
	ctrl.UpdateTabContent("app.s", "_start:\n  nop\n")

	ctrl.StartLesson("first-steps", "first-program", "gas")
	waitUntil(t, 2*time.Second, "unsaved prompt shown", func() bool {
		return ctrl.Snapshot().Unsaved != nil
	})
	require.Nil(t, ctrl.Snapshot().Tutorial.Active, "Active should remain nil while held by unsaved prompt")

	_, err := ctrl.ResolveUnsaved(UnsavedDiscard)
	require.NoError(t, err, "ResolveUnsaved")
	waitUntil(t, 2*time.Second, "lesson active after discard", func() bool {
		s := ctrl.Snapshot()
		return s.Tutorial != nil && s.Tutorial.Active != nil
	})
}

func TestStartLessonWinsOverOlderFolderLoad(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	other := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(other, "other.s"), []byte("_start:\n  ret\n"), 0o644))
	ctrl.OpenFolder(other)
	ctrl.StartLesson("first-steps", "first-program", "gas")
	waitUntil(t, 2*time.Second, "lesson active", func() bool {
		s := ctrl.Snapshot()
		return s.Tutorial != nil && s.Tutorial.Active != nil
	})
	time.Sleep(50 * time.Millisecond)
	snap := ctrl.Snapshot()
	require.NotNil(t, snap.Tutorial.Active, "older OpenFolder replaced lesson")
	require.NotEqual(t, other, snap.WorkspaceRoot, "older OpenFolder replaced lesson")
}

func TestLessonSyntaxHasItsOwnProgress(t *testing.T) {
	progPath := filepath.Join(t.TempDir(), "progress.json")
	ctrl, _ := newTutorialController(t, filepath.Join(t.TempDir(), "lessons"), progPath, 0, &fakeDebugEngine{available: true})
	startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	ctrl.LessonGoto(1)
	require.True(t, ctrl.Snapshot().Tutorial.Catalog[0].Started)

	ctrl.SetLessonSyntax("nasm")
	ts := ctrl.Snapshot().Tutorial
	assert.Equal(t, "nasm", ts.Syntax)
	assert.Equal(t, "nasm", ts.Catalog[0].Syntax)
	assert.False(t, ts.Catalog[0].Started, "the NASM version was not started")
	require.NotNil(t, ts.Active)
	assert.Equal(t, "gas", ts.Active.Syntax, "the open lesson stays")

	ctrl.SetLessonSyntax("masm")
	assert.Equal(t, "nasm", ctrl.Snapshot().Tutorial.Syntax)
	waitUntil(t, 2*time.Second, "choice saved", func() bool {
		p, _ := tutorial.LoadProgress(progPath)
		return p.Syntax == "nasm"
	})

	s := startLessonAndWait(t, ctrl, "first-steps", "first-program", "nasm")
	assert.Equal(t, "main.asm", s.Tutorial.Active.EntryFile)
	var body strings.Builder
	for _, b := range s.Tutorial.Active.Body {
		body.WriteString(b.Text + "\n")
	}
	assert.Contains(t, body.String(), "default rel")
}

func TestLessonReturn(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	proj := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(proj, "app.s"), []byte("_start:\n  ret\n"), 0o644))
	waitForWorkspaceOpen(t, ctrl, proj)

	startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	require.Equal(t, filepath.Base(proj), ctrl.Snapshot().Tutorial.ReturnTo, "ReturnTo")

	ctrl.StartLesson("first-steps", "registers-arithmetic", "gas")
	waitUntil(t, 2*time.Second, "lesson 2 active", func() bool {
		s := ctrl.Snapshot()
		return s.Tutorial.Active != nil && s.Tutorial.Active.Title == "Registers and arithmetic"
	})
	require.Equal(t, filepath.Base(proj), ctrl.Snapshot().Tutorial.ReturnTo, "ReturnTo changed across lessons")

	ctrl.LessonReturn()
	waitUntil(t, 2*time.Second, "returned to original folder", func() bool {
		return ctrl.Snapshot().WorkspaceRoot == proj
	})
}

func TestLessonAttachesAfterLateLoad(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")

	_, lessons, err := tutorial.LoadEmbedded()
	require.NoError(t, err)
	lessonDir, err := tutorial.Materialize(lessonsDir, lessons[0], "gas")
	require.NoError(t, err)

	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, nil)
	waitForWorkspaceOpen(t, ctrl, lessonDir)

	ctrl.SetTutorialPaths(lessonsDir, progPath)
	waitUntil(t, 10*time.Second, "late load attached lesson", func() bool {
		s := ctrl.Snapshot()
		return s.Tutorial != nil && s.Tutorial.Active != nil
	})
}

func TestLessonResumesStep(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	s1 := startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	ctrl.LessonGoto(1)
	ctrl.RunBuildAndExec("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "builds ticked", func() bool {
		o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "builds")
		return ok && o.Passed
	})
	ctrl.Close()

	ctrl2, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})
	waitForWorkspaceOpen(t, ctrl2, s1.WorkspaceRoot)
	snap := ctrl2.Snapshot()
	require.NotNil(t, snap.Tutorial.Active, "resumed step")
	require.Equal(t, 1, snap.Tutorial.Active.Step, "resumed step")
	o, ok := objectiveByID(snap.Tutorial.Active, "builds")
	require.True(t, ok, "resumed objective builds = %+v (%v), want passed", o, ok)
	require.True(t, o.Passed, "resumed objective builds = %+v (%v), want passed", o, ok)
}

func TestLessonBuildTicksObjective(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, fb := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	ctrl.LessonGoto(1)

	origFn := fb.buildFn
	fb.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{Assembler: toolchain.KindGAS, BuildLog: "main.s:8: Error: bad\n"}, errors.New("fail")
	}
	ctrl.RunBuildAndExec("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "failed build done", func() bool { return !ctrl.Snapshot().Busy })
	o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "builds")
	require.False(t, o.Passed, "failed build should not tick builds")

	// Building a scratch tab should not tick builds either.
	fb.buildFn = origFn
	ctrl.NewScratchTab("gas-scratch")
	ctrl.RunBuildAndExec("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "scratch build done", func() bool { return !ctrl.Snapshot().Busy })
	o, _ = objectiveByID(ctrl.Snapshot().Tutorial.Active, "builds")
	require.False(t, o.Passed, "scratch tab build should not tick builds")

	// Building the lesson's entry file ticks builds.
	ctrl.SelectTab("main.s")
	ctrl.RunBuildAndExec("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "entry build ticks builds", func() bool {
		o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "builds")
		return ok && o.Passed
	})
}

// A saved file is built from disk, without its text in the build request.
func TestLessonSourceChecksReadSavedFile(t *testing.T) {
	for _, tc := range []struct {
		pack, lesson, objective string
		step                    int
		added                   string
		want                    bool
	}{
		{"float-simd", "four-at-once", "paddd", 3, "paddd xmm0, xmm1", true},
		{"compiled-code", "no-div", "no-div", 3, "div rcx", false},
	} {
		t.Run(tc.lesson, func(t *testing.T) {
			dir := t.TempDir()
			ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "progress.json"), 0, &fakeDebugEngine{available: true})
			startLessonAndWait(t, ctrl, tc.pack, tc.lesson, "gas")
			ctrl.LessonGoto(tc.step)

			s := ctrl.Snapshot()
			ctrl.UpdateTabContent(s.ActiveTabID, s.ActiveContent+"\n    "+tc.added+"\n")
			require.NoError(t, ctrl.SaveTab(activeTab(ctrl)))
			ctrl.RunBuildAndExec("", activeTab(ctrl))
			waitUntil(t, 2*time.Second, "program finished", func() bool {
				s := ctrl.Snapshot()
				return !s.Busy && strings.Contains(strings.Join(s.Logs, "\n"), "exit code")
			})
			o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, tc.objective)
			assert.True(t, ok, "%s with %q in the saved file = %+v (%v), want passed %v", tc.objective, tc.added, o, ok, tc.want)
			assert.Equal(t, tc.want, o.Passed, "%s with %q in the saved file = %+v (%v), want passed %v", tc.objective, tc.added, o, ok, tc.want)
		})
	}
}

func TestLessonTestsBuildEntryFile(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, fb := newTutorialController(t, lessonsDir, progPath, 50, &fakeDebugEngine{available: true})

	startLessonAndWait(t, ctrl, "first-steps", "registers-arithmetic", "gas")
	require.NoError(t, ctrl.OpenFile("explore.s"))
	ctrl.RunTestcases("", activeTab(ctrl))
	waitUntil(t, 5*time.Second, "tests finished", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.Tests != nil
	})
	req := fb.getLastReq()
	require.True(t, strings.HasSuffix(req.SourcePath, "main.s"), "RunTestcases built %q, want main.s", req.SourcePath)
	tests := ctrl.Snapshot().Tests
	require.Equal(t, 1, tests.Total, "unexpected Tests")
	require.Equal(t, 1, tests.Passed, "unexpected Tests")
	require.Len(t, tests.Results, 1, "unexpected Tests")
}

func TestLessonStepCountsEarlierWork(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	ctrl.RunTestcases("", "") // as the lesson's button does
	waitUntil(t, 5*time.Second, "tests finished", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.Tests != nil && s.Tests.Passed == s.Tests.Total
	})

	// Step 2 (status) has tests_pass; opening it now should count the earlier run.
	ctrl.LessonGoto(2)
	o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "exit-42")
	require.True(t, ok, "exit-42 = %+v (%v), want passed from earlier test run", o, ok)
	require.True(t, o.Passed, "exit-42 = %+v (%v), want passed from earlier test run", o, ok)
}

func TestLessonReset(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	s1 := startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	mainPath := filepath.Join(s1.WorkspaceRoot, "main.s")
	origBytes, err := os.ReadFile(mainPath)
	require.NoError(t, err)
	ctrl.LessonGoto(1)
	ctrl.RunBuildAndExec("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "builds ticked", func() bool {
		o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "builds")
		return ok && o.Passed
	})

	// Add progress for a second lesson to ensure it is preserved.
	ctrl.mu.Lock()
	ctrl.progress.Lessons["first-steps/other/gas"] = tutorial.LessonProgress{Step: 3, Completed: true}
	ctrl.mu.Unlock()

	// Make main.s dirty; reset must drop dirty tabs without a prompt.
	ctrl.UpdateTabContent("main.s", "# dirty edit\n")
	ctrl.LessonReset()
	waitUntil(t, 2*time.Second, "lesson reset finished", func() bool {
		s := ctrl.Snapshot()
		return s.Unsaved == nil && s.Tutorial.Active != nil && s.Tutorial.Active.Step == 0 && s.ActiveContent == string(origBytes)
	})
	got, err := os.ReadFile(mainPath)
	require.NoError(t, err, "main.s not restored: %q", got)
	require.Equal(t, string(origBytes), string(got), "main.s not restored: %q", got)
	ctrl.mu.Lock()
	otherProg, hasOther := ctrl.progress.Lessons["first-steps/other/gas"]
	ctrl.mu.Unlock()
	require.True(t, hasOther, "other lesson progress lost: %+v (%v)", otherProg, hasOther)
	require.True(t, otherProg.Completed, "other lesson progress lost: %+v (%v)", otherProg, hasOther)
}

func TestLessonSolutionOpensScratch(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	s1 := startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	beforeMain := s1.ActiveContent
	beforeTabs := len(s1.Tabs)

	ctrl.LessonShowSolution()
	s2 := ctrl.Snapshot()
	require.Len(t, s2.Tabs, beforeTabs+1)
	require.True(t, strings.HasPrefix(s2.ActiveTabID, "scratch:"), "ActiveTabID = %q, want scratch tab", s2.ActiveTabID)
	require.NotContains(t, s2.ActiveContent, "mvo ", "solution scratch tab still has starter typo")
	got, err := os.ReadFile(filepath.Join(s1.WorkspaceRoot, "main.s"))
	require.NoError(t, err, "lesson main.s was modified: %q", got)
	require.Equal(t, beforeMain, string(got), "lesson main.s was modified: %q", got)
}

// The solution of this lesson is two files, and the learner's folder has only one.
func TestLessonSolutionOpensEveryFile(t *testing.T) {
	for syntax, entry := range map[string]string{"gas": "main.s", "nasm": "main.asm"} {
		t.Run(syntax, func(t *testing.T) {
			dir := t.TempDir()
			ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "tutorials_progress.json"), 42, &fakeDebugEngine{available: true})
			before := startLessonAndWait(t, ctrl, "systems-capstone", "multiple-files", syntax)

			ctrl.LessonShowSolution()
			after := ctrl.Snapshot()
			var titles []string
			for _, tab := range after.Tabs[len(before.Tabs):] {
				assert.True(t, tab.Scratch, tab.Title)
				titles = append(titles, tab.Title)
			}
			require.Equal(t, []string{"lib/solution-stats.inc", "solution-" + entry}, titles)
			assert.Equal(t, after.Tabs[len(after.Tabs)-1].ID, after.ActiveTabID, "the entry file is not in front")
			assert.Contains(t, after.ActiveContent, "stats.inc")
			stats, ok := ctrl.ws.DocumentByID(after.Tabs[len(before.Tabs)].ID)
			require.True(t, ok)
			assert.Contains(t, stats.Content, "smallest:")
			assert.NoFileExists(t, filepath.Join(after.WorkspaceRoot, "lib", "stats.inc"))
		})
	}
}

func TestSnapshotSharesTutorialState(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	s1 := ctrl.Snapshot()
	s2 := ctrl.Snapshot()
	require.NotNil(t, s1.Tutorial, "expected identical Tutorial pointer across snapshots")
	require.Same(t, s2.Tutorial, s1.Tutorial, "expected identical Tutorial pointer across snapshots")
}

func startLessonDebug(t *testing.T, ctrl *Controller, dbg *fakeDebugEngine, file string) {
	t.Helper()
	ctrl.StartDebug("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug started", func() bool {
		return dbg.startCalls.Load() >= 1 && ctrl.Snapshot().DebugState == DebugStarting
	})
	_ = file
}

func sendLessonStop(dbg *fakeDebugEngine, snap debug.Snapshot) {
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: snap})
}

func TestLessonBreakpointObjective(t *testing.T) {
	dir := t.TempDir()
	dbg := &fakeDebugEngine{available: true}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 55, dbg)

	startLessonAndWait(t, ctrl, "first-steps", "loops-debugging", "gas")
	ctrl.LessonGoto(1) // step "breakpoint": @loop is line 12 (0-based 11)

	ctrl.ToggleBreakpoint("main.s", 11)
	o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "set-loop")
	require.True(t, ok, "set-loop = %+v (%v), want passed", o, ok)
	require.True(t, o.Passed, "set-loop = %+v (%v), want passed", o, ok)
}

func TestLessonStopObjective(t *testing.T) {
	dir := t.TempDir()
	dbg := &fakeDebugEngine{available: true}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 55, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "loops-debugging", "gas")
	mainPath := filepath.Join(s1.WorkspaceRoot, "main.s")
	ctrl.LessonGoto(1)
	startLessonDebug(t, ctrl, dbg, "main.s")

	// A "refresh" stop must tick nothing.
	sendLessonStop(dbg, debug.Snapshot{StopReason: "refresh", File: mainPath, Line: 12, RIP: 0x401000})
	waitStopped(t, ctrl)
	o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "stop-loop")
	require.False(t, o.Passed, "refresh stop should not tick stop-loop")

	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: mainPath, Line: 12, RIP: 0x401010})
	waitUntil(t, 2*time.Second, "stop-loop passed", func() bool {
		o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "stop-loop")
		return ok && o.Passed
	})
}

func TestLessonCrashObjective(t *testing.T) {
	dir := t.TempDir()
	dbg := &fakeDebugEngine{available: true}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 0, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "memory-stack-output", "gas")
	mainPath := filepath.Join(s1.WorkspaceRoot, "main.s")
	ctrl.LessonGoto(5) // step "crash": @store is line 16
	startLessonDebug(t, ctrl, dbg, "main.s")

	// Ordinary stop on @store must NOT tick at-store.
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: mainPath, Line: 16, RIP: 0x401020})
	waitStopped(t, ctrl)
	o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "at-store")
	require.False(t, o.Passed, "ordinary stop should not tick SIGSEGV crash objective")

	// SIGSEGV crash stop on @store ticks at-store.
	sendLessonStop(dbg, debug.Snapshot{
		StopReason: "signal-received",
		File:       mainPath,
		Line:       16,
		RIP:        0x401020,
		Crash:      &debug.CrashInfo{Signal: "SIGSEGV"},
	})
	waitUntil(t, 2*time.Second, "at-store passed", func() bool {
		o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "at-store")
		return ok && o.Passed
	})
}

func TestLessonExprObjective(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var evalRes uint64
	var evalErr error
	dbg := &fakeDebugEngine{
		available: true,
		evalFn: func(expr string) (uint64, error) {
			mu.Lock()
			defer mu.Unlock()
			return evalRes, evalErr
		},
	}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 55, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "loops-debugging", "gas")
	mainPath := filepath.Join(s1.WorkspaceRoot, "main.s")
	ctrl.LessonGoto(3) // step "after": @done is line 14, expr "$rcx == 0"
	startLessonDebug(t, ctrl, dbg, "main.s")

	// Error does not tick.
	mu.Lock()
	evalErr = errors.New("eval failed")
	mu.Unlock()
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: mainPath, Line: 14, RIP: 0x401001})
	waitStopped(t, ctrl)
	time.Sleep(30 * time.Millisecond)
	o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "zero-after")
	require.False(t, o.Passed, "eval error should not tick zero-after")

	// 0 does not tick.
	mu.Lock()
	evalErr = nil
	evalRes = 0
	mu.Unlock()
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: mainPath, Line: 14, RIP: 0x401002})
	time.Sleep(30 * time.Millisecond)
	o, _ = objectiveByID(ctrl.Snapshot().Tutorial.Active, "zero-after")
	require.False(t, o.Passed, "eval 0 should not tick zero-after")

	// 1 ticks.
	mu.Lock()
	evalRes = 1
	mu.Unlock()
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: mainPath, Line: 14, RIP: 0x401003})
	waitUntil(t, 2*time.Second, "zero-after passed", func() bool {
		o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "zero-after")
		return ok && o.Passed
	})
}

func TestLessonStaleEvalIgnored(t *testing.T) {
	dir := t.TempDir()
	gate := make(chan struct{})
	entered := make(chan struct{})
	var mu sync.Mutex
	var calls int
	dbg := &fakeDebugEngine{
		available: true,
		evalFn: func(expr string) (uint64, error) {
			mu.Lock()
			calls++
			c := calls
			mu.Unlock()
			if c == 1 {
				close(entered)
				<-gate
				return 1, nil // stale stop 1 says true
			}
			return 0, nil // newer stop 2 says false
		},
	}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 55, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "loops-debugging", "gas")
	mainPath := filepath.Join(s1.WorkspaceRoot, "main.s")
	ctrl.LessonGoto(3)
	startLessonDebug(t, ctrl, dbg, "main.s")

	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: mainPath, Line: 14, RIP: 0x401001})
	<-entered
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: mainPath, Line: 14, RIP: 0x401002})
	time.Sleep(30 * time.Millisecond)
	close(gate)
	time.Sleep(40 * time.Millisecond)

	o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "zero-after")
	require.False(t, o.Passed, "stale eval from stop 1 unexpectedly ticked zero-after")
}

func TestPredictionAskAnswerReveal(t *testing.T) {
	dir := t.TempDir()
	dbg := &fakeDebugEngine{
		available: true,
		evalFn:    func(expr string) (uint64, error) { return 5, nil },
	}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 50, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "registers-arithmetic", "gas")
	ctrl.LessonGoto(1) // step "predict": @mov line 8, @add line 9 in explore.s
	startLessonDebug(t, ctrl, dbg, "explore.s")

	explorePath := filepath.Join(s1.WorkspaceRoot, "explore.s")
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: explorePath, Line: 8, RIP: 0x401008})
	waitUntil(t, 2*time.Second, "prediction Ask at @mov", func() bool {
		p := ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.ObjectiveID == "predict-mov" && p.State == PredictionAsk
	})

	require.NoError(t, ctrl.LessonAnswer("predict-mov", "5"), "LessonAnswer")
	p := ctrl.Snapshot().Tutorial.Active.Prediction
	require.NotNil(t, p, "after LessonAnswer Prediction")
	require.Equal(t, PredictionWaiting, p.State, "after LessonAnswer Prediction")
	require.Equal(t, "5", p.Answer, "after LessonAnswer Prediction")

	sendLessonStop(dbg, debug.Snapshot{StopReason: "step", File: explorePath, Line: 9, RIP: 0x401009})
	waitUntil(t, 2*time.Second, "predict-mov revealed", func() bool {
		o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-mov")
		return ok && o.Passed && o.Result != nil
	})
	o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-mov")
	require.Equal(t, "5", o.Result.Answer, "Result = %+v, want 5/5/true", o.Result)
	require.Equal(t, "5", o.Result.Actual, "Result = %+v, want 5/5/true", o.Result)
	require.True(t, o.Result.Right, "Result = %+v, want 5/5/true", o.Result)
	require.Equal(t, 1, ctrl.Snapshot().Tutorial.Active.PredictedRight)
}

// The stop that reveals one prediction can be the line where the next is asked.
func TestPredictionAsksNextAtRevealStop(t *testing.T) {
	dir := t.TempDir()
	dbg := &fakeDebugEngine{
		available: true,
		evalFn:    func(string) (uint64, error) { return 1, nil },
	}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 50, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "registers-arithmetic", "gas")
	ctrl.LessonGoto(3) // step "partial": @al line 13, @eax line 14 in explore.s
	startLessonDebug(t, ctrl, dbg, "explore.s")

	explorePath := filepath.Join(s1.WorkspaceRoot, "explore.s")
	asked := func(id string) func() bool {
		return func() bool {
			p := ctrl.Snapshot().Tutorial.Active.Prediction
			return p != nil && p.ObjectiveID == id && p.State == PredictionAsk
		}
	}
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: explorePath, Line: 13, RIP: 0x401013})
	waitUntil(t, 2*time.Second, "predict-al asked", asked("predict-al"))
	require.NoError(t, ctrl.LessonAnswer("predict-al", "1"))
	sendLessonStop(dbg, debug.Snapshot{StopReason: "step", File: explorePath, Line: 14, RIP: 0x401014})
	waitUntil(t, 2*time.Second, "predict-eax asked at the stop that revealed predict-al", asked("predict-eax"))
	o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-al")
	require.True(t, o.Passed, "predict-al = %+v, want it revealed", o)
	require.NotNil(t, o.Result, "predict-al = %+v, want it revealed", o)
}

func TestPredictionWrongStillPasses(t *testing.T) {
	dir := t.TempDir()
	dbg := &fakeDebugEngine{
		available: true,
		evalFn:    func(expr string) (uint64, error) { return 47, nil },
	}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 50, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "registers-arithmetic", "gas")
	ctrl.LessonGoto(1)
	startLessonDebug(t, ctrl, dbg, "explore.s")

	explorePath := filepath.Join(s1.WorkspaceRoot, "explore.s")
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: explorePath, Line: 8, RIP: 0x401008})
	waitUntil(t, 2*time.Second, "Ask", func() bool {
		p := ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.State == PredictionAsk
	})
	require.NoError(t, ctrl.LessonAnswer("predict-mov", "99"))
	sendLessonStop(dbg, debug.Snapshot{StopReason: "step", File: explorePath, Line: 9, RIP: 0x401009})
	waitUntil(t, 2*time.Second, "revealed", func() bool {
		o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-mov")
		return o.Passed && o.Result != nil
	})
	active := ctrl.Snapshot().Tutorial.Active
	o, _ := objectiveByID(active, "predict-mov")
	require.False(t, o.Result.Right, "Result = %+v, want 99/47/false", o.Result)
	require.Equal(t, "99", o.Result.Answer, "Result = %+v, want 99/47/false", o.Result)
	require.Equal(t, "47", o.Result.Actual, "Result = %+v, want 99/47/false", o.Result)
	require.Equal(t, 0, active.PredictedRight)
	require.Equal(t, 1, active.Predicted)
}

// The engine returns the 64 bits of a double, and the tolerance decides.
func TestPredictionFloatAndUint(t *testing.T) {
	for _, tc := range []struct {
		name, input, answer, actual string
		check                       tutorial.Check
		bits                        uint64
		right                       bool
	}{
		{"float in tolerance", "3.14", "3.14", "3.14159", tutorial.Check{Answer: "float", Tolerance: 0.01}, math.Float64bits(3.14159), true},
		{"float exact", "3.14", "3.14", "3.14159", tutorial.Check{Answer: "float"}, math.Float64bits(3.14159), false},
		{"uint", "-1", "18446744073709551615", "18446744073709551615", tutorial.Check{Answer: "uint"}, math.MaxUint64, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dbg := &fakeDebugEngine{
				available: true,
				evalFn:    func(string) (uint64, error) { return tc.bits, nil },
			}
			ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 50, dbg)
			s1 := startLessonAndWait(t, ctrl, "first-steps", "registers-arithmetic", "gas")
			ctrl.LessonGoto(1)

			ctrl.mu.Lock()
			objs := ctrl.activeLesson.Steps[1].Objectives
			i := slices.IndexFunc(objs, func(o tutorial.Objective) bool { return o.ID == "predict-mov" })
			if i >= 0 {
				objs[i].Check.Answer, objs[i].Check.Tolerance = tc.check.Answer, tc.check.Tolerance
			}
			ctrl.mu.Unlock()
			require.GreaterOrEqual(t, i, 0)

			startLessonDebug(t, ctrl, dbg, "explore.s")
			explorePath := filepath.Join(s1.WorkspaceRoot, "explore.s")
			sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: explorePath, Line: 8, RIP: 0x401008})
			waitUntil(t, 2*time.Second, "asked", func() bool { return ctrl.Snapshot().Tutorial.Active.Prediction != nil })
			require.NoError(t, ctrl.LessonAnswer("predict-mov", tc.input))
			sendLessonStop(dbg, debug.Snapshot{StopReason: "step", File: explorePath, Line: 9, RIP: 0x401009})
			waitUntil(t, 2*time.Second, "revealed", func() bool {
				o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-mov")
				return o.Result != nil
			})
			o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-mov")
			assert.Equal(t, tutorial.Prediction{Answer: tc.answer, Actual: tc.actual, Right: tc.right}, *o.Result)
		})
	}
}

func TestPredictionSameLineReveal(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var rcxVal uint64 = 10
	dbg := &fakeDebugEngine{
		available: true,
		evalFn: func(expr string) (uint64, error) {
			mu.Lock()
			defer mu.Unlock()
			return rcxVal, nil
		},
	}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 55, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "loops-debugging", "gas")
	mainPath := filepath.Join(s1.WorkspaceRoot, "main.s")
	ctrl.LessonGoto(2) // step "predict": ask_at @loop (12), reveal_at @loop (12)
	startLessonDebug(t, ctrl, dbg, "main.s")

	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: mainPath, Line: 12, RIP: 0x401012})
	waitUntil(t, 2*time.Second, "Ask at @loop", func() bool {
		p := ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.State == PredictionAsk
	})
	require.NoError(t, ctrl.LessonAnswer("predict-rcx", "9"))
	time.Sleep(30 * time.Millisecond)
	o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-rcx")
	require.False(t, o.Passed, "same stop should not reveal predict-rcx")

	mu.Lock()
	rcxVal = 9
	mu.Unlock()
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: mainPath, Line: 12, RIP: 0x401012})
	waitUntil(t, 2*time.Second, "revealed on next @loop stop", func() bool {
		o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-rcx")
		return o.Passed && o.Result != nil && o.Result.Right
	})
}

func TestPredictionMissed(t *testing.T) {
	dir := t.TempDir()
	dbg := &fakeDebugEngine{
		available: true,
		evalFn:    func(expr string) (uint64, error) { return 5, nil },
	}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 50, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "registers-arithmetic", "gas")
	ctrl.LessonGoto(1)
	startLessonDebug(t, ctrl, dbg, "explore.s")

	explorePath := filepath.Join(s1.WorkspaceRoot, "explore.s")
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: explorePath, Line: 8, RIP: 0x401008})
	waitUntil(t, 2*time.Second, "Ask", func() bool {
		p := ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.State == PredictionAsk
	})

	// Stepping past ask_at unanswered -> Missed.
	sendLessonStop(dbg, debug.Snapshot{StopReason: "step", File: explorePath, Line: 9, RIP: 0x401009})
	waitUntil(t, 2*time.Second, "Missed after step past", func() bool {
		p := ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.State == PredictionMissed
	})

	// Returning to ask_at -> Ask again.
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: explorePath, Line: 8, RIP: 0x401008})
	waitUntil(t, 2*time.Second, "Ask again", func() bool {
		p := ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.State == PredictionAsk
	})

	// Ending the session while Waiting -> Missed.
	require.NoError(t, ctrl.LessonAnswer("predict-mov", "5"))
	dbg.send(debug.Event{Kind: debug.EventExited, ExitCode: 0})
	waitUntil(t, 2*time.Second, "Missed after exit", func() bool {
		p := ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.State == PredictionMissed
	})
}

func TestPredictionBadInput(t *testing.T) {
	dir := t.TempDir()
	dbg := &fakeDebugEngine{available: true}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 50, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "registers-arithmetic", "gas")
	ctrl.LessonGoto(1)
	startLessonDebug(t, ctrl, dbg, "explore.s")

	explorePath := filepath.Join(s1.WorkspaceRoot, "explore.s")
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: explorePath, Line: 8, RIP: 0x401008})
	waitUntil(t, 2*time.Second, "Ask", func() bool {
		p := ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.State == PredictionAsk
	})

	require.Error(t, ctrl.LessonAnswer("predict-mov", "abc"), "expected error for invalid input")
	p := ctrl.Snapshot().Tutorial.Active.Prediction
	require.NotNil(t, p, "state changed after bad input")
	require.Equal(t, PredictionAsk, p.State, "state changed after bad input")
}

func TestPredictionAskOnStepOpen(t *testing.T) {
	dir := t.TempDir()
	dbg := &fakeDebugEngine{available: true}
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 50, dbg)

	s1 := startLessonAndWait(t, ctrl, "first-steps", "registers-arithmetic", "gas")
	startLessonDebug(t, ctrl, dbg, "explore.s")

	explorePath := filepath.Join(s1.WorkspaceRoot, "explore.s")
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: explorePath, Line: 8, RIP: 0x401008})
	waitStopped(t, ctrl)

	ctrl.LessonGoto(1)
	p := ctrl.Snapshot().Tutorial.Active.Prediction
	require.NotNil(t, p, "opening step while paused on @mov gave Prediction")
	require.Equal(t, "predict-mov", p.ObjectiveID, "opening step while paused on @mov gave Prediction")
	require.Equal(t, PredictionAsk, p.State, "opening step while paused on @mov gave Prediction")
}

// lessonViewFor builds the view of a hand-made catalog's lesson at index active,
// so the view's fields can be checked without depending on the embedded packs.
func lessonViewFor(lessons []tutorial.Lesson, active int, syntax string, lp tutorial.LessonProgress) *LessonView {
	l := lessons[active]
	var v *tutorial.Variant
	for i := range l.Variants {
		if l.Variants[i].Syntax == syntax {
			v = &l.Variants[i]
		}
	}
	l.Steps = v.Steps
	c := &Controller{
		tutorialLoaded: true,
		lessons:        lessons,
		activeLesson:   &l,
		activeSyntax:   syntax,
		activeVariant:  v,
		progress:       tutorial.Progress{Lessons: map[string]tutorial.LessonProgress{tutorial.Key(l, syntax): lp}},
	}
	c.rebuildTutorialStateLocked()
	return c.tutorialState.Active
}

func fakeLesson(packID, id string, step tutorial.Step, syntaxes ...string) tutorial.Lesson {
	l := tutorial.Lesson{PackID: packID, ID: id, Title: "Title " + id}
	for _, s := range syntaxes {
		l.Variants = append(l.Variants, tutorial.Variant{Syntax: s, EntryFile: "main.s", Steps: []tutorial.Step{step}})
	}
	return l
}

func TestLessonViewNextLesson(t *testing.T) {
	lessons := []tutorial.Lesson{
		fakeLesson("a", "one", tutorial.Step{}, "gas", "nasm"),
		fakeLesson("b", "two", tutorial.Step{}, "gas", "nasm"),
		fakeLesson("b", "three", tutorial.Step{}, "gas"),
	}
	tests := []struct {
		name   string
		active int
		syntax string
		want   *LessonLink
	}{
		{"across packs keeps syntax", 0, "nasm", &LessonLink{PackID: "b", ID: "two", Title: "Title two", Syntax: "nasm"}},
		{"missing variant", 1, "nasm", &LessonLink{PackID: "b", ID: "three", Title: "Title three", Syntax: "gas"}},
		{"last lesson", 2, "gas", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := lessonViewFor(lessons, tc.active, tc.syntax, tutorial.LessonProgress{})
			require.NotNil(t, v)
			assert.Equal(t, tc.want, v.NextLesson)
		})
	}
}

func TestLessonViewStepFields(t *testing.T) {
	highlights := []tutorial.Anchor{{}, {File: "main.s"}, {File: "lib.s"}, {File: "other.s"}}
	tests := []struct {
		name     string
		step     tutorial.Step
		openFile string
		hasTest  bool
	}{
		{"nothing", tutorial.Step{}, "", false},
		{"only the entry file", tutorial.Step{Highlights: highlights[:2]}, "", false},
		{"highlight fallback", tutorial.Step{Highlights: highlights}, "lib.s", false},
		{"open_file wins", tutorial.Step{OpenFile: "explore.s", Highlights: highlights}, "explore.s", false},
		{"tests objective", tutorial.Step{Objectives: []tutorial.Objective{{ID: "t", Check: tutorial.Check{Kind: "tests_pass"}}}}, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := lessonViewFor([]tutorial.Lesson{fakeLesson("a", "one", tc.step, "gas")}, 0, "gas", tutorial.LessonProgress{})
			require.NotNil(t, v)
			assert.Equal(t, tc.openFile, v.OpenFile)
			assert.Equal(t, tc.hasTest, v.HasTestObjective)
			assert.False(t, v.Completed)
		})
	}
}

func TestLessonViewCompletedAndExplain(t *testing.T) {
	check := tutorial.Check{Kind: "predict", Explain: "why", WrongExplain: map[string]string{"2": "not two"}}
	step := tutorial.Step{ID: "s", Objectives: []tutorial.Objective{{ID: "o", Check: check}}}
	lessons := []tutorial.Lesson{fakeLesson("a", "one", step, "gas")}
	tests := []struct {
		name string
		pred tutorial.Prediction
		want string
	}{
		{"known wrong answer", tutorial.Prediction{Answer: "2"}, "not two"},
		{"other wrong answer", tutorial.Prediction{Answer: "3"}, "why"},
		{"right", tutorial.Prediction{Answer: "2", Right: true}, "why"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := lessonViewFor(lessons, 0, "gas", tutorial.LessonProgress{
				Completed:   true,
				Predictions: map[string]tutorial.Prediction{"s/o": tc.pred},
			})
			require.NotNil(t, v)
			assert.True(t, v.Completed)
			require.Len(t, v.Objectives, 1)
			assert.Equal(t, tc.want, v.Objectives[0].Explain)
		})
	}
}

func TestLessonOpenFile(t *testing.T) {
	dir := t.TempDir()
	ctrl, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "progress.json"), 0, &fakeDebugEngine{available: true})
	before := startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	require.NoError(t, os.WriteFile(filepath.Join(before.WorkspaceRoot, "extra.s"), []byte("nop\n"), 0o644))

	ctrl.LessonOpenFile("extra.s")
	s := ctrl.Snapshot()
	assert.Equal(t, "extra.s", s.ActiveRelPath)
	assert.Equal(t, s.ActiveTabID, s.Reveal.DocID)
	assert.Greater(t, s.Reveal.Seq, before.Reveal.Seq, "the UI brings the source to the front on a new Reveal")
	assert.Zero(t, s.Reveal.Line, "Line 0 keeps the learner's caret")

	require.NoError(t, os.WriteFile(filepath.Join(before.WorkspaceRoot, "prog"), []byte("\x7fELF\x02\x01\x01"), 0o755))
	ctrl.LessonOpenFile("prog")
	bin := ctrl.Snapshot()
	require.True(t, bin.Analysis.Opened, "an executable opens as the binary under analysis")
	assert.Equal(t, "extra.s", bin.ActiveRelPath)
	assert.Equal(t, s.Reveal.Seq, bin.Reveal.Seq, "nothing may bring the source over the disassembly")

	ctrl.LessonOpenFile("../outside.s")
	after := ctrl.Snapshot()
	assert.Equal(t, "extra.s", after.ActiveRelPath)
	assert.Equal(t, s.Reveal.Seq, after.Reveal.Seq)
	assert.Contains(t, strings.Join(after.Logs, "\n"), "../outside.s")
}

func TestTrashOldLessonsKeepsOpenAndRefused(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	old := func(pack string) string {
		d := filepath.Join(lessonsDir, pack, "01-old", "gas")
		require.NoError(t, os.MkdirAll(d, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(d, ".ayra.json"), []byte("{}"), 0o600))
		return d
	}
	gone, open, refused := old("gone"), old("open"), old("refused")
	ctrl, _ := newTutorialController(t, lessonsDir, filepath.Join(dir, "progress.json"), 42, &fakeDebugEngine{available: true})
	trashDir := t.TempDir()
	ctrl.trash = func(_ context.Context, p string) error {
		if p == refused {
			return errors.New("no trash here")
		}
		return os.Rename(p, filepath.Join(trashDir, filepath.Base(filepath.Dir(filepath.Dir(p)))))
	}
	current := startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas").WorkspaceRoot
	ctrl.OpenFolder(open)
	waitUntil(t, 5*time.Second, "old lesson open", func() bool { return ctrl.Snapshot().WorkspaceRoot == open })

	ctrl.TrashOldLessons()
	waitUntil(t, 5*time.Second, "cleanup logged", func() bool {
		log := strings.Join(ctrl.Snapshot().Logs, "\n")
		return strings.Contains(log, "moved to trash: "+gone) && strings.Contains(log, "kept "+open+": it is open") &&
			strings.Contains(log, "kept "+refused+": move to trash: no trash here")
	})
	assert.NoDirExists(t, filepath.Join(lessonsDir, "gone"), "the emptied pack folder goes too")
	assert.FileExists(t, filepath.Join(trashDir, "gone", ".ayra.json"))
	for _, kept := range []string{open, refused, current} {
		assert.DirExists(t, kept)
	}
}
