package app

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/tutorial"
)

// TestRun summarizes the most recent Run Testcases batch in the active workspace.
type TestRun struct {
	Passed  int
	Total   int
	Results []TestResult
}

// TestResult aliases one testcase verdict so UI packages stay decoupled from
// toolchain types.
type TestResult = struct {
	Name       string
	Pass       bool
	DurationMs int64
	Diff       string
	Err        string
}

// TutorialState is an immutable, shared view of the tutorial catalog and the
// currently open lesson. Snapshot() copies only the pointer, never its slices.
type TutorialState struct {
	LoadError bool
	Catalog   []LessonSummary
	Syntax    string // chosen version of the lessons, "gas" or "nasm"
	ReturnTo  string // folder name to offer, "" when none
	Active    *LessonView
}

// LessonSummary describes one lesson card in the Learn catalog.
type LessonSummary struct {
	PackID     string
	PackTitle  string
	ID         string
	Title      string
	Summary    string
	Difficulty string
	Syntax     string // the version this card starts and reports on
	Started    bool
	Completed  bool
}

// LessonView describes the active lesson and its currently open step.
type LessonView struct {
	PackID         string
	ID             string
	Title          string
	Syntax         string
	EntryFile      string
	Step           int
	Steps          int
	StepTitle      string
	Body           []tutorial.Block
	Objectives     []ObjectiveView
	Hints          []string // revealed so far
	HintTotal      int
	Ready          bool              // every required objective of this step has passed
	Highlights     []tutorial.Anchor // File always filled in
	FocusTarget    string
	Sources        []tutorial.Source // last step only
	Predicted      int
	PredictedRight int
	Prediction     *PredictionView // Task 9
	// Completed reports whether every step of the lesson has been passed.
	Completed bool
	// NextLesson is the next lesson in catalog order, nil after the last one.
	NextLesson *LessonLink
	// OpenFile is the file to offer the learner for this step: the step's
	// open_file, else its first highlighted file other than EntryFile, else "".
	OpenFile string
	// HasTestObjective reports whether the step has a tests_pass objective.
	HasTestObjective bool
}

// LessonLink identifies a lesson that StartLesson can open.
type LessonLink struct {
	PackID string
	ID     string
	Title  string
	Syntax string
}

// ObjectiveView is the rendered state of one step objective.
type ObjectiveView struct {
	ID       string
	Label    string
	Optional bool
	Passed   bool
	Result   *tutorial.Prediction
	Explain  string
	Unsigned bool // Result holds a "uint" answer, shown without a sign
}

// SetTutorialPaths configures the lesson workspace root and progress file path,
// then loads the embedded pack and saved progress asynchronously.
func (c *Controller) SetTutorialPaths(lessonsDir, progressPath string) {
	lessonsDir = strings.TrimSpace(lessonsDir)
	progressPath = strings.TrimSpace(progressPath)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.lessonsDir = lessonsDir
	c.progressPath = progressPath
	c.wg.Go(func() {
		_, lessons, loadErr := tutorial.LoadEmbedded()
		prog, warn := tutorial.LoadProgress(progressPath)

		var logs []string
		if loadErr != nil {
			logs = append(logs, fmt.Sprintf("[tutorial] failed to load embedded lessons: %v", loadErr))
		}
		if warn != "" {
			logs = append(logs, "[tutorial] "+warn)
		}

		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		if loadErr != nil {
			c.tutorialLoadErr = true
			c.tutorialState = &TutorialState{LoadError: true}
			c.mu.Unlock()
			if len(logs) > 0 {
				c.AppendLog(logs...)
			} else {
				c.notify()
			}
			return
		}
		c.lessons = lessons
		c.progress = prog
		c.tutorialLoaded = true
		c.tutorialLoadErr = false
		c.attachLessonLocked()
		c.mu.Unlock()

		if len(logs) > 0 {
			c.AppendLog(logs...)
		} else {
			c.notify()
		}
	})
	c.mu.Unlock()
}

// StartLesson materializes the requested lesson folder if needed and opens it
// as the active workspace through the standard folder-open flow. A lesson that is
// already open is left alone: reloading it would end the debug session and drop
// its breakpoints.
func (c *Controller) StartLesson(packID, lessonID, syntax string) {
	c.mu.Lock()
	if c.closed || !c.tutorialLoaded || c.lessonsDir == "" {
		c.mu.Unlock()
		return
	}
	var lesson tutorial.Lesson
	found := false
	for _, l := range c.lessons {
		if l.PackID == packID && l.ID == lessonID {
			lesson = l
			found = true
			break
		}
	}
	if !found || !hasVariant(lesson, syntax) {
		c.mu.Unlock()
		c.AppendLog(fmt.Sprintf("[tutorial] lesson %s/%s (%s) not found", packID, lessonID, syntax))
		return
	}
	if a := c.activeLesson; a != nil && a.PackID == packID && a.ID == lessonID && c.activeSyntax == syntax {
		c.mu.Unlock()
		c.notify()
		return
	}
	c.wsGen++
	gen := c.wsGen
	lessonsDir := c.lessonsDir
	curAsm := c.currentAssemblerLocked()
	asmList := slices.Clone(c.assemblerList)

	c.wg.Go(func() {
		dir, err := tutorial.Materialize(lessonsDir, lesson, syntax)
		if err != nil {
			c.AppendLog(fmt.Sprintf("[tutorial] failed to materialize lesson: %v", err))
			return
		}
		if c.isWSGenStale(gen) {
			return
		}
		c.loadFolderAsync(gen, pendingAction{kind: pendingOpenFolder, arg: dir}, curAsm, asmList, false)
	})
	c.mu.Unlock()
}

// SetLessonSyntax chooses which version of the lessons the catalog starts and
// shows the progress of, and remembers it. An open lesson stays as it is.
func (c *Controller) SetLessonSyntax(syntax string) {
	c.mu.Lock()
	if c.closed || !c.tutorialLoaded || syntax != "gas" && syntax != "nasm" || syntax == c.lessonSyntaxLocked() {
		c.mu.Unlock()
		return
	}
	c.progress.Syntax = syntax
	c.queueSaveProgressLocked()
	c.rebuildTutorialStateLocked()
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) lessonSyntaxLocked() string {
	return cmp.Or(c.progress.Syntax, "gas")
}

// LessonGoto moves the active lesson to step (clamped to valid bounds),
// evaluates objectives against already-known inputs, and saves progress.
func (c *Controller) LessonGoto(step int) {
	c.mu.Lock()
	if c.closed || c.activeLesson == nil {
		c.mu.Unlock()
		return
	}
	maxStep := len(c.activeLesson.Steps) - 1
	step = min(max(step, 0), maxStep)
	key := tutorial.Key(*c.activeLesson, c.activeSyntax)
	lp := c.progress.Lessons[key]
	if lp.Step != step {
		lp.Step = step
		c.progress.Lessons[key] = lp
		c.queueSaveProgressLocked()
	}
	c.hintsRevealed = 0
	c.pred = nil
	if c.activeLesson != nil && c.activeVariant != nil {
		gen, seq := c.debugGen, c.stopSeq
		dbg, exprs := c.onTutorialStopLocked(gen, seq)
		if dbg != nil && len(exprs) > 0 {
			c.wg.Go(func() { c.evalTutorialExprs(gen, seq, dbg, exprs) })
		}
	}
	c.evalLessonLocked(nil)
	c.rebuildTutorialStateLocked()
	c.mu.Unlock()
	c.notify()
}

// LessonRevealHint reveals the next hidden hint on the active step.
func (c *Controller) LessonRevealHint() {
	c.mu.Lock()
	if c.closed || c.activeLesson == nil {
		c.mu.Unlock()
		return
	}
	lp := c.progress.Lessons[tutorial.Key(*c.activeLesson, c.activeSyntax)]
	step := c.activeLesson.Steps[clampStep(lp.Step, len(c.activeLesson.Steps))]
	if c.hintsRevealed < len(step.Hints) {
		c.hintsRevealed++
		c.rebuildTutorialStateLocked()
		c.mu.Unlock()
		c.notify()
		return
	}
	c.mu.Unlock()
}

// LessonOpenFile opens a file of the active lesson and shows it in the editor
// without moving the caret. An executable opens as the binary under analysis
// instead, leaving the main panel as it is. A path that cannot be opened in the
// workspace is logged.
func (c *Controller) LessonOpenFile(relPath string) {
	if err := c.OpenFile(relPath); err != nil {
		c.AppendLog(fmt.Sprintf("[tutorial] failed to open %s: %v", relPath, err))
		return
	}
	c.mu.Lock()
	if c.closed || c.ws.ActiveID() != relPath { // an executable gets no tab
		c.mu.Unlock()
		return
	}
	// A new Reveal brings the source to the front; Line 0 keeps the caret.
	c.reveal = Reveal{DocID: relPath, Seq: c.reveal.Seq + 1}
	c.mu.Unlock()
	c.notify()
}

// LessonShowSolution opens each solution file of the active lesson variant in a
// new scratch tab, the entry file in front, without modifying the learner's
// files. A variant without a solution for its entry file shows the starter one.
func (c *Controller) LessonShowSolution() {
	c.mu.Lock()
	if c.closed || c.activeLesson == nil || c.activeVariant == nil {
		c.mu.Unlock()
		return
	}
	entry := c.activeVariant.EntryFile
	solution := c.activeVariant.Solution
	for _, file := range slices.Sorted(maps.Keys(solution)) {
		if file != entry {
			// Save As suggests the title, so the folder stays in front.
			dir, name := path.Split(file)
			c.ws.NewScratch(dir+"solution-"+name, string(solution[file]))
		}
	}
	data, ok := solution[entry]
	if !ok {
		data = c.activeVariant.Files[entry]
	}
	c.ws.NewScratch("solution-"+entry, string(data))
	c.docVersion++
	c.mu.Unlock()
	c.notify()
}

// LessonReset restores the active lesson folder to its starter files, clears
// only that lesson's progress, and reopens the folder without prompting about
// unsaved edits.
func (c *Controller) LessonReset() {
	c.mu.Lock()
	if c.closed || c.activeLesson == nil || c.lessonsDir == "" {
		c.mu.Unlock()
		return
	}
	lesson := *c.activeLesson
	syntax := c.activeSyntax
	lessonsDir := c.lessonsDir
	key := tutorial.Key(lesson, syntax)
	c.wsGen++
	gen := c.wsGen
	curAsm := c.currentAssemblerLocked()
	asmList := slices.Clone(c.assemblerList)

	c.wg.Go(func() {
		dir, err := tutorial.Reset(lessonsDir, lesson, syntax)
		if err != nil {
			c.AppendLog(fmt.Sprintf("[tutorial] failed to reset lesson: %v", err))
			return
		}
		if c.isWSGenStale(gen) {
			return
		}
		c.mu.Lock()
		delete(c.progress.Lessons, key)
		c.queueSaveProgressLocked()
		c.rebuildTutorialStateLocked()
		c.mu.Unlock()
		c.loadFolderAsync(gen, pendingAction{kind: pendingOpenFolder, arg: dir}, curAsm, asmList, true)
	})
	c.mu.Unlock()
}

// TrashOldLessons moves the folders of lessons that no longer exist to the trash,
// where the learner can get their work back, and names each in the log. It never
// deletes one: a folder the trash does not take stays, and so does the open one.
func (c *Controller) TrashOldLessons() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.tutorialLoaded || c.lessonsDir == "" {
		return
	}
	lessonsDir, lessons := c.lessonsDir, c.lessons
	c.wg.Go(func() {
		dirs, err := tutorial.Leftovers(lessonsDir, lessons)
		if err != nil {
			c.AppendLog(fmt.Sprintf("[tutorial] %v", err))
			return
		}
		if len(dirs) == 0 {
			c.AppendLog("[tutorial] no folders of old lessons")
			return
		}
		for _, dir := range dirs {
			c.AppendLog("[tutorial] " + c.trashOldLesson(dir))
		}
	})
}

// trashOldLesson moves dir to the trash, with the lesson and pack folders above
// it when that leaves them empty, and returns what happened.
func (c *Controller) trashOldLesson(dir string) string {
	c.mu.Lock()
	root := c.ws.Root()
	c.mu.Unlock()
	if isInside(dir, root) {
		return "kept " + dir + ": it is open"
	}
	ctx, cancel := context.WithTimeout(c.baseCtx, trashTimeout)
	defer cancel()
	if err := c.trash(ctx, dir); err != nil {
		return fmt.Sprintf("kept %s: move to trash: %v", dir, err)
	}
	lesson := filepath.Dir(dir)
	if os.Remove(lesson) == nil { // fails unless empty
		_ = os.Remove(filepath.Dir(lesson))
	}
	return "moved to trash: " + dir
}

// isInside reports whether path is dir or below it, also through symlinks.
func isInside(dir, path string) bool {
	if path == "" {
		return false
	}
	for _, p := range []*string{&dir, &path} {
		if resolved, err := filepath.EvalSymlinks(*p); err == nil {
			*p = resolved
		}
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// LessonReturn reopens the project folder that was open before the learner
// entered the lesson track.
func (c *Controller) LessonReturn() {
	c.mu.Lock()
	ret := c.progress.ReturnTo
	c.mu.Unlock()
	if ret == "" {
		return
	}
	c.OpenFolder(ret)
}

func (c *Controller) attachLessonLocked() {
	if !c.tutorialLoaded {
		return
	}
	if l, syn, ok := tutorial.Match(c.lessonsDir, c.ws.Root(), c.lessons); ok {
		lessonCopy := l
		c.activeLesson = &lessonCopy
		c.activeSyntax = syn
		for i := range c.activeLesson.Variants {
			if v := &c.activeLesson.Variants[i]; v.Syntax == syn {
				c.activeVariant = v
				c.activeLesson.Steps, c.activeLesson.Sources = v.Steps, v.Sources
				break
			}
		}
	} else {
		c.activeLesson = nil
		c.activeSyntax = ""
		c.activeVariant = nil
	}
	c.tutBuilt = false
	c.tutBuildOK = false
	c.tutBuiltSource = ""
	c.hintsRevealed = 0
	c.pred = nil
	c.evalLessonLocked(nil)
	c.rebuildTutorialStateLocked()
}

func (c *Controller) recordReturnToLocked(oldRoot, newRoot string) {
	if !c.tutorialLoaded || oldRoot == "" {
		return
	}
	if _, _, oldIsLesson := tutorial.Match(c.lessonsDir, oldRoot, c.lessons); oldIsLesson {
		return
	}
	if _, _, newIsLesson := tutorial.Match(c.lessonsDir, newRoot, c.lessons); !newIsLesson {
		return
	}
	if c.progress.ReturnTo != oldRoot {
		c.progress.ReturnTo = oldRoot
		c.queueSaveProgressLocked()
	}
}

func (c *Controller) rebuildTutorialStateLocked() {
	if c.tutorialLoadErr {
		c.tutorialState = &TutorialState{LoadError: true}
		return
	}
	if !c.tutorialLoaded {
		c.tutorialState = nil
		return
	}
	catalog := make([]LessonSummary, len(c.lessons))
	for i, l := range c.lessons {
		syntax := c.lessonSyntaxLocked()
		if !hasVariant(l, syntax) {
			syntax = l.Variants[0].Syntax
		}
		lp := c.progress.Lessons[tutorial.Key(l, syntax)]
		completed := lp.Completed
		started := completed || lp.Step > 0 || len(lp.Passed) > 0 || len(lp.Predictions) > 0
		if a := c.activeLesson; a != nil && a.PackID == l.PackID && a.ID == l.ID && c.activeSyntax == syntax {
			started = true
		}
		catalog[i] = LessonSummary{
			PackID:     l.PackID,
			PackTitle:  l.PackTitle,
			ID:         l.ID,
			Title:      l.Title,
			Summary:    l.Summary,
			Difficulty: l.Difficulty,
			Syntax:     syntax,
			Started:    started,
			Completed:  completed,
		}
	}

	var retName string
	if c.progress.ReturnTo != "" {
		retName = filepath.Base(c.progress.ReturnTo)
	}

	state := &TutorialState{
		Catalog:  catalog,
		Syntax:   c.lessonSyntaxLocked(),
		ReturnTo: retName,
	}

	if c.activeLesson != nil && c.activeVariant != nil {
		l := c.activeLesson
		key := tutorial.Key(*l, c.activeSyntax)
		lp := c.progress.Lessons[key]
		passedSet := make(map[string]bool, len(lp.Passed))
		for _, id := range lp.Passed {
			passedSet[id] = true
		}
		stepIdx := clampStep(lp.Step, len(l.Steps))
		step := l.Steps[stepIdx]

		objs := make([]ObjectiveView, len(step.Objectives))
		ready := true
		for i, o := range step.Objectives {
			fullID := step.ID + "/" + o.ID
			passed := passedSet[fullID]
			if !o.Optional && !passed {
				ready = false
			}
			var resPtr *tutorial.Prediction
			var explain string
			if pr, ok := lp.Predictions[fullID]; ok {
				cp := pr
				resPtr = &cp
				explain = tutorial.ExplainPrediction(o.Check, pr.Answer, pr.Right)
			}
			objs[i] = ObjectiveView{
				ID:       o.ID,
				Label:    o.Label,
				Optional: o.Optional,
				Passed:   passed,
				Result:   resPtr,
				Explain:  explain,
				Unsigned: o.Check.Answer == "uint",
			}
		}

		hints := slices.Clone(step.Hints[:min(c.hintsRevealed, len(step.Hints))])
		openFile := step.OpenFile
		highlights := make([]tutorial.Anchor, len(step.Highlights))
		for i, a := range step.Highlights {
			a.File = cmp.Or(a.File, c.activeVariant.EntryFile)
			highlights[i] = a
			if openFile == "" && a.File != c.activeVariant.EntryFile {
				openFile = a.File
			}
		}
		var sources []tutorial.Source
		if stepIdx == len(l.Steps)-1 {
			sources = slices.Clone(l.Sources)
		}
		predicted := len(lp.Predictions)
		predictedRight := 0
		for _, pr := range lp.Predictions {
			if pr.Right {
				predictedRight++
			}
		}

		var predView *PredictionView
		if c.pred != nil {
			predView = &PredictionView{
				ObjectiveID: c.pred.objectiveID,
				Prompt:      c.pred.prompt,
				Branch:      c.pred.branch,
				Float:       c.pred.float,
				State:       c.pred.state,
				Answer:      c.pred.answer,
			}
		}

		state.Active = &LessonView{
			PackID:           l.PackID,
			ID:               l.ID,
			Title:            l.Title,
			Syntax:           c.activeSyntax,
			EntryFile:        c.activeVariant.EntryFile,
			Step:             stepIdx,
			Steps:            len(l.Steps),
			StepTitle:        step.Title,
			Body:             step.Body,
			Objectives:       objs,
			Hints:            hints,
			HintTotal:        len(step.Hints),
			Ready:            ready,
			Highlights:       highlights,
			FocusTarget:      step.FocusTarget,
			Sources:          sources,
			Predicted:        predicted,
			PredictedRight:   predictedRight,
			Prediction:       predView,
			Completed:        lp.Completed,
			NextLesson:       c.nextLessonLocked(l),
			OpenFile:         openFile,
			HasTestObjective: step.HasTestObjective(),
		}
	}
	c.tutorialState = state
}

// nextLessonLocked links the lesson after cur in catalog order, in the active
// syntax when it has that version.
func (c *Controller) nextLessonLocked(cur *tutorial.Lesson) *LessonLink {
	i := slices.IndexFunc(c.lessons, func(l tutorial.Lesson) bool { return l.PackID == cur.PackID && l.ID == cur.ID })
	if i < 0 || i+1 >= len(c.lessons) {
		return nil
	}
	next := c.lessons[i+1]
	syntax := c.activeSyntax
	if !hasVariant(next, syntax) {
		syntax = next.Variants[0].Syntax
	}
	return &LessonLink{PackID: next.PackID, ID: next.ID, Title: next.Title, Syntax: syntax}
}

func (c *Controller) queueSaveProgressLocked() {
	if c.progressPath == "" {
		return
	}
	c.progressVer++
	if !c.progressSaveQueued {
		c.progressSaveQueued = true
		c.wg.Go(c.saveLatestProgress)
	}
}

func (c *Controller) saveLatestProgress() {
	c.progressMu.Lock()
	defer c.progressMu.Unlock()

	for {
		c.mu.Lock()
		path := c.progressPath
		ver := c.progressVer
		prog := cloneProgress(c.progress)
		c.mu.Unlock()

		if path != "" {
			if err := tutorial.SaveProgress(path, prog); err != nil {
				c.AppendLog(fmt.Sprintf("[tutorial] failed to save progress: %v", err))
			}
		}

		c.mu.Lock()
		if c.progressVer == ver {
			c.progressSaveQueued = false
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
	}
}

func cloneProgress(p tutorial.Progress) tutorial.Progress {
	out := tutorial.Progress{
		Version:  p.Version,
		ReturnTo: p.ReturnTo,
		Syntax:   p.Syntax,
		Lessons:  make(map[string]tutorial.LessonProgress, len(p.Lessons)),
	}
	for k, lp := range p.Lessons {
		cp := tutorial.LessonProgress{
			Step:      lp.Step,
			Passed:    slices.Clone(lp.Passed),
			Completed: lp.Completed,
		}
		if len(lp.Predictions) > 0 {
			cp.Predictions = make(map[string]tutorial.Prediction, len(lp.Predictions))
			for pk, pv := range lp.Predictions {
				cp.Predictions[pk] = pv
			}
		}
		out.Lessons[k] = cp
	}
	return out
}

func clampStep(step, count int) int {
	if count <= 0 {
		return 0
	}
	return min(max(step, 0), count-1)
}

func hasVariant(l tutorial.Lesson, syntax string) bool {
	for _, v := range l.Variants {
		if v.Syntax == syntax {
			return true
		}
	}
	return false
}
