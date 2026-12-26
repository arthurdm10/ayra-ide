package app

import (
	"cmp"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
)

// A learner has to be able to finish every lesson with either assembler, and to
// see the same values on the way, because both share the text that explains them.
func TestLessonsCompleteWithBothAssemblers(t *testing.T) {
	_, lessons, err := tutorial.LoadEmbedded()
	require.NoError(t, err)
	// Both are offered every time: the lesson's project file picks its own.
	backends := []toolchain.Backend{toolchain.GASBackend{}, toolchain.NASMBackend{}}
	for _, b := range backends {
		require.True(t, b.Available(), "%s is not installed", b.Kind())
	}
	for _, l := range lessons {
		t.Run(l.ID, func(t *testing.T) {
			t.Parallel()
			seen := map[string]map[string]string{}
			for _, v := range l.Variants {
				seen[v.Syntax] = playLesson(t, l, v, backends)
			}
			assert.Equal(t, seen["gas"], seen["nasm"], "values the learner is asked to predict")
		})
	}
}

// playLesson works through every step of l in the debugger, first on the
// starter files and then with the solution, and requires the lesson to end up
// completed. It returns the value revealed by each prediction.
func playLesson(t *testing.T, l tutorial.Lesson, v tutorial.Variant, backends []toolchain.Backend) map[string]string {
	t.Helper()
	engine := debug.NewGDBEngine()
	require.True(t, engine.Available(), "gdb is not installed")
	ctrl := newTestController(t, config.DefaultConfig(), backends, engine)
	dir := t.TempDir()
	ctrl.SetTutorialPaths(filepath.Join(dir, "lessons"), filepath.Join(dir, "progress.json"))
	waitUntil(t, 10*time.Second, "lessons loaded", func() bool { return ctrl.Snapshot().Tutorial != nil })
	ctrl.SetLessonSyntax(v.Syntax) // the catalog then reports on this version
	ctrl.StartLesson(l.PackID, l.ID, v.Syntax)
	waitUntil(t, 10*time.Second, "lesson open", func() bool { return ctrl.Snapshot().Tutorial.Active != nil })

	require.Equal(t, v.Syntax, string(ctrl.Snapshot().Assembler), "assembler of the open lesson")

	edit := func(file string, src []byte) string {
		require.NoError(t, ctrl.OpenFile(file))
		waitUntil(t, 10*time.Second, file+" open", func() bool { return ctrl.Snapshot().ActiveRelPath == file })
		id := ctrl.Snapshot().ActiveTabID
		ctrl.UpdateTabContent(id, string(src))
		return id
	}
	pending := func(s StateSnapshot, ids []string) int {
		n := 0
		for _, o := range s.Tutorial.Active.Objectives {
			if !o.Passed && slices.Contains(ids, o.ID) {
				n++
			}
		}
		return n
	}
	// debugUntil runs src with breakpoints at anchors, answering what is asked,
	// until the objectives in ids have passed or the program ends.
	debugUntil := func(file string, src []byte, anchors []tutorial.Anchor, ids []string) {
		id := edit(file, src)
		lines := map[int]bool{}
		for _, a := range anchors {
			line, ok := tutorial.Resolve(a, file, string(src), v.Syntax)
			require.True(t, ok, "%s: %+v", file, a)
			lines[line] = true
		}
		for line := range lines {
			ctrl.ToggleBreakpoint(id, line-1)
		}
		seq := ctrl.Snapshot().StopSeq
		left := pending(ctrl.Snapshot(), ids)
		ctrl.StartDebug(string(src))
		jump := false
		for range 10 {
			typed := time.Now()
			waitUntil(t, 20*time.Second, "stop in "+file, func() bool {
				s := ctrl.Snapshot()
				if s.DebugState == DebugRunning && time.Since(typed) > 300*time.Millisecond {
					_ = ctrl.SendConsoleInput("2 1 2\n") // it waits for numbers
					typed = time.Now()
				}
				return !s.Busy && (s.DebugState == DebugStopped && s.StopSeq > seq || s.DebugState == DebugIdle)
			})
			if ctrl.Snapshot().DebugState != DebugStopped {
				break
			}
			// The objectives of a stop are evaluated just after it. One that
			// changes nothing, such as an early round of a loop, takes the
			// whole second.
			answered := false
			waiting := left
			patience := time.Second
			if s := ctrl.Snapshot(); !jump && !lines[s.Debug.Line] && s.Debug.Crash == nil {
				patience = 0 // the first stop of a session, before any breakpoint
			}
			jump = false
			for end := time.Now().Add(patience); time.Now().Before(end) && !answered && left == waiting; time.Sleep(5 * time.Millisecond) {
				s := ctrl.Snapshot()
				left = pending(s, ids)
				if p := s.Tutorial.Active.Prediction; p != nil && p.State == PredictionAsk {
					answer := "0"
					if p.Branch {
						answer, jump = "taken", true
					}
					require.NoError(t, ctrl.LessonAnswer(p.ObjectiveID, answer))
					answered = true
				}
			}
			s := ctrl.Snapshot()
			if left == 0 || s.Debug.Crash != nil {
				break
			}
			seq = s.StopSeq
			if jump {
				ctrl.StepDebug("ni") // the jump itself reveals the answer
			} else {
				ctrl.StepDebug("continue")
			}
		}
		ctrl.StopDebug()
		waitUntil(t, 10*time.Second, "session end", func() bool {
			s := ctrl.Snapshot()
			return s.DebugState != DebugStopped && s.DebugState != DebugRunning && !s.Busy
		})
		for line := range lines {
			ctrl.ToggleBreakpoint(id, line-1)
		}
	}

	solved := maps.Clone(v.Files)
	maps.Copy(solved, v.Solution)
	actual := map[string]string{}
	for i, step := range v.Steps {
		ctrl.LessonGoto(i)
		type run struct {
			anchors []tutorial.Anchor
			ids     []string
		}
		starter, solution := map[string]run{}, map[string]run{}
		add := func(runs map[string]run, id string, anchors ...*tutorial.Anchor) {
			file := v.EntryFile
			for _, a := range anchors {
				if a != nil {
					file = cmp.Or(a.File, file)
				}
			}
			r := runs[file]
			r.ids = append(r.ids, id)
			for _, a := range anchors {
				if a != nil {
					r.anchors = append(r.anchors, *a)
				}
			}
			runs[file] = r
		}
		for _, o := range step.Objectives {
			switch c := o.Check; c.Kind {
			case "predict":
				add(starter, o.ID, c.AskAt, c.RevealAt)
			case "breakpoint_at":
				add(solution, o.ID, c.Anchor)
			case "stopped_at", "stopped_expr":
				runs := solution
				if c.Signal != "" {
					runs = starter
				}
				add(runs, o.ID, cmp.Or(c.Anchor, &tutorial.Anchor{Marker: "@exit"}))
			}
		}
		for file, r := range starter {
			debugUntil(file, v.Files[file], r.anchors, r.ids)
		}
		for file, r := range solution {
			debugUntil(file, solved[file], r.anchors, r.ids)
		}
		for _, o := range ctrl.Snapshot().Tutorial.Active.Objectives {
			if o.Result != nil {
				actual[step.ID+"/"+o.ID] = o.Result.Actual
			}
		}
	}

	edit(v.EntryFile, solved[v.EntryFile])
	ctrl.RunTestcases(string(solved[v.EntryFile]))
	waitUntil(t, 20*time.Second, "tests run", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.Tests != nil && s.Tests.Total > 0
	})
	for i, step := range v.Steps {
		ctrl.LessonGoto(i)
		for _, o := range ctrl.Snapshot().Tutorial.Active.Objectives {
			assert.True(t, o.Passed, "%s: %s/%s", v.Syntax, step.ID, o.ID)
		}
	}
	card := slices.IndexFunc(ctrl.Snapshot().Tutorial.Catalog, func(c LessonSummary) bool { return c.PackID == l.PackID && c.ID == l.ID })
	assert.True(t, ctrl.Snapshot().Tutorial.Catalog[card].Completed, "%s: not completed", v.Syntax)
	return actual
}
