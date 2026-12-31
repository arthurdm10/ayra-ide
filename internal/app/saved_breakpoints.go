package app

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// breakpointSaveDelay is how long after a change the breakpoints are saved, so
// that several changes in a row are written once.
const breakpointSaveDelay = time.Second

// savedBreakpoints are the breakpoints and watched values to open a folder with. The zero value is
// for no folder: nothing to restore, and nothing will be saved.
type savedBreakpoints struct {
	path     string // the folder's state file; "" when its breakpoints are not saved
	lines    map[string]map[int]BreakpointOptions
	texts    map[string]string // the Controller.closedTexts of the files without a tab
	values   []ValueEntry
	warnings []string
	state    workspace.FolderState // as read; see Controller.bpOnDisk
}

// readBreakpoints finds the saved breakpoints of root in the files as they are
// now: the tabs of mgr, or the disk for a file without one.
//
// Those of a lesson are neither saved nor restored: a breakpoint_at objective
// passes as soon as its breakpoint is there, also after the lesson was reset.
// The folder decides that, as the lessons themselves may load later.
func (c *Controller) readBreakpoints(root string, mgr *workspace.Manager) savedBreakpoints {
	c.mu.Lock()
	sessionPath, lessonsDir := c.sessionPath, c.lessonsDir
	c.mu.Unlock()
	if sessionPath == "" || lessonsDir != "" && isInside(lessonsDir, root) {
		return savedBreakpoints{}
	}
	out := savedBreakpoints{
		path:  workspace.FolderStatePath(sessionPath, root),
		lines: map[string]map[int]BreakpointOptions{},
		texts: map[string]string{},
	}
	c.bpSaveMu.Lock()
	state, err := workspace.LoadFolderState(out.path, root)
	c.bpSaveMu.Unlock()
	out.state = state
	if err != nil {
		out.warnings = []string{fmt.Sprintf("saved breakpoints and watched values were not restored: %v", err)}
		return out
	}
	var dropped int
	if out.values, dropped = loadValues(state.Values); dropped > 0 {
		out.warnings = append(out.warnings, fmt.Sprintf("dropped %d watched values: not valid, repeated, or more than %d", dropped, MaxValues))
	}
	for _, rel := range slices.Sorted(maps.Keys(state.Breakpoints)) {
		saved := state.Breakpoints[rel]
		if isScratchID(rel) {
			out.warnings = append(out.warnings, fmt.Sprintf("dropped the breakpoints of %q: not a file", rel))
			continue
		}
		doc, open := mgr.DocumentByID(rel)
		text := doc.Content
		if !open {
			if text, err = workspace.ReadSource(root, rel); err != nil {
				out.warnings = append(out.warnings, fmt.Sprintf("dropped the breakpoints of %q: %v", rel, err))
				continue
			}
		}
		placed, lost, invalid := placeBreakpoints(saved, text)
		if len(lost) > 0 {
			out.warnings = append(out.warnings, fmt.Sprintf("%s: dropped breakpoints at line %s: the text of the line is gone, or several lines have it", rel, joinLines(lost)))
		}
		if len(invalid) > 0 {
			out.warnings = append(out.warnings, fmt.Sprintf("%s: dropped breakpoints at line %s: their options are not valid", rel, joinLines(invalid)))
		}
		if len(placed) == 0 {
			continue
		}
		out.lines[rel] = placed
		if !open {
			out.texts[rel] = text
		}
	}
	return out
}

// placeBreakpoints finds the lines of saved in text: the saved line when it still
// has the saved text, else the only line that has it. The others are not placed,
// as any line would be a guess; lost has their saved lines. invalid has the lines
// of those whose options SetBreakpointOptions would refuse.
func placeBreakpoints(saved []workspace.SavedBreakpoint, text string) (placed map[int]BreakpointOptions, lost, invalid []int) {
	lines := breakpointLines(text)
	only := make(map[string]int, len(lines)) // line of each text, 0 when several have it
	for i, line := range lines {
		if _, again := only[line]; again {
			only[line] = 0
		} else {
			only[line] = i + 1
		}
	}
	placed = make(map[int]BreakpointOptions, len(saved))
	var moved []workspace.SavedBreakpoint
	for _, bp := range saved { // first those that did not move, so that no other takes their line
		opts := savedOptions(bp)
		_, taken := placed[bp.Line]
		switch {
		case opts.validate() != nil:
			invalid = append(invalid, bp.Line)
		case !taken && bp.Line >= 1 && bp.Line <= len(lines) && lines[bp.Line-1] == bp.Text:
			placed[bp.Line] = opts
		default:
			moved = append(moved, bp)
		}
	}
	for _, bp := range moved {
		line := only[bp.Text]
		if _, taken := placed[line]; line == 0 || taken {
			lost = append(lost, bp.Line)
			continue
		}
		placed[line] = savedOptions(bp)
	}
	return placed, lost, invalid
}

func savedOptions(bp workspace.SavedBreakpoint) BreakpointOptions {
	return BreakpointOptions{Disabled: bp.Disabled, Condition: bp.Condition, IgnoreCount: bp.IgnoreCount, LogMessage: bp.LogMessage}
}

// breakpointLines splits text into lines as they are saved and compared: with the
// editor's line ends, and valid UTF-8, which the state file has to be.
func breakpointLines(text string) []string {
	return strings.Split(strings.ToValidUTF8(editorText(text), "\uFFFD"), "\n")
}

func joinLines(lines []int) string {
	return strings.ReplaceAll(strings.Trim(fmt.Sprint(lines), "[]"), " ", ", ")
}

// saveBreakpointsSoonLocked has the breakpoints and watched values of the open
// folder saved a moment from now. Call it after every change of them or of the text
// of the breakpoints' lines.
func (c *Controller) saveBreakpointsSoonLocked() {
	c.bpVersion++
	if c.closed || c.bpPath == "" || c.bpSaveQueued {
		return
	}
	c.bpSaveQueued = true
	c.wg.Go(func() {
		select {
		case <-time.After(breakpointSaveDelay):
		case <-c.baseCtx.Done(): // closing: do not keep Close waiting
		}
		c.mu.Lock()
		c.bpSaveQueued = false
		c.mu.Unlock()
		c.saveBreakpoints()
	})
}

// saveBreakpoints writes the breakpoints and watched values of the open folder,
// which share one file, if they have changed since they were last read or written,
// keeping what another window has changed in that file, and returns the bpVersion
// that is on disk now, or was tried. bpSaveMu makes a slow write finish before the
// next one, or the reading of the same file, begins.
func (c *Controller) saveBreakpoints() uint64 { return c.writeBreakpoints(false) }

// writeBreakpoints is saveBreakpoints. With discard, or once closed, it is the last
// save of the folder: unsaved edits are about to be lost, so lines are saved as they
// are in the saved text, also when the editor's lines are on disk already.
func (c *Controller) writeBreakpoints(discard bool) uint64 {
	c.bpSaveMu.Lock()
	defer c.bpSaveMu.Unlock()

	c.mu.Lock()
	version, path, root := c.bpVersion, c.bpPath, c.ws.Root()
	discard = discard || c.closed
	if path == "" || version == c.bpSavedVersion && (!discard || !c.unsavedBreakpointsLocked()) {
		c.mu.Unlock()
		return version
	}
	type source struct {
		lines map[int]BreakpointOptions
		text  string
		known bool
	}
	sources := make(map[string]source, len(c.breakpoints))
	for id, set := range c.breakpoints {
		if isScratchID(id) || len(set) == 0 {
			continue
		}
		src := source{lines: maps.Clone(set)}
		if doc, open := c.ws.DocumentByID(id); open {
			src.text, src.known = doc.Content, true
		} else {
			src.text, src.known = c.closedTexts[id]
		}
		sources[id] = src
	}
	if discard {
		for _, doc := range c.ws.Tabs() {
			if !hasUnsavedLines(doc) {
				continue
			}
			if set := c.discardedBreakpointsLocked(doc); len(set) > 0 {
				sources[doc.ID] = source{lines: set, text: doc.SavedContent, known: true}
			} else {
				delete(sources, doc.ID)
			}
		}
	}
	values := c.savedValuesLocked()
	base, seq := c.bpOnDisk, c.wsSeq
	c.mu.Unlock()

	state := workspace.FolderState{Folder: root, Breakpoints: make(map[string][]workspace.SavedBreakpoint, len(sources)), Values: values}
	for id, src := range sources {
		if !src.known { // closed before the last debug start, which reads the disk too
			var err error
			if src.text, err = workspace.ReadSource(root, id); err != nil {
				continue // without its text a line could not be found again
			}
		}
		text := breakpointLines(src.text)
		for _, line := range slices.Sorted(maps.Keys(src.lines)) {
			if line > len(text) {
				continue
			}
			opts := src.lines[line]
			state.Breakpoints[id] = append(state.Breakpoints[id], workspace.SavedBreakpoint{
				Line: line, Text: text[line-1],
				Disabled: opts.Disabled, Condition: opts.Condition, IgnoreCount: opts.IgnoreCount, LogMessage: opts.LogMessage,
			})
		}
	}
	wrote := !reflect.DeepEqual(state, base) // most edits leave these lines alone
	if wrote {
		if err := c.mergeIntoFile(path, base, state); err != nil {
			c.AppendLog(fmt.Sprintf("[workspace] failed to save breakpoints and watched values: %v", err))
			return version
		}
	}
	c.mu.Lock()
	// The base is what this window has, not what the file has now: what only
	// another window has would otherwise count as removed at the next save.
	if wrote && c.wsSeq == seq {
		c.bpOnDisk = state
	}
	c.bpSavedVersion = max(c.bpSavedVersion, version)
	c.mu.Unlock()
	return version
}

// mergeIntoFile makes the changes from base to mine in the state file at path,
// which another window may have written since base. A file that cannot be read
// is kept beside the new one.
func (c *Controller) mergeIntoFile(path string, base, mine workspace.FolderState) error {
	unlock, _ := workspace.LockFolderStates(path)
	defer unlock()
	theirs, err := workspace.LoadFolderState(path, mine.Folder)
	if err != nil {
		kept := path + ".unread"
		if err := os.Rename(path, kept); err == nil {
			c.AppendLog(fmt.Sprintf("[workspace] kept the breakpoints and watched values that could not be read in %s", kept))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	// A file that is missing or unreadable says nothing about what another window
	// removed: one with nothing left to keep is still there.
	if theirs.Folder == "" {
		theirs = base
	}
	return workspace.SaveFolderState(path, mergeFolderState(base, mine, theirs))
}

// mergeFolderState is theirs with the changes made from base to mine. Where both
// changed the breakpoint of a line, mine wins. A breakpoint that moved leaves its
// old line, and keeps one of theirs on its new line.
func mergeFolderState(base, mine, theirs workspace.FolderState) workspace.FolderState {
	out := workspace.FolderState{Folder: mine.Folder, Breakpoints: map[string][]workspace.SavedBreakpoint{}}
	// A line can have two entries with different texts, as when this window moved
	// one there: opening the folder finds each line by its text again.
	type place struct {
		line int
		text string
	}
	placeOf := func(bp workspace.SavedBreakpoint) place { return place{bp.Line, bp.Text} }
	ids := slices.Concat(slices.Collect(maps.Keys(mine.Breakpoints)), slices.Collect(maps.Keys(theirs.Breakpoints)))
	for _, id := range ids {
		merged := map[place]workspace.SavedBreakpoint{}
		for _, bp := range theirs.Breakpoints[id] {
			merged[placeOf(bp)] = bp
		}
		was, now := base.Breakpoints[id], mine.Breakpoints[id]
		for _, bp := range was { // removed, moved or changed here
			if !slices.Contains(now, bp) {
				delete(merged, placeOf(bp))
			}
		}
		for _, bp := range now {
			if slices.Contains(was, bp) {
				continue
			}
			// Theirs on a line that had one is their change of it.
			if slices.ContainsFunc(was, func(old workspace.SavedBreakpoint) bool { return old.Line == bp.Line }) {
				maps.DeleteFunc(merged, func(p place, _ workspace.SavedBreakpoint) bool { return p.line == bp.Line })
			}
			merged[placeOf(bp)] = bp
		}
		if len(merged) == 0 {
			continue
		}
		out.Breakpoints[id] = slices.SortedFunc(maps.Values(merged), func(a, b workspace.SavedBreakpoint) int {
			return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Text, b.Text))
		})
	}
	// This window's values first, so that the limit drops the other's.
	for _, v := range mine.Values {
		if slices.Contains(theirs.Values, v) || !slices.Contains(base.Values, v) {
			out.Values = append(out.Values, v)
		}
	}
	for _, v := range theirs.Values {
		if !slices.Contains(base.Values, v) && !slices.Contains(out.Values, v) {
			out.Values = append(out.Values, v)
		}
	}
	out.Values = out.Values[:min(len(out.Values), MaxValues)]
	return out
}

// hasUnsavedLines reports whether discarding doc can move its breakpoints.
func hasUnsavedLines(doc workspace.Document) bool { return doc.Dirty && !doc.Scratch }

// unsavedBreakpointsLocked reports whether a tab with unsaved edits has, or had,
// breakpoints.
func (c *Controller) unsavedBreakpointsLocked() bool {
	return slices.ContainsFunc(c.ws.Tabs(), func(doc workspace.Document) bool {
		return hasUnsavedLines(doc) && len(c.breakpoints[doc.ID])+len(c.removedBPs[doc.ID]) > 0
	})
}

// lockForSwap locks c.mu with every breakpoint change on disk, so that the open
// workspace can be replaced. prepare runs before that, after the last write: what
// it reads is what a folder opened again, or still open, had last. discard says
// that the swap goes ahead even though it loses unsaved edits; a caller that then
// gives up has to save again.
func (c *Controller) lockForSwap(discard bool, prepare func()) {
	for {
		version := c.writeBreakpoints(discard)
		prepare()
		c.mu.Lock()
		if c.bpVersion == version {
			return
		}
		c.mu.Unlock()
	}
}
