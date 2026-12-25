package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/tutorial"
)

func newTutorialController(t *testing.T, lessonsDir, progressPath string, exitCode int, dbg *fakeDebugEngine) (*Controller, *fakeBackend) {
	t.Helper()
	binPath := filepath.Join(t.TempDir(), "prog")
	script := fmt.Sprintf("#!/bin/sh\nexit %d\n", exitCode)
	if err := os.WriteFile(binPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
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
	waitUntil(t, 2*time.Second, "tutorial pack loaded", func() bool {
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
	if snap.Tutorial.Active.Title != "Your first program" {
		t.Fatalf("Active.Title = %q, want %q", snap.Tutorial.Active.Title, "Your first program")
	}
	if !strings.HasPrefix(snap.WorkspaceRoot, lessonsDir) {
		t.Fatalf("WorkspaceRoot = %q, want under %q", snap.WorkspaceRoot, lessonsDir)
	}
	if snap.ActiveRelPath != "main.s" {
		t.Fatalf("ActiveRelPath = %q, want main.s", snap.ActiveRelPath)
	}
}

func TestStartLessonKeepsEdits(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	s1 := startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	mainPath := filepath.Join(s1.WorkspaceRoot, "main.s")
	if err := os.WriteFile(mainPath, []byte("# learner edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	other := t.TempDir()
	waitForWorkspaceOpen(t, ctrl, other)

	startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	got, err := os.ReadFile(mainPath)
	if err != nil || string(got) != "# learner edit\n" {
		t.Fatalf("main.s = %q (%v), want learner edit preserved", got, err)
	}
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
	if reloading {
		t.Fatal("StartLesson reloads the lesson that is already open")
	}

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
	if err := os.WriteFile(filepath.Join(proj, "app.s"), []byte("_start:\n  ret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForWorkspaceOpen(t, ctrl, proj)
	ctrl.UpdateTabContent("app.s", "_start:\n  nop\n")

	ctrl.StartLesson("first-steps", "first-program", "gas")
	waitUntil(t, 2*time.Second, "unsaved prompt shown", func() bool {
		return ctrl.Snapshot().Unsaved != nil
	})
	if ctrl.Snapshot().Tutorial.Active != nil {
		t.Fatal("Active should remain nil while held by unsaved prompt")
	}

	if _, err := ctrl.ResolveUnsaved(UnsavedDiscard); err != nil {
		t.Fatalf("ResolveUnsaved: %v", err)
	}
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
	if err := os.WriteFile(filepath.Join(other, "other.s"), []byte("_start:\n  ret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctrl.OpenFolder(other)
	ctrl.StartLesson("first-steps", "first-program", "gas")
	waitUntil(t, 2*time.Second, "lesson active", func() bool {
		s := ctrl.Snapshot()
		return s.Tutorial != nil && s.Tutorial.Active != nil
	})
	time.Sleep(50 * time.Millisecond)
	if snap := ctrl.Snapshot(); snap.Tutorial.Active == nil || snap.WorkspaceRoot == other {
		t.Fatalf("older OpenFolder replaced lesson: root=%q active=%v", snap.WorkspaceRoot, snap.Tutorial.Active)
	}
}

func TestLessonReturn(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "app.s"), []byte("_start:\n  ret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForWorkspaceOpen(t, ctrl, proj)

	startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	if got := ctrl.Snapshot().Tutorial.ReturnTo; got != filepath.Base(proj) {
		t.Fatalf("ReturnTo = %q, want %q", got, filepath.Base(proj))
	}

	ctrl.StartLesson("first-steps", "registers-arithmetic", "gas")
	waitUntil(t, 2*time.Second, "lesson 2 active", func() bool {
		s := ctrl.Snapshot()
		return s.Tutorial.Active != nil && s.Tutorial.Active.Title == "Registers and arithmetic"
	})
	if got := ctrl.Snapshot().Tutorial.ReturnTo; got != filepath.Base(proj) {
		t.Fatalf("ReturnTo changed across lessons: got %q, want %q", got, filepath.Base(proj))
	}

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
	if err != nil {
		t.Fatal(err)
	}
	lessonDir, err := tutorial.Materialize(lessonsDir, lessons[0], "gas")
	if err != nil {
		t.Fatal(err)
	}

	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, nil)
	waitForWorkspaceOpen(t, ctrl, lessonDir)

	ctrl.SetTutorialPaths(lessonsDir, progPath)
	waitUntil(t, 2*time.Second, "late load attached lesson", func() bool {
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
	ctrl.RunBuildAndExec("")
	waitUntil(t, 2*time.Second, "builds ticked", func() bool {
		o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "builds")
		return ok && o.Passed
	})
	ctrl.Close()

	ctrl2, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})
	waitForWorkspaceOpen(t, ctrl2, s1.WorkspaceRoot)
	snap := ctrl2.Snapshot()
	if snap.Tutorial.Active == nil || snap.Tutorial.Active.Step != 1 {
		t.Fatalf("resumed step = %+v, want step 1", snap.Tutorial.Active)
	}
	if o, ok := objectiveByID(snap.Tutorial.Active, "builds"); !ok || !o.Passed {
		t.Fatalf("resumed objective builds = %+v (%v), want passed", o, ok)
	}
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
	ctrl.RunBuildAndExec("")
	waitUntil(t, 2*time.Second, "failed build done", func() bool { return !ctrl.Snapshot().Busy })
	if o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "builds"); o.Passed {
		t.Fatal("failed build should not tick builds")
	}

	// Building a scratch tab should not tick builds either.
	fb.buildFn = origFn
	ctrl.NewScratchTab("gas-scratch")
	ctrl.RunBuildAndExec("")
	waitUntil(t, 2*time.Second, "scratch build done", func() bool { return !ctrl.Snapshot().Busy })
	if o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "builds"); o.Passed {
		t.Fatal("scratch tab build should not tick builds")
	}

	// Building the lesson's entry file ticks builds.
	ctrl.SelectTab("main.s")
	ctrl.RunBuildAndExec("")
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
			if err := ctrl.SaveActiveTab(); err != nil {
				t.Fatal(err)
			}
			ctrl.RunBuildAndExec("")
			waitUntil(t, 2*time.Second, "program finished", func() bool {
				s := ctrl.Snapshot()
				return !s.Busy && strings.Contains(strings.Join(s.Logs, "\n"), "exit code")
			})
			o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, tc.objective)
			if !ok || o.Passed != tc.want {
				t.Errorf("%s with %q in the saved file = %+v (%v), want passed %v", tc.objective, tc.added, o, ok, tc.want)
			}
		})
	}
}

func TestLessonTestsBuildEntryFile(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, fb := newTutorialController(t, lessonsDir, progPath, 50, &fakeDebugEngine{available: true})

	startLessonAndWait(t, ctrl, "first-steps", "registers-arithmetic", "gas")
	if err := ctrl.OpenFile("explore.s"); err != nil {
		t.Fatal(err)
	}
	ctrl.RunTestcases("")
	waitUntil(t, 5*time.Second, "tests finished", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.Tests != nil
	})
	req := fb.getLastReq()
	if !strings.HasSuffix(req.SourcePath, "main.s") {
		t.Fatalf("RunTestcases built %q, want main.s", req.SourcePath)
	}
	tests := ctrl.Snapshot().Tests
	if tests.Total != 1 || tests.Passed != 1 || len(tests.Results) != 1 {
		t.Fatalf("unexpected Tests: %+v", tests)
	}
}

func TestLessonStepCountsEarlierWork(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	ctrl.RunTestcases("")
	waitUntil(t, 5*time.Second, "tests finished", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.Tests != nil && s.Tests.Passed == s.Tests.Total
	})

	// Step 2 (status) has tests_pass; opening it now should count the earlier run.
	ctrl.LessonGoto(2)
	o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "exit-42")
	if !ok || !o.Passed {
		t.Fatalf("exit-42 = %+v (%v), want passed from earlier test run", o, ok)
	}
}

func TestLessonReset(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	s1 := startLessonAndWait(t, ctrl, "first-steps", "first-program", "gas")
	mainPath := filepath.Join(s1.WorkspaceRoot, "main.s")
	origBytes, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	ctrl.LessonGoto(1)
	ctrl.RunBuildAndExec("")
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
	if got, err := os.ReadFile(mainPath); err != nil || string(got) != string(origBytes) {
		t.Fatalf("main.s not restored: %q (%v)", got, err)
	}
	ctrl.mu.Lock()
	otherProg, hasOther := ctrl.progress.Lessons["first-steps/other/gas"]
	ctrl.mu.Unlock()
	if !hasOther || !otherProg.Completed {
		t.Fatalf("other lesson progress lost: %+v (%v)", otherProg, hasOther)
	}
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
	if len(s2.Tabs) != beforeTabs+1 {
		t.Fatalf("tabs = %d, want %d", len(s2.Tabs), beforeTabs+1)
	}
	if !strings.HasPrefix(s2.ActiveTabID, "scratch:") {
		t.Fatalf("ActiveTabID = %q, want scratch tab", s2.ActiveTabID)
	}
	if strings.Contains(s2.ActiveContent, "mvo ") {
		t.Fatalf("solution scratch tab still has starter typo: %s", s2.ActiveContent)
	}
	if got, err := os.ReadFile(filepath.Join(s1.WorkspaceRoot, "main.s")); err != nil || string(got) != beforeMain {
		t.Fatalf("lesson main.s was modified: %q (%v)", got, err)
	}
}

func TestSnapshotSharesTutorialState(t *testing.T) {
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ctrl, _ := newTutorialController(t, lessonsDir, progPath, 42, &fakeDebugEngine{available: true})

	s1 := ctrl.Snapshot()
	s2 := ctrl.Snapshot()
	if s1.Tutorial == nil || s1.Tutorial != s2.Tutorial {
		t.Fatalf("expected identical Tutorial pointer across snapshots: %p vs %p", s1.Tutorial, s2.Tutorial)
	}
}

func startLessonDebug(t *testing.T, ctrl *Controller, dbg *fakeDebugEngine, file string) {
	t.Helper()
	ctrl.StartDebug("")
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
	if !ok || !o.Passed {
		t.Fatalf("set-loop = %+v (%v), want passed", o, ok)
	}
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
	if o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "stop-loop"); o.Passed {
		t.Fatal("refresh stop should not tick stop-loop")
	}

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
	if o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "at-store"); o.Passed {
		t.Fatal("ordinary stop should not tick SIGSEGV crash objective")
	}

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
	if o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "zero-after"); o.Passed {
		t.Fatal("eval error should not tick zero-after")
	}

	// 0 does not tick.
	mu.Lock()
	evalErr = nil
	evalRes = 0
	mu.Unlock()
	sendLessonStop(dbg, debug.Snapshot{StopReason: "breakpoint-hit", File: mainPath, Line: 14, RIP: 0x401002})
	time.Sleep(30 * time.Millisecond)
	if o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "zero-after"); o.Passed {
		t.Fatal("eval 0 should not tick zero-after")
	}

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

	if o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "zero-after"); o.Passed {
		t.Fatal("stale eval from stop 1 unexpectedly ticked zero-after")
	}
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

	if err := ctrl.LessonAnswer("predict-mov", "5"); err != nil {
		t.Fatalf("LessonAnswer: %v", err)
	}
	if p := ctrl.Snapshot().Tutorial.Active.Prediction; p == nil || p.State != PredictionWaiting || p.Answer != "5" {
		t.Fatalf("after LessonAnswer Prediction = %+v, want Waiting with answer 5", p)
	}

	sendLessonStop(dbg, debug.Snapshot{StopReason: "step", File: explorePath, Line: 9, RIP: 0x401009})
	waitUntil(t, 2*time.Second, "predict-mov revealed", func() bool {
		o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-mov")
		return ok && o.Passed && o.Result != nil
	})
	o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-mov")
	if o.Result.Answer != "5" || o.Result.Actual != "5" || !o.Result.Right {
		t.Fatalf("Result = %+v, want 5/5/true", o.Result)
	}
	if ctrl.Snapshot().Tutorial.Active.PredictedRight != 1 {
		t.Fatalf("PredictedRight = %d, want 1", ctrl.Snapshot().Tutorial.Active.PredictedRight)
	}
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
	if err := ctrl.LessonAnswer("predict-al", "1"); err != nil {
		t.Fatal(err)
	}
	sendLessonStop(dbg, debug.Snapshot{StopReason: "step", File: explorePath, Line: 14, RIP: 0x401014})
	waitUntil(t, 2*time.Second, "predict-eax asked at the stop that revealed predict-al", asked("predict-eax"))
	if o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-al"); !o.Passed || o.Result == nil {
		t.Fatalf("predict-al = %+v, want it revealed", o)
	}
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
	if err := ctrl.LessonAnswer("predict-mov", "99"); err != nil {
		t.Fatal(err)
	}
	sendLessonStop(dbg, debug.Snapshot{StopReason: "step", File: explorePath, Line: 9, RIP: 0x401009})
	waitUntil(t, 2*time.Second, "revealed", func() bool {
		o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-mov")
		return o.Passed && o.Result != nil
	})
	active := ctrl.Snapshot().Tutorial.Active
	o, _ := objectiveByID(active, "predict-mov")
	if o.Result.Right || o.Result.Answer != "99" || o.Result.Actual != "47" {
		t.Fatalf("Result = %+v, want 99/47/false", o.Result)
	}
	if active.PredictedRight != 0 || active.Predicted != 1 {
		t.Fatalf("tally = %d/%d, want 0/1", active.PredictedRight, active.Predicted)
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
	if err := ctrl.LessonAnswer("predict-rcx", "9"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "predict-rcx"); o.Passed {
		t.Fatal("same stop should not reveal predict-rcx")
	}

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
	if err := ctrl.LessonAnswer("predict-mov", "5"); err != nil {
		t.Fatal(err)
	}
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

	if err := ctrl.LessonAnswer("predict-mov", "abc"); err == nil {
		t.Fatal("expected error for invalid input")
	}
	if p := ctrl.Snapshot().Tutorial.Active.Prediction; p == nil || p.State != PredictionAsk {
		t.Fatalf("state changed after bad input: %+v", p)
	}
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
	if p == nil || p.ObjectiveID != "predict-mov" || p.State != PredictionAsk {
		t.Fatalf("opening step while paused on @mov gave Prediction = %+v, want Ask", p)
	}
}
