package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

const trashTimeout = 30 * time.Second

// ErrFolderChanged reports that the workspace is no longer the one the user was
// looking at when they asked for a change.
var ErrFolderChanged = errors.New("another folder was opened meanwhile; nothing was changed")

// TrashError reports that the trash did not take an entry. Nothing was deleted,
// so the caller can offer to delete it permanently.
type TrashError struct{ Err error }

func (e *TrashError) Error() string { return "move to trash: " + e.Err.Error() }

// Unwrap returns the reason given by the trash.
func (e *TrashError) Unwrap() error { return e.Err }

// The entry actions below touch the disk, so call them off the frame loop. root
// is the workspace the user acted in: they return ErrFolderChanged when another
// one is open by now.

// changeEntry runs change on the open workspace while holding c.mu.
func (c *Controller) changeEntry(root string, change func() error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errControllerClosed
	}
	if c.ws.Root() != root {
		return ErrFolderChanged
	}
	active := c.ws.ActiveID()
	if err := change(); err != nil {
		return err
	}
	if c.ws.ActiveID() != active { // or the editor would lose its caret and undo
		c.docVersion++
	}
	return nil
}

// entriesChanged saves the session, logs line and rescans the tree.
func (c *Controller) entriesChanged(line string) {
	c.persistSession()
	c.AppendLog("[workspace] " + line)
	c.RefreshWorkspace()
}

// CreateEntry creates the empty file, or the folder, name in the workspace
// folder dirRel ("" for the root). A file is opened. It never replaces anything
// (workspace.ErrExists).
func (c *Controller) CreateEntry(root, dirRel, name string, isDir bool) error {
	var rel string
	err := c.changeEntry(root, func() (err error) {
		rel, err = c.ws.CreateEntry(dirRel, name, isDir)
		return err
	})
	if err != nil {
		return err
	}
	c.entriesChanged("created " + rel)
	return nil
}

// RenameEntry gives the file or folder rel the name newName. Tabs, breakpoints,
// diagnostics, the paths in .ayra.json and the include lines of the sources
// follow; the changed sources are left as unsaved tabs.
func (c *Controller) RenameEntry(root, rel, newName string) error {
	return c.relocateEntry(root, rel, func() (string, error) { return c.ws.RenameEntry(rel, newName) })
}

// MoveEntry moves the file or folder rel into the existing folder dirRel, "" for
// the root. The same things follow as in RenameEntry.
func (c *Controller) MoveEntry(root, rel, dirRel string) error {
	return c.relocateEntry(root, rel, func() (string, error) { return c.ws.MoveEntry(rel, dirRel) })
}

func (c *Controller) relocateEntry(root, rel string, relocate func() (string, error)) error {
	includes := c.includesBeforeMove()
	var newRel string
	projectDirty := false
	err := c.changeEntry(root, func() (err error) {
		if newRel, err = relocate(); err != nil {
			return err
		}
		c.retargetEntryLocked(rel, newRel)
		projectDirty = c.projectDirtyLocked()
		return nil
	})
	if err != nil || newRel == rel {
		return err
	}

	c.followProjectPaths(root, rel, newRel, projectDirty)
	c.followIncludes(includes, rel, newRel)
	c.entriesChanged(fmt.Sprintf("moved %s -> %s", rel, newRel))
	return nil
}

// projectDirtyLocked reports whether .ayra.json is open with unsaved edits.
func (c *Controller) projectDirtyLocked() bool {
	doc, open := c.ws.DocumentByID(workspace.ProjectFileName)
	return open && doc.Dirty
}

// followProjectPaths updates the paths in .ayra.json after rel became newRel and
// logs the outcome. With dirty, the file has unsaved edits and is only reported.
func (c *Controller) followProjectPaths(root, rel, newRel string, dirty bool) {
	keys, err := workspace.RetargetProjectPaths(root, rel, newRel, !dirty)
	names := strings.Join(keys, ", ")
	switch {
	case err != nil:
		c.AppendLog(fmt.Sprintf("[workspace] %s was not updated (%v); change any path to %s in it by hand", workspace.ProjectFileName, err, rel))
	case len(keys) > 0 && dirty:
		c.AppendLog(fmt.Sprintf("[workspace] %s has unsaved edits and was not updated; change %s from %s to %s by hand", workspace.ProjectFileName, names, rel, newRel))
	case len(keys) > 0:
		c.AppendLog(fmt.Sprintf("[workspace] updated %s in %s", names, workspace.ProjectFileName))
		c.CheckDisk() // reloads its tab
	}
}

// entryMove is a file or folder renamed or moved during a debug session.
type entryMove struct{ from, to string }

// entryMoves are the moves of a session in order. The debugger keeps knowing
// each file by the path it had when the program was built.
type entryMoves []entryMove

// current is the ID now of the document that was built as id.
func (m entryMoves) current(id string) string {
	for _, mv := range m {
		if workspace.IsAtOrUnder(id, mv.from) {
			id = mv.to + strings.TrimPrefix(id, mv.from)
		}
	}
	return id
}

// built is the ID the document id was built as. It is false when the file at
// id is not the one built there, having appeared at a path that was vacated.
func (m entryMoves) built(id string) (string, bool) {
	old := id
	for _, mv := range slices.Backward(m) {
		if workspace.IsAtOrUnder(old, mv.to) {
			old = mv.from + strings.TrimPrefix(old, mv.to)
		}
	}
	return old, m.current(old) == id
}

// recordMoveLocked remembers for the debug session, starting or live, that the
// entry oldRel is now newRel.
func (c *Controller) recordMoveLocked(oldRel, newRel string) {
	if c.debugState != DebugIdle && oldRel != newRel {
		c.sessionMoves = append(c.sessionMoves, entryMove{oldRel, newRel})
	}
}

// retargetEntryLocked moves the references of every document at or under
// oldRel, open or not, to its path under newRel.
func (c *Controller) retargetEntryLocked(oldRel, newRel string) {
	c.recordMoveLocked(oldRel, newRel)
	ids := map[string]struct{}{
		c.debugBuiltID: {}, c.trace.Spec.DocID: {}, c.stopDocID: {}, c.reveal.DocID: {},
	}
	for id := range c.breakpoints {
		ids[id] = struct{}{}
	}
	for id := range c.builtLines {
		ids[id] = struct{}{}
	}
	for id := range c.closedTexts {
		ids[id] = struct{}{}
	}
	for _, d := range c.diags {
		ids[d.DocID] = struct{}{}
	}
	for _, e := range c.history.buf {
		ids[e.DocID] = struct{}{}
	}
	for id := range c.coverage.byDoc {
		ids[id] = struct{}{}
	}
	if c.listing != nil {
		ids[c.listing.docID] = struct{}{}
		for _, id := range c.listing.names {
			ids[id] = struct{}{}
		}
	}
	if c.through != nil {
		ids[c.through.docID] = struct{}{}
	}
	for id := range ids {
		if workspace.IsAtOrUnder(id, oldRel) {
			c.retargetDocLocked(id, newRel+strings.TrimPrefix(id, oldRel))
		}
	}
	c.retargetResultsLocked(oldRel, newRel)
}

// retargetResultsLocked makes the lists of Find References and of the workspace
// search name what was at or under oldRel by its path under newRel. What they
// found in a file that the move replaced is dropped. A search still running
// does the same with its results.
func (c *Controller) retargetResultsLocked(oldRel, newRel string) {
	if oldRel == newRel {
		return
	}
	c.forgetResultsLocked(newRel)
	move := entryMoves{{oldRel, newRel}}
	for i := range c.references {
		c.references[i].DocID = move.current(c.references[i].DocID)
	}
	moveMatches(c.searchResults, move)
	if c.searchBusy {
		c.searchMoves = append(c.searchMoves, move...)
	}
}

func moveMatches(matches []lang.FileMatch, moves entryMoves) {
	for i := range matches {
		m := &matches[i]
		m.DocID = moves.current(m.DocID)
		m.RelPath = m.DocID
	}
}

// forgetResultsLocked drops what the two lists found at or under rel.
func (c *Controller) forgetResultsLocked(rel string) {
	c.references = slices.DeleteFunc(c.references, func(r lang.Reference) bool { return workspace.IsAtOrUnder(r.DocID, rel) })
	c.searchResults = slices.DeleteFunc(c.searchResults, func(m lang.FileMatch) bool { return workspace.IsAtOrUnder(m.DocID, rel) })
}

// DuplicateFile copies the file rel, as saved on disk, next to itself.
func (c *Controller) DuplicateFile(root, rel string) error {
	if err := c.checkRoot(root); err != nil {
		return err
	}
	copyRel, err := workspace.DuplicateFile(root, rel)
	if err != nil {
		return err
	}
	c.entriesChanged(fmt.Sprintf("copied %s -> %s", rel, copyRel))
	return nil
}

// DeleteEntry moves the file or folder rel to the trash, or deletes it for good
// when permanent, and closes its tabs without asking about unsaved edits. A tab
// first edited while the deletion runs stays open. When the trash fails it
// returns a *TrashError and changes nothing.
func (c *Controller) DeleteEntry(root, rel string, permanent bool) error {
	if err := c.checkRoot(root); err != nil {
		return err
	}
	clean := c.cleanUnder(rel)
	if permanent {
		if err := workspace.DeleteEntry(root, rel); err != nil {
			return err
		}
	} else {
		abs, _, err := workspace.SafeJoin(root, rel)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(c.baseCtx, trashTimeout)
		defer cancel()
		if err := c.trash(ctx, abs); err != nil {
			return &TrashError{Err: err}
		}
	}

	err := c.changeEntry(root, func() error {
		c.forgetEntryLocked(rel, clean)
		return nil
	})
	if errors.Is(err, ErrFolderChanged) {
		return nil // it is deleted, and the folder now open has nothing to update
	}
	if err != nil {
		return err
	}
	verb := "moved to trash: "
	if permanent {
		verb = "deleted "
	}
	c.entriesChanged(verb + rel)
	return nil
}

// forgetEntryLocked closes the tabs of rel, except those in clean that have
// unsaved edits by now, and drops its breakpoints, history, coverage and search
// results, which a file that later takes its path must not inherit.
func (c *Controller) forgetEntryLocked(rel string, clean []string) {
	for _, tab := range c.ws.TabsUnder(rel) {
		if !tab.Dirty || !slices.Contains(clean, tab.ID) {
			c.ws.CloseTab(tab.ID)
		}
	}
	if len(c.ws.Tabs()) == 0 {
		kind := c.currentAssemblerLocked()
		c.ws.NewScratch(defaultScratchTitle(kind), toolchain.DefaultSource(kind))
	}
	c.history.forget(rel)
	c.coverage.forget(rel)
	c.forgetResultsLocked(rel)
	maps.DeleteFunc(c.removedBPs, func(id string, _ []removedBreakpoints) bool {
		return workspace.IsAtOrUnder(id, rel)
	})
	maps.DeleteFunc(c.closedTexts, func(id string, _ string) bool { return workspace.IsAtOrUnder(id, rel) })
	maps.DeleteFunc(c.builtLines, func(id string, _ []int) bool {
		_, open := c.ws.DocumentByID(id)
		return !open && workspace.IsAtOrUnder(id, rel)
	})
	before := len(c.breakpoints)
	maps.DeleteFunc(c.breakpoints, func(id string, _ map[int]BreakpointOptions) bool {
		return workspace.IsAtOrUnder(id, rel)
	})
	if len(c.breakpoints) != before {
		c.syncBreakpointsLocked()
	}
}

// cleanUnder returns the open tabs of rel, a file or folder, without unsaved
// edits.
func (c *Controller) cleanUnder(rel string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var ids []string
	for _, tab := range c.ws.TabsUnder(rel) {
		if !tab.Dirty {
			ids = append(ids, tab.ID)
		}
	}
	return ids
}

func (c *Controller) checkRoot(root string) error {
	now, err := c.openRoot()
	if err == nil && now != root {
		return ErrFolderChanged
	}
	return err
}
