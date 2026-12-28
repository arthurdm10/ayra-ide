package app

import (
	"errors"
	"fmt"

	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// UnsavedChoice is the user's answer to an UnsavedPrompt.
type UnsavedChoice uint8

const (
	// UnsavedCancel drops the held action and keeps every tab open.
	UnsavedCancel UnsavedChoice = iota
	// UnsavedSave writes the affected files to disk, then runs the held action.
	UnsavedSave
	// UnsavedDiscard runs the held action and loses the unsaved edits.
	UnsavedDiscard
	// UnsavedSaveAs cancels the held action and activates SaveAsTab so the user
	// can save a scratch buffer to a file.
	UnsavedSaveAs
)

// UnsavedPrompt describes an action the Controller is holding back because
// running it would discard unsaved edits.
type UnsavedPrompt struct {
	// Action names what is waiting, phrased to start a sentence
	// ("Closing this tab", "Closing the folder", "Quitting").
	Action string
	// Tabs lists the titles of the tabs whose edits would be lost.
	Tabs []string
	// CanSave is false when only scratch buffers are affected: they have no
	// file to save to, so the only choices are discard or cancel.
	CanSave bool
	// SaveAsTab names the first affected scratch tab that Save As can persist
	// to a file, or "" when none exists.
	SaveAsTab string
	// Conflict is true when Save hit an outside disk modification: Save
	// overwrites the file on disk and Discard reloads the disk version.
	Conflict bool
}

type pendingKind uint8

const (
	pendingCloseTab pendingKind = iota + 1
	pendingOpenFolder
	pendingCloseFolder
	pendingQuit
	pendingDiskConflict
)

// pendingAction is a tab close, folder switch or close, quit, or disk conflict awaiting ResolveUnsaved.
type pendingAction struct {
	kind pendingKind
	arg  string // tab ID or folder path

	focus string // file in the folder to show once it is open, or ""
	// savedID is a tab whose edits are safe while it still holds savedContent: Save
	// As has written them to a file of the folder to open.
	savedID, savedContent string
}

// dirtyForLocked returns the tabs whose unsaved edits p would discard: the one
// tab for a tab close or disk conflict, every dirty tab otherwise.
func (c *Controller) dirtyForLocked(p pendingAction) []workspace.Document {
	if p.kind == pendingDiskConflict {
		if doc, ok := c.ws.DocumentByID(p.arg); ok {
			return []workspace.Document{doc}
		}
		return nil
	}
	var dirty []workspace.Document
	for _, doc := range c.ws.Tabs() {
		if p.savedID != "" && doc.ID == p.savedID && doc.Content == p.savedContent {
			continue
		}
		if doc.Dirty && (p.kind != pendingCloseTab || doc.ID == p.arg) {
			dirty = append(dirty, doc)
		}
	}
	return dirty
}

// holdIfDirtyLocked records p as the pending action and reports true when
// running it now would discard unsaved edits.
func (c *Controller) holdIfDirtyLocked(p pendingAction) bool {
	if len(c.dirtyForLocked(p)) == 0 {
		return false
	}
	c.pending = &p
	return true
}

func (c *Controller) unsavedPromptLocked() *UnsavedPrompt {
	if c.pending == nil {
		return nil
	}
	if c.pending.kind == pendingDiskConflict {
		docs := c.dirtyForLocked(*c.pending)
		if len(docs) == 0 {
			return nil
		}
		return &UnsavedPrompt{
			Tabs:     []string{docs[0].Title},
			CanSave:  true,
			Conflict: true,
		}
	}
	prompt := &UnsavedPrompt{}
	switch c.pending.kind {
	case pendingCloseTab:
		prompt.Action = "Closing this tab"
	case pendingOpenFolder:
		prompt.Action = "Opening another folder"
	case pendingCloseFolder:
		prompt.Action = "Closing the folder"
	case pendingQuit:
		prompt.Action = "Quitting"
	}
	for _, doc := range c.dirtyForLocked(*c.pending) {
		prompt.Tabs = append(prompt.Tabs, doc.Title)
		prompt.CanSave = prompt.CanSave || !doc.Scratch
		if doc.Scratch && prompt.SaveAsTab == "" {
			prompt.SaveAsTab = doc.ID
		}
	}
	return prompt
}

// RequestQuit reports whether the window may close now. When any tab has
// unsaved edits it returns false and holds the quit as Snapshot().Unsaved;
// once ResolveUnsaved has confirmed it, RequestQuit returns true.
func (c *Controller) RequestQuit() bool {
	c.mu.Lock()
	held := !c.closed && !c.quitOK && c.holdIfDirtyLocked(pendingAction{kind: pendingQuit})
	c.mu.Unlock()
	if held {
		c.notify()
	}
	return !held
}

// ResolveUnsaved answers the pending UnsavedPrompt. quit is true when the held
// action was a quit that may now proceed. With no prompt pending it does
// nothing.
//
// UnsavedSave writes every affected workspace file; if a write fails the
// prompt stays pending and the error is returned. Scratch buffers cannot be
// saved, so when some remain the prompt also stays pending, now offering only
// discard or cancel.
func (c *Controller) ResolveUnsaved(choice UnsavedChoice) (quit bool, err error) {
	c.mu.Lock()
	if c.closed || c.pending == nil {
		c.mu.Unlock()
		return false, nil
	}
	p := *c.pending
	if p.kind == pendingDiskConflict {
		var logLine string
		switch choice {
		case UnsavedSave:
			doc, ok := c.ws.DocumentByID(p.arg)
			if !ok {
				c.pending = nil
				break
			}
			if err = c.ws.OverwriteDocument(p.arg); err != nil {
				err = fmt.Errorf("overwrite %s: %w", doc.Title, err)
			} else {
				c.pending = nil
				logLine = fmt.Sprintf("[workspace] saved %s", doc.RelPath)
			}
		case UnsavedDiscard:
			doc, ok := c.ws.DocumentByID(p.arg)
			if !ok {
				c.pending = nil
				break
			}
			if err = c.ws.ReloadDocument(p.arg); err != nil {
				err = fmt.Errorf("reload %s: %w", doc.Title, err)
			} else {
				after, _ := c.ws.DocumentByID(p.arg)
				c.linesReloadedLocked(p.arg, doc.Content, after.Content)
				if p.arg == c.ws.ActiveID() { // or the editor would lose its caret and undo
					c.docVersion++
				}
				c.pending = nil
				logLine = fmt.Sprintf("[workspace] reloaded %s from disk", doc.RelPath)
			}
		default:
			c.pending = nil
		}
		c.mu.Unlock()
		if logLine != "" {
			c.AppendLog(logLine)
		}
		c.notify()
		return false, err
	}
	if choice == UnsavedSaveAs {
		prompt := c.unsavedPromptLocked()
		c.pending = nil
		if prompt != nil && prompt.SaveAsTab != "" && c.ws.ActiveID() != prompt.SaveAsTab {
			if c.ws.SetActive(prompt.SaveAsTab) {
				c.docVersion++
			}
		}
		c.mu.Unlock()
		c.notify()
		return false, nil
	}

	var saved []string
	conflictHeld := false
	if choice == UnsavedSave {
		for _, doc := range c.dirtyForLocked(p) {
			if doc.Scratch {
				continue
			}
			if saveErr := c.ws.SaveDocument(doc.ID); saveErr != nil {
				if errors.Is(saveErr, workspace.ErrDiskConflict) {
					c.pending = &pendingAction{kind: pendingDiskConflict, arg: doc.ID}
					conflictHeld = true
					break
				}
				err = fmt.Errorf("save %s: %w", doc.Title, saveErr)
				break
			}
			saved = append(saved, fmt.Sprintf("[workspace] saved %s", doc.RelPath))
		}
	}
	done := !conflictHeld && err == nil && choice != UnsavedCancel &&
		(choice == UnsavedDiscard || len(c.dirtyForLocked(p)) == 0)
	if !conflictHeld && (done || choice == UnsavedCancel) {
		c.pending = nil
	}
	if done && p.kind == pendingQuit {
		c.quitOK = true
	}
	c.mu.Unlock()

	if len(saved) > 0 {
		c.AppendLog(saved...)
	}
	if done {
		switch p.kind {
		case pendingCloseTab:
			c.closeTab(p.arg, true)
		case pendingOpenFolder:
			c.openFolder(p, true)
		case pendingCloseFolder:
			c.closeFolder(true)
		case pendingQuit:
			quit = true
		}
	}
	c.notify()
	return quit, err
}
