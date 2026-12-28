package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"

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
	name, refs := lang.BuildWorkspaceIndex(map[string]string{docID: doc.Content}, nil, assembler).FindReferences(docID, runeOff)
	// The symbol has its name already, so the check is the lenient GAS one: NASM
	// too has macros named like instructions.
	if name == "" || lang.ValidateSymbolName(name, "gas") != nil {
		return "", false
	}
	// Without a definition, "mov" is the instruction.
	if _, isISA := lang.LookupISA(name); isISA && !slices.ContainsFunc(refs, func(r lang.Reference) bool { return r.IsDef }) {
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
	opened, stale, err := c.replaceFilesLocked(ids, files, edits)
	if stale != "" {
		if _, open := c.ws.DocumentByID(stale); open {
			err = fmt.Errorf("%q changed while renaming; retry", stale)
		} else {
			// The index read a cached copy. Drop the cache so a retry reads
			// the disk again instead of failing the same way.
			c.diskAsmFiles, c.diskRelPaths = nil, nil
			err = fmt.Errorf("%q changed on disk; reloaded the workspace files, retry the rename", stale)
		}
	}
	if err != nil {
		c.mu.Unlock()
		return err
	}
	c.lastRename = &renamed{oldName: oldName, newName: newName, ids: ids, before: make(map[string]string, len(ids)), after: edits}
	for _, id := range ids {
		c.lastRename.before[id] = files[id]
	}
	c.mu.Unlock()

	c.AppendLog(fmt.Sprintf("[rename] %s → %s: %d occurrences in %d files (%d opened); save the modified tabs to write them to disk",
		oldName, newName, count, len(ids), opened))
	if opened > 0 {
		c.persistSession()
	}
	c.notify()
	return nil
}

// renamed is what UndoRename needs to take the last rename back.
type renamed struct {
	oldName, newName string
	ids              []string
	before, after    map[string]string
}

// UndoRename takes back the last RenameSymbol in every file it changed, as one
// more undoable edit in each, and writes nothing to disk. Files where the rename
// was undone already are left alone. If any other file was edited since, it
// returns an error and changes nothing: the edit would be lost.
func (c *Controller) UndoRename() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	r := c.lastRename
	if r == nil {
		c.mu.Unlock()
		return errors.New("no rename to undo")
	}
	opened, stale, err := c.replaceFilesLocked(r.ids, r.after, r.before)
	if stale != "" {
		err = fmt.Errorf("undo the rename of %s: %q was edited since; undo that first, or rename %s back", r.oldName, stale, r.newName)
	}
	if err == nil {
		c.lastRename = nil
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}

	c.AppendLog(fmt.Sprintf("[rename] %s → %s undone in %d files; save the modified tabs to write them to disk", r.oldName, r.newName, len(r.ids)))
	if opened > 0 {
		c.persistSession()
	}
	c.notify()
	return nil
}

// replaceFilesLocked gives each file of ids its text in to, opening those that
// are closed, and returns how many it opened. It is all or nothing: if a file has
// neither its text in from nor the one in to, that file is stale, no text changes
// and no tab stays open. c.mu must be held.
func (c *Controller) replaceFilesLocked(ids []string, from, to map[string]string) (opened int, stale string, err error) {
	prevActive := c.ws.ActiveID()
	defer func() { c.ws.SetActive(prevActive) }()
	var tabs, changed []string
	abort := func() {
		for _, id := range tabs {
			c.ws.CloseTab(id)
		}
	}
	for _, id := range ids {
		doc, open := c.ws.DocumentByID(id)
		if !open {
			if doc, err = c.ws.OpenFile(id); err != nil {
				abort()
				return 0, "", err
			}
			tabs = append(tabs, id)
		}
		switch {
		case sameLines(doc.Content, from[id]):
			changed = append(changed, id)
		case !sameLines(doc.Content, to[id]):
			abort()
			return 0, id, nil
		}
	}
	for _, id := range changed {
		c.replaceContentLocked(id, to[id])
	}
	return len(tabs), "", nil
}

// sameLines compares two texts apart from their line endings, which the editor
// changes to \n in a text it has edited.
func sameLines(a, b string) bool {
	return a == b || strings.ReplaceAll(a, "\r\n", "\n") == strings.ReplaceAll(b, "\r\n", "\n")
}
