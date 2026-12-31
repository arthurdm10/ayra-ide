package app

import (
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
	c.bpOnDisk, c.bpUnread = state, ""
	if err != nil {
		c.bpUnread = out.path
	}
	c.bpSaveMu.Unlock()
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
// and returns the bpVersion that is on disk now, or was tried. bpSaveMu makes a slow
// write finish before the next one, or the reading of the same file, begins.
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
	if !reflect.DeepEqual(state, c.bpOnDisk) { // most edits leave these lines alone
		if path == c.bpUnread { // what is in there was not restored, so do not write over it
			kept := path + ".unread"
			if err := os.Rename(path, kept); err != nil && !errors.Is(err, fs.ErrNotExist) {
				c.AppendLog(fmt.Sprintf("[workspace] breakpoints and watched values are not saved: %v", err))
				return version
			}
			c.bpUnread = ""
			c.AppendLog(fmt.Sprintf("[workspace] kept the breakpoints and watched values that could not be read in %s", kept))
		}
		if err := workspace.SaveFolderState(path, state); err != nil {
			c.AppendLog(fmt.Sprintf("[workspace] failed to save breakpoints and watched values: %v", err))
			return version
		}
		c.bpOnDisk = state
	}
	c.mu.Lock()
	c.bpSavedVersion = max(c.bpSavedVersion, version)
	c.mu.Unlock()
	return version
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
