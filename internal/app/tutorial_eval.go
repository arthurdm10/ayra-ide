package app

import (
	"maps"
	"slices"

	"asm-ide/internal/tutorial"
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
	State       PredictionState
	Answer      string
}

func (c *Controller) evalLessonLocked() bool {
	if c.activeLesson == nil || c.activeVariant == nil {
		return false
	}
	l := c.activeLesson
	key := tutorial.Key(*l, c.activeSyntax)
	lp := c.progress.Lessons[key]
	stepIdx := clampStep(lp.Step, len(l.Steps))
	step := l.Steps[stepIdx]

	stepPassed := make(map[string]bool, len(lp.Passed))
	allPassed := make(map[string]bool, len(lp.Passed))
	prefix := step.ID + "/"
	for _, id := range lp.Passed {
		allPassed[id] = true
		if len(id) > len(prefix) && id[:len(prefix)] == prefix {
			stepPassed[id[len(prefix):]] = true
		}
	}

	in := c.buildTutorialInputsLocked()
	newly := tutorial.Evaluate(step, in, stepPassed)
	if len(newly) == 0 {
		return false
	}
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

func (c *Controller) buildTutorialInputsLocked() tutorial.Inputs {
	var in tutorial.Inputs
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
	return in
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
