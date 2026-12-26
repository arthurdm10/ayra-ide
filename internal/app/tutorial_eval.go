package app

import (
	"errors"
	"maps"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
)

// PredictionState tracks where a step's active prediction prompt stands.
type PredictionState uint8

const (
	// PredictionAsk means the learner is paused on ask_at and has not answered yet.
	PredictionAsk PredictionState = iota
	// PredictionWaiting means the learner answered and is awaiting the reveal stop.
	PredictionWaiting
	// PredictionMissed means execution passed ask_at unanswered or ended before reveal.
	PredictionMissed
)

// PredictionView describes the prediction prompt shown in the Learn panel.
type PredictionView struct {
	ObjectiveID string
	Prompt      string
	Branch      bool
	Float       bool // the answer is a decimal number, not an integer
	State       PredictionState
	Answer      string
}

type predictionRuntime struct {
	objectiveID string
	prompt      string
	branch      bool
	float       bool
	state       PredictionState
	answer      string
	answeredSeq uint64
}

func newPrediction(o tutorial.Objective) *predictionRuntime {
	return &predictionRuntime{
		objectiveID: o.ID,
		prompt:      o.Check.Prompt,
		branch:      o.Check.Answer == "branch",
		float:       o.Check.Answer == "float",
		state:       PredictionAsk,
	}
}

// LessonAnswer validates and records an unrevealed learner prediction for
// objectiveID in memory. The prediction is revealed and persisted on the next
// matching live debugger stop.
func (c *Controller) LessonAnswer(objectiveID, input string) error {
	c.mu.Lock()
	if c.closed || c.activeLesson == nil || c.activeVariant == nil {
		c.mu.Unlock()
		return errors.New("no active lesson")
	}
	l := c.activeLesson
	lp := c.progress.Lessons[tutorial.Key(*l, c.activeSyntax)]
	step := l.Steps[clampStep(lp.Step, len(l.Steps))]

	var obj *tutorial.Objective
	for i := range step.Objectives {
		if step.Objectives[i].ID == objectiveID && step.Objectives[i].Check.Kind == "predict" {
			obj = &step.Objectives[i]
			break
		}
	}
	if obj == nil {
		c.mu.Unlock()
		return errors.New("prediction objective not found on current step")
	}
	canonical, err := tutorial.ParseAnswer(obj.Check, input)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if c.pred == nil || c.pred.objectiveID != objectiveID || c.pred.state != PredictionAsk {
		c.mu.Unlock()
		return errors.New("prediction is not waiting for an answer")
	}
	c.pred.state = PredictionWaiting
	c.pred.answer = canonical
	c.pred.answeredSeq = c.stopSeq
	c.rebuildTutorialStateLocked()
	c.mu.Unlock()
	c.notify()
	return nil
}

func (c *Controller) evalLesson() {
	c.mu.Lock()
	if c.closed || c.activeLesson == nil {
		c.mu.Unlock()
		return
	}
	changed := c.evalLessonLocked(nil)
	if changed {
		c.rebuildTutorialStateLocked()
	}
	c.mu.Unlock()
	if changed {
		c.notify()
	}
}

func (c *Controller) onTutorialStopLocked(gen, stopSeq uint64) (debug.Engine, []string) {
	if c.closed || c.activeLesson == nil || c.activeVariant == nil || c.debugState != DebugStopped {
		return nil, nil
	}
	l := c.activeLesson
	lp := c.progress.Lessons[tutorial.Key(*l, c.activeSyntax)]
	step := l.Steps[clampStep(lp.Step, len(l.Steps))]
	stepPassed := stepPassedMap(step, lp.Passed)
	in := c.buildTutorialInputsLocked(nil)

	changed := false
	// Update prediction Ask / Missed state.
	if c.pred != nil && c.pred.state == PredictionWaiting {
		// Keep waiting; check reveal below or after expr eval.
	} else if askObj, ok := tutorial.Ask(step, in, stepPassed); ok {
		if c.pred == nil || c.pred.objectiveID != askObj.ID || c.pred.state != PredictionAsk {
			c.pred = newPrediction(askObj)
			changed = true
		}
	} else if c.pred != nil && c.pred.state == PredictionAsk {
		c.pred.state = PredictionMissed
		changed = true
	}

	if c.evalLessonLocked(nil) {
		changed = true
	}

	var waiting string
	if c.pred != nil && c.pred.state == PredictionWaiting && stopSeq > c.pred.answeredSeq {
		waiting = c.pred.objectiveID
	}
	exprs := tutorial.Exprs(step, in, stepPassed, waiting)
	if waiting != "" && len(exprs) == 0 && c.pred.branch {
		if c.tryRevealPredictionLocked(in) {
			changed = true
		}
	}
	if changed {
		c.rebuildTutorialStateLocked()
	}
	if len(exprs) == 0 || c.dbg == nil {
		return nil, nil
	}
	return c.dbg, exprs
}

func (c *Controller) onTutorialDebugEndedLocked() {
	if c.pred == nil {
		return
	}
	switch c.pred.state {
	case PredictionWaiting:
		c.pred.state = PredictionMissed
	case PredictionAsk:
		c.pred = nil
	}
	c.rebuildTutorialStateLocked()
}

func (c *Controller) evalTutorialExprs(gen, stopSeq uint64, dbg debug.Engine, exprs []string) {
	values := make(map[string]uint64, len(exprs))
	for _, expr := range exprs {
		if v, err := dbg.EvalAddress(expr); err == nil {
			values[expr] = v
		}
	}

	c.mu.Lock()
	if c.closed || c.debugGen != gen || c.stopSeq != stopSeq || c.activeLesson == nil || c.activeVariant == nil {
		c.mu.Unlock()
		return
	}
	changed := c.evalLessonLocked(values)
	if c.pred != nil && c.pred.state == PredictionWaiting && stopSeq > c.pred.answeredSeq {
		in := c.buildTutorialInputsLocked(values)
		if c.tryRevealPredictionLocked(in) {
			changed = true
		}
	}
	if changed {
		c.rebuildTutorialStateLocked()
	}
	c.mu.Unlock()
	if changed {
		c.notify()
	}
}

func (c *Controller) tryRevealPredictionLocked(in tutorial.Inputs) bool {
	if c.activeLesson == nil || c.pred == nil || c.pred.state != PredictionWaiting {
		return false
	}
	l := c.activeLesson
	key := tutorial.Key(*l, c.activeSyntax)
	lp := c.progress.Lessons[key]
	step := l.Steps[clampStep(lp.Step, len(l.Steps))]

	var obj *tutorial.Objective
	for i := range step.Objectives {
		if step.Objectives[i].ID == c.pred.objectiveID {
			obj = &step.Objectives[i]
			break
		}
	}
	if obj == nil {
		return false
	}
	actual, ok := tutorial.Reveal(*obj, in)
	if !ok {
		return false
	}
	fullID := step.ID + "/" + obj.ID
	if lp.Predictions == nil {
		lp.Predictions = make(map[string]tutorial.Prediction)
	}
	lp.Predictions[fullID] = tutorial.Prediction{
		Answer: c.pred.answer,
		Actual: actual,
		Right:  tutorial.AnswerRight(obj.Check, c.pred.answer, actual),
	}
	allPassed := make(map[string]bool, len(lp.Passed)+1)
	for _, id := range lp.Passed {
		allPassed[id] = true
	}
	if !allPassed[fullID] {
		lp.Passed = append(lp.Passed, fullID)
		allPassed[fullID] = true
	}
	if !lp.Completed && lessonAllRequiredPassed(*l, allPassed) {
		lp.Completed = true
	}
	c.progress.Lessons[key] = lp
	c.pred = nil
	// This stop may also be where the step's next prediction is asked, and the
	// learner steps past it before another stop could ask.
	if next, ok := tutorial.Ask(step, in, stepPassedMap(step, lp.Passed)); ok {
		c.pred = newPrediction(next)
	}
	c.queueSaveProgressLocked()
	return true
}

func (c *Controller) evalLessonLocked(values map[string]uint64) bool {
	if c.activeLesson == nil || c.activeVariant == nil {
		return false
	}
	l := c.activeLesson
	key := tutorial.Key(*l, c.activeSyntax)
	lp := c.progress.Lessons[key]
	step := l.Steps[clampStep(lp.Step, len(l.Steps))]

	stepPassed := stepPassedMap(step, lp.Passed)
	allPassed := make(map[string]bool, len(lp.Passed))
	for _, id := range lp.Passed {
		allPassed[id] = true
	}

	in := c.buildTutorialInputsLocked(values)
	newly := tutorial.Evaluate(step, in, stepPassed)
	if len(newly) == 0 {
		return false
	}
	prefix := step.ID + "/"
	for _, oid := range newly {
		full := prefix + oid
		if !allPassed[full] {
			lp.Passed = append(lp.Passed, full)
			allPassed[full] = true
		}
	}
	if !lp.Completed && lessonAllRequiredPassed(*l, allPassed) {
		lp.Completed = true
	}
	c.progress.Lessons[key] = lp
	c.queueSaveProgressLocked()
	return true
}

func (c *Controller) buildTutorialInputsLocked(values map[string]uint64) tutorial.Inputs {
	in := tutorial.Inputs{Assembler: string(c.currentAssemblerLocked())}
	if c.activeVariant != nil {
		in.EntryFile = c.activeVariant.EntryFile
	}
	in.Built = c.tutBuilt
	in.BuildOK = c.tutBuildOK
	in.BuiltSource = c.tutBuiltSource
	if c.tests != nil {
		in.TestsPassed = c.tests.Passed
		in.TestsTotal = c.tests.Total
	}
	if len(c.breakpoints) > 0 {
		in.Breakpoints = make(map[string][]int, len(c.breakpoints))
		for docID, lines := range c.breakpoints {
			if len(lines) > 0 {
				in.Breakpoints[docID] = slices.Sorted(maps.Keys(lines))
			}
		}
	}
	text := make(map[string]string, len(c.diskAsmFiles))
	maps.Copy(text, c.diskAsmFiles)
	for _, tab := range c.ws.Tabs() {
		if !tab.Scratch {
			text[tab.ID] = tab.Content
		}
	}
	in.Text = text

	// Live debug state only — never read c.historyCursor.
	if c.debugState == DebugStopped {
		in.Stopped = true
		in.StopDoc = c.stopDocID
		in.StopLine = c.activeLine
		if c.debugSnap.Crash != nil {
			in.Signal = c.debugSnap.Crash.Signal
		} else {
			in.Signal = c.debugSnap.Signal
		}
		if c.debugSnap.Branch != nil {
			in.Branch = new(c.debugSnap.Branch.Taken)
		}
		in.Values = values
	}
	return in
}

func stepPassedMap(step tutorial.Step, passed []string) map[string]bool {
	out := make(map[string]bool, len(passed))
	prefix := step.ID + "/"
	for _, id := range passed {
		if len(id) > len(prefix) && id[:len(prefix)] == prefix {
			out[id[len(prefix):]] = true
		}
	}
	return out
}

func lessonAllRequiredPassed(l tutorial.Lesson, passed map[string]bool) bool {
	for _, step := range l.Steps {
		for _, o := range step.Objectives {
			if o.Optional {
				continue
			}
			if !passed[step.ID+"/"+o.ID] {
				return false
			}
		}
	}
	return true
}
