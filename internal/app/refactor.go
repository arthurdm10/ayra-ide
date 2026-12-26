package app

import (
	"fmt"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// replaceContentLocked replaces the text of open tab id and bumps TextVersion
// so the editor takes it over as one undoable edit. UpdateTabContent
// deliberately does not: it records what the editor already shows. c.mu must be
// held.
func (c *Controller) replaceContentLocked(id, content string) {
	doc, _ := c.ws.DocumentByID(id)
	c.ws.UpdateContent(id, content)
	c.linesEditedLocked(id, doc.Content, content)
	c.textVersion++
}

// FormatDocument formats open tab id in place with the configured tab width
// and soft-tab setting, and reports whether the text changed. A change marks
// the tab dirty and is one undo step in the editor; nothing is written to disk.
func (c *Controller) FormatDocument(id string) bool {
	c.mu.Lock()
	doc, ok := c.ws.DocumentByID(id)
	if c.closed || !ok {
		c.mu.Unlock()
		return false
	}
	formatted := lang.FormatSource(doc.Content, lang.FormatOptions{
		TabWidth:  c.cfg.Editor.TabWidth,
		SoftTabs:  c.cfg.Editor.SoftTabs,
		Assembler: string(c.currentAssemblerLocked()),
		DocID:     id,
	})
	changed := formatted != doc.Content
	if changed {
		c.replaceContentLocked(id, formatted)
	}
	c.mu.Unlock()

	if changed {
		c.notify()
	}
	return changed
}

// SymbolAt returns the identifier RenameSymbol would rename at rune offset
// runeOff of open tab docID, for prefilling the rename prompt. It reads only
// that tab, so it is cheap enough for the frame loop; it is false inside
// comments and strings and on registers and mnemonics.
func (c *Controller) SymbolAt(docID string, runeOff int) (string, bool) {
	c.mu.Lock()
	doc, ok := c.ws.DocumentByID(docID)
	assembler := string(c.currentAssemblerLocked())
	c.mu.Unlock()
	if !ok {
		return "", false
	}
	name, _ := lang.BuildWorkspaceIndex(map[string]string{docID: doc.Content}, nil, assembler).FindReferences(docID, runeOff)
	if name == "" || lang.ValidateSymbolName(name) != nil {
		return "", false
	}
	return name, true
}

// RenameSymbol renames the symbol at runeOff of document docID across the
// workspace. Every affected file is opened as a tab and left unsaved; nothing
// is written to disk. In the tab the editor shows, it is one undo step. It is
// all or nothing: a refused rename (no symbol, bad or colliding name) or a file whose text no longer matches what the index
// saw changes no buffer and leaves no tab open. It reads the affected files
// from disk, like the synchronous CreateFile and RenameFile that the Explorer
// prompts also call from the frame loop; the first call after a workspace
// opens may also build the file cache.
func (c *Controller) RenameSymbol(docID string, runeOff int, newName string) error {
	files, relPaths, assembler := c.indexInputs()
	idx := lang.BuildWorkspaceIndex(files, relPaths, assembler)
	oldName, edits, count, err := idx.RenameEdits(docID, runeOff, newName)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(edits))
	for id := range edits {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	prevActive := c.ws.ActiveID()
	var opened []string
	abort := func(err error) error {
		for _, id := range opened {
			c.ws.CloseTab(id)
		}
		c.ws.SetActive(prevActive)
		c.mu.Unlock()
		return err
	}
	for _, id := range ids {
		if doc, open := c.ws.DocumentByID(id); open {
			if doc.Content != files[id] {
				return abort(fmt.Errorf("%q changed while renaming; retry", id))
			}
			continue
		}
		doc, err := c.ws.OpenFile(id)
		if err != nil {
			return abort(err)
		}
		opened = append(opened, id)
		if doc.Content != files[id] {
			// The index read a cached copy. Drop the cache so a retry reads
			// the disk again instead of failing the same way.
			c.diskAsmFiles, c.diskRelPaths = nil, nil
			return abort(fmt.Errorf("%q changed on disk; reloaded the workspace files, retry the rename", id))
		}
	}
	for _, id := range ids {
		c.replaceContentLocked(id, edits[id])
	}
	c.ws.SetActive(prevActive)
	c.mu.Unlock()

	c.AppendLog(fmt.Sprintf("[rename] %s → %s: %d occurrences in %d files (%d opened); save the modified tabs to write them to disk",
		oldName, newName, count, len(ids), len(opened)))
	if len(opened) > 0 {
		c.persistSession()
	}
	c.notify()
	return nil
}
