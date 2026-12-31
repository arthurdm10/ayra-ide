package app

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// maxListingBytes caps the listing file read after a build; a macro-heavy
// source can make the assembler write far more than the editor can show.
const maxListingBytes = 16 << 20

// builtListing is the machine code of the last successful build. text is the
// source the assembler read. Snapshot offers the bytes of the lines whose text
// is unchanged since, at their new line numbers: they are the last build's, even
// where an edit elsewhere would now assemble them differently. text and those of
// included have the line breaks of the editor.
type builtListing struct {
	docID         string
	text          string
	lines         map[int][]byte // 1-based line -> bytes; shared read-only with snapshots
	included      []lang.IncludedSource
	includedLines map[string]map[int][]byte // by the DocID of included
	// names holds what each of included is called now. It differs from DocID
	// after a rename, and is "" when another file took its place.
	names []string
	// The build's inputs, besides the texts, that decide the bytes.
	assembler    toolchain.Kind
	includePaths []string
	asmFlags     []string

	cached map[string]bool   // by DocID, the files the disk cache held at the build
	stale  map[string]string // by DocID, texts of closed files that were out of date at the build

	moved movedListing         // the latest edited text asked for
	seen  map[seenKey]seenText // the texts old has compared
}

// seenKey names one of the texts of a file: its editor buffer, or the one on disk.
type seenKey struct {
	id    string
	saved bool
}

// seenText keeps whether a text differs from the built one.
type seenText struct {
	content string
	old     bool
}

// movedListing keeps the bytes of one edited text, so that it is compared with
// the built one once and not on every frame.
type movedListing struct {
	id, text string
	edits    lineEdits      // from the built text to text
	lines    map[int][]byte // shared read-only with snapshots
	longest  int            // most bytes on one built line of the document
}

// linesOf returns the bytes of the lines of document id, which holds content,
// or nil when it was not built.
func (l *builtListing) linesOf(id, content string) map[int][]byte {
	if l == nil {
		return nil
	}
	text, lines, _ := l.builtOf(id)
	if lines == nil {
		return nil
	}
	// The same string compares at once, but an equal one is read to its end.
	m := &l.moved
	if m.id == id && m.text == content {
		return m.lines
	}
	if m.id != id {
		m.longest = 0
		for _, b := range lines {
			m.longest = max(m.longest, len(b))
		}
	}
	var edits lineEdits
	if shown := editorText(content); shown != text {
		edits = changedLines(text, shown)
	}
	switch {
	case len(edits) == 0:
		m.lines = lines
	// Typing within a line that already changed leaves the map as it is.
	case m.id != id || !slices.Equal(m.edits, edits):
		m.lines = make(map[int][]byte, len(lines))
		for line, b := range lines {
			if to, ok := edits.unchanged(line); ok {
				m.lines[to] = b
			}
		}
	}
	m.id, m.text, m.edits = id, content, edits
	return m.lines
}

// old reports whether the bytes shown for document shown can differ from what
// the next build gives: its text, or that of the built file, differs from what
// was built, or another file of the build changed on disk, was deleted or was
// renamed. An edit of a macro or a constant can change the bytes of any file.
// Includes are read from disk, so their unsaved edits change nothing elsewhere.
// Disk texts are what the open tabs, the disk cache and the closed tabs last
// saw, so nothing is read here. Each text is compared once, not on every frame.
func (l *builtListing) old(shown string, tabs []workspace.Document, disk, closed map[string]string) bool {
	old := l.fileOld(l.docID, l.text, true, shown, tabs, disk, closed)
	for i := range l.included {
		changed := l.fileOld(l.names[i], l.included[i].Text, false, shown, tabs, disk, closed)
		old = old || changed || l.names[i] != l.included[i].DocID
	}
	return old
}

// fileOld is old for the file now called id, built as text. main is the built
// document, which the next build reads from its tab; the others it reads from
// disk.
func (l *builtListing) fileOld(id, text string, main bool, shown string, tabs []workspace.Document, disk, closed map[string]string) bool {
	for i := range tabs {
		tab := &tabs[i]
		if tab.ID != id {
			continue
		}
		delete(l.stale, id) // the tab is what the IDE knows about the file now
		if main {
			return l.differs(seenKey{id: id}, tab.Content, text)
		}
		if tab.Deleted {
			return true
		}
		if id == shown && l.differs(seenKey{id: id}, tab.Content, text) {
			return true
		}
		// In a conflict the file holds neither text of the tab.
		return tab.Conflict || l.differs(seenKey{id: id, saved: true}, tab.SavedContent, text)
	}
	now, ok := disk[id]
	if !ok {
		if l.cached[id] {
			return true // deleted or renamed since
		}
		if now, ok = closed[id]; !ok {
			return false // nothing is known about the file
		}
		if stale, ok := l.stale[id]; ok && stale == now {
			return false
		}
	}
	return l.differs(seenKey{id: id, saved: true}, now, text)
}

// differs reports whether content, with any line breaks, is not the built text.
func (l *builtListing) differs(key seenKey, content, built string) bool {
	s, ok := l.seen[key]
	if !ok || s.content != content {
		s.old = editorText(content) != built
	}
	if l.seen == nil {
		l.seen = map[seenKey]seenText{}
	}
	// Keeping this very string makes the next comparison immediate.
	s.content = content
	l.seen[key] = s
	return s.old
}

// builtWithOther reports whether the next build would assemble with another
// assembler, other include paths or other assembler flags. Link options do not
// change the bytes.
func (l *builtListing) builtWithOther(assembler toolchain.Kind, includePaths, asmFlags []string) bool {
	return l.assembler != assembler || !slices.Equal(l.includePaths, includePaths) || !slices.Equal(l.asmFlags, asmFlags)
}

// retarget follows a file of the build that was renamed from oldID to newID.
func (l *builtListing) retarget(oldID, newID string) {
	// A file that is no part of the build and takes the place of one that is
	// counts by its text. One that is part of it would leave two of the same name.
	ours := l.docID == oldID || slices.Contains(l.names, oldID)
	for i, name := range l.names {
		switch {
		case name == oldID:
			l.names[i] = newID
		case name == newID && ours:
			l.names[i] = "" // replaced by the renamed file
		}
	}
	if l.docID == oldID {
		l.docID = newID
	}
	l.moved = movedListing{}
	clear(l.seen)
}

// setListingLocked stores the listing of the build plan made. The assembler
// read the files just now, while the disk cache and the texts of closed tabs
// can predate a change another program made: the cache is brought up to date,
// and an outdated closed text is remembered as such, so that neither marks the
// new bytes old.
func (c *Controller) setListingLocked(l *builtListing, plan buildPlan) {
	c.listing = l
	if l == nil {
		return
	}
	var disk map[string]string // a copy of the cache, made only to change it
	note := func(id, built string) {
		if text, ok := c.diskAsmFiles[id]; ok {
			l.cached[id] = true
			if editorText(text) != built {
				if disk == nil {
					disk = maps.Clone(c.diskAsmFiles)
				}
				disk[id] = built
			}
		} else if text, ok := c.closedTexts[id]; ok && editorText(text) != built {
			l.stale[id] = text
		}
	}
	if plan.Req.Source == "" { // the built file was read from disk too
		note(l.docID, l.text)
	}
	for _, inc := range l.included {
		note(inc.DocID, inc.Text)
	}
	if disk != nil {
		c.diskAsmFiles = disk
	}
}

// changedLines is reloadEdits for two texts that differ, without splitting the
// lines before and after all the changes: it runs on every key.
func changedLines(old, new string) lineEdits {
	const block = 4096 // compared at once
	limit := min(len(old), len(new))
	head := 0
	for head+block <= limit && old[head:head+block] == new[head:head+block] {
		head += block
	}
	for head < limit && old[head] == new[head] {
		head++
	}
	head = strings.LastIndexByte(old[:head], '\n') + 1
	tail, limit := 0, limit-head
	for tail+block <= limit && old[len(old)-tail-block:len(old)-tail] == new[len(new)-tail-block:len(new)-tail] {
		tail += block
	}
	for tail < limit && old[len(old)-tail-1] == new[len(new)-tail-1] {
		tail++
	}
	if i := strings.IndexByte(old[len(old)-tail:], '\n'); i >= 0 {
		tail -= i // keep the newline and the whole lines after it
	} else {
		tail = 0
	}
	a := strings.Split(old[head:len(old)-tail], "\n")
	b := strings.Split(new[head:len(new)-tail], "\n")
	return lineEdits(nil).diff(a, b, strings.Count(old[:head], "\n")+1, maxDiffDepth)
}

// builtOf returns the text the document now called id was built with and the bytes of its
// lines, and whether the build read it at all.
func (l *builtListing) builtOf(id string) (string, map[int][]byte, bool) {
	if id == l.docID {
		return l.text, l.lines, true
	}
	for i, name := range l.names {
		if name == id {
			return l.included[i].Text, l.includedLines[l.included[i].DocID], true
		}
	}
	return "", nil, false
}

// ToggleListing shows or hides the machine-code bytes column and saves the
// choice as editor.show_machine_code. The bytes are parsed on every build, so
// toggling needs no rebuild.
func (c *Controller) ToggleListing() {
	c.UpdateConfigDeferred(func(cfg *config.Config) { cfg.Editor.ShowMachineCode = !cfg.Editor.ShowMachineCode })
}

// loadListing parses the assembler listing br left for the document plan
// built. It reads files, so call it without holding c.mu, and before br is
// cleaned up. It returns nil when the build has no usable listing.
func loadListing(plan buildPlan, br *toolchain.BuildResult) *builtListing {
	if br == nil || br.ListingPath == "" || plan.DocID == "" {
		return nil
	}
	text := plan.Req.Source
	if text == "" {
		b, err := readCapped(plan.Req.SourcePath, maxListingBytes)
		if err != nil {
			return nil
		}
		text = string(b)
	}
	lst, err := readCapped(br.ListingPath, maxListingBytes)
	if err != nil {
		return nil
	}
	included := readIncludes(plan, text, plan.WorkDir)
	lines := toolchain.ParseListing(br.Assembler, string(lst), plan.DocID, text, included)
	if len(lines) == 0 {
		return nil
	}
	names := make([]string, len(included))
	for i := range included {
		included[i].Text = editorText(included[i].Text)
		names[i] = included[i].DocID
	}
	return &builtListing{
		docID: plan.DocID, text: editorText(text), lines: lines[plan.DocID],
		included: included, includedLines: lines, names: names,
		assembler: plan.Assembler, includePaths: plan.Req.IncludePaths, asmFlags: plan.Req.ExtraAsm,
		cached: map[string]bool{}, stale: map[string]string{},
	}
}

// readIncludes returns the files that src, the text plan was built from,
// includes. They are looked up and read on disk under root, the source root, as
// the assembler did, so unsaved tabs do not count. Files past maxListingBytes in
// total count as empty. Call it off the frame loop.
func readIncludes(plan buildPlan, src, root string) []lang.IncludedSource {
	if root == "" {
		return nil
	}
	dirs := slices.Concat(plan.Req.IncludePaths, flagIncludeDirs(plan.Assembler, plan.Req.ExtraAsm, root))
	left := maxListingBytes
	read := func(id string) string {
		text, err := readCapped(filepath.Join(root, filepath.FromSlash(id)), left)
		if err != nil {
			return ""
		}
		left -= len(text)
		return string(text)
	}
	isFile := func(id string) bool { return isWorkspaceFile(root, id) }
	return lang.IncludedSources(plan.DocID, src, string(plan.Assembler), dirs, isFile, read)
}

// readCapped reads the file at path, or fails when it is larger than limit.
func readCapped(path string, limit int) ([]byte, error) {
	if st, err := os.Stat(path); err != nil {
		return nil, err
	} else if st.Size() > int64(limit) {
		return nil, os.ErrInvalid
	}
	return os.ReadFile(path)
}
