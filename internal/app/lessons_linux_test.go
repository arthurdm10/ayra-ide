package app

import (
	"cmp"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
		ctrl.StartDebug(string(src), activeTab(ctrl))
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
		endDebug(t, ctrl)
		for line := range lines {
			ctrl.ToggleBreakpoint(id, line-1)
		}
	}

	solved := maps.Clone(v.Files)
	maps.Copy(solved, v.Solution)
	actual := map[string]string{}
	follow := lessonRecipes[l.ID]
	if follow != nil {
		follow(&learner{t: t, ctrl: ctrl, v: v, edit: edit})
	}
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
		toDebug := step.Objectives
		if follow != nil {
			toDebug = nil // done already; the checks below still apply
		}
		for _, o := range toDebug {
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

	// The assembler reads included files from disk, so they have to be saved.
	for name, data := range v.Solution {
		if name == v.EntryFile {
			continue
		}
		full := filepath.Join(tutorial.Dir(filepath.Join(dir, "lessons"), l, v.Syntax), filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, data, 0o644))
	}
	edit(v.EntryFile, solved[v.EntryFile])
	ctrl.RunTestcases(string(solved[v.EntryFile]), activeTab(ctrl))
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

// endDebug stops the debug session, if one is left, and waits until it is gone.
func endDebug(t *testing.T, ctrl *Controller) {
	t.Helper()
	ctrl.StopDebug()
	waitUntil(t, 10*time.Second, "session end", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState != DebugStopped && s.DebugState != DebugRunning && !s.Busy
	})
}

// lessonRecipes holds the lessons whose pages ask for more than plain
// breakpoints and Continue. A recipe does what those pages say, on the starter
// files, in place of the debugging playLesson does for every other lesson.
var lessonRecipes = map[string]func(*learner){
	"silent-overwrite": followSilentOverwrite,
	"late-failure":     followLateFailure,
	"trace-the-crash":  followTraceTheCrash,
}

func followSilentOverwrite(p *learner) {
	p.page("watch")
	p.open(p.v.EntryFile)
	p.start()
	p.ctrl.AddWatchpoint("total", 8, debug.WatchWrite)
	waitUntil(p.t, 10*time.Second, "watchpoint", func() bool { return len(p.ctrl.Snapshot().Watchpoints) == 1 })

	stop := p.press("continue", "111111112")
	ordinary := stop.Line
	normal := 0
	for ; stop.Line == ordinary && normal < 10; normal++ {
		stop = p.press("continue")
	}
	assert.Equal(p.t, 8, normal, "normal stops the page promises")
	assert.Equal(p.t, p.line("@sum"), stop.Line, "line of the odd stop")
	p.passed("odd-stop")
	endDebug(p.t, p.ctrl)
}

func followLateFailure(p *learner) {
	p.page("condition")
	p.open(p.v.EntryFile)
	tally, event := p.line("@tally")-1, p.line("@event")-1
	require.NoError(p.t, p.ctrl.SetBreakpointOptions(p.tab, tally, BreakpointOptions{Condition: "$r13 > $r14"}))
	p.start()
	bad := p.reg(p.press("continue", "200"), "r12")
	p.passed("first-break")

	p.page("skip")
	p.ctrl.ToggleBreakpoint(p.tab, tally)
	require.NoError(p.t, p.ctrl.SetBreakpointOptions(p.tab, event, BreakpointOptions{IgnoreCount: int(bad)}))
	p.nextStop(func() { p.ctrl.RestartDebug(p.src, activeTab(p.ctrl)) })
	p.press("continue", "200")
	p.passed("event-start")
	endDebug(p.t, p.ctrl)
}

func followTraceTheCrash(p *learner) {
	p.page("backward")
	p.open("explore.s")
	add, turn := p.line("@add"), p.line("@turn")
	stop := p.start()
	p.record()
	for range 10 {
		if stop.Line == turn {
			break
		}
		stop = p.press("ni")
	}
	require.Equal(p.t, turn, stop.Line, "F10 reaches @turn")
	waitUntil(p.t, 10*time.Second, "question", func() bool {
		q := p.ctrl.Snapshot().Tutorial.Active.Prediction
		return q != nil && q.State == PredictionAsk
	})
	require.NoError(p.t, p.ctrl.LessonAnswer("back-at-add", "8"))
	for range 10 {
		if stop.Line == add {
			break
		}
		stop = p.stepBack()
	}
	p.passed("back-at-add")
	endDebug(p.t, p.ctrl)

	p.page("crash")
	p.open(p.v.EntryFile)
	p.start()
	p.record()
	stop = p.press("continue", "2 3", "2 12")
	require.NotNil(p.t, stop.Crash, "the second order crashes")
	p.passed("saw-crash")

	p.page("walk-back")
	crash := stop.Line
	assert.Equal(p.t, crash, p.stepBack().Line, "the first step back stays on the line")
	for range 20 {
		if stop = p.stepBack(); p.reg(stop, "rdx") != 0 {
			break
		}
	}
	line := strings.Split(p.src, "\n")[stop.Line-1]
	assert.Contains(p.t, line, "mul rcx", "the line that cleared rdx")
	endDebug(p.t, p.ctrl)
}

// learner drives the controller the way the UI does for someone following the
// pages of a lesson.
type learner struct {
	t    *testing.T
	ctrl *Controller
	v    tutorial.Variant
	edit func(file string, src []byte) (tabID string)

	file, src, tab string // the open file, set by open
}

func (p *learner) page(stepID string) {
	p.t.Helper()
	i := slices.IndexFunc(p.v.Steps, func(s tutorial.Step) bool { return s.ID == stepID })
	require.GreaterOrEqual(p.t, i, 0, "no step %s", stepID)
	p.ctrl.LessonGoto(i)
}

// open shows the starter version of file. Pages call it by its GAS name.
func (p *learner) open(file string) {
	p.t.Helper()
	if _, ok := p.v.Files[file]; !ok {
		file = strings.TrimSuffix(file, ".s") + ".asm"
	}
	src, ok := p.v.Files[file]
	require.True(p.t, ok, "no file %s", file)
	p.file, p.src, p.tab = file, string(src), p.edit(file, src)
}

func (p *learner) line(marker string) int {
	p.t.Helper()
	line, ok := tutorial.Resolve(tutorial.Anchor{Marker: marker}, p.file, p.src, p.v.Syntax)
	require.True(p.t, ok, "%s in %s", marker, p.file)
	return line
}

// nextStop does move, types input into the program and waits for the stop.
func (p *learner) nextStop(move func(), input ...string) debug.Snapshot {
	p.t.Helper()
	seq := p.ctrl.Snapshot().StopSeq
	move()
	for _, line := range input {
		require.NoError(p.t, p.ctrl.SendConsoleInput(line))
	}
	var s StateSnapshot
	waitUntil(p.t, 20*time.Second, "stop in "+p.file, func() bool {
		s = p.ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped && s.StopSeq > seq
	})
	return s.Debug
}

func (p *learner) start() debug.Snapshot {
	p.t.Helper()
	return p.nextStop(func() { p.ctrl.StartDebug(p.src, activeTab(p.ctrl)) })
}

func (p *learner) press(action string, input ...string) debug.Snapshot {
	p.t.Helper()
	return p.nextStop(func() { p.ctrl.StepDebug(action) }, input...)
}

func (p *learner) stepBack() debug.Snapshot {
	p.t.Helper()
	return p.nextStop(func() { p.ctrl.ReverseStepDebug("rsi") })
}

func (p *learner) record() {
	p.t.Helper()
	p.ctrl.ToggleRecording()
	waitUntil(p.t, 10*time.Second, "Rec ON", func() bool { return p.ctrl.Snapshot().Debug.Record.Mode == debug.RecordFull })
}

func (p *learner) reg(s debug.Snapshot, name string) uint64 {
	p.t.Helper()
	i := slices.IndexFunc(s.Registers, func(r debug.RegisterEntry) bool { return strings.EqualFold(r.Name, name) })
	require.GreaterOrEqual(p.t, i, 0, "no register %s", name)
	return s.Registers[i].Value
}

// passed waits for the open page to tick the objective, which happens just
// after the stop that earns it.
func (p *learner) passed(objectiveID string) {
	p.t.Helper()
	waitUntil(p.t, 10*time.Second, objectiveID, func() bool {
		return slices.ContainsFunc(p.ctrl.Snapshot().Tutorial.Active.Objectives, func(o ObjectiveView) bool {
			return o.ID == objectiveID && o.Passed
		})
	})
}
