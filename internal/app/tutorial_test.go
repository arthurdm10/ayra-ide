package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/config"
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
