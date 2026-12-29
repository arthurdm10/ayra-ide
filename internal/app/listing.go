package app

import (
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
	moved         movedListing              // the latest edited text asked for
	seen          map[string]seenText       // by DocID, the texts old has compared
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
// was built, or another file of the build was changed and saved. An edit of a
// macro or a constant can change the bytes of any file. Includes are read from
// disk, so their unsaved edits change nothing elsewhere. Each text is compared
// once, not on every frame.
func (l *builtListing) old(shown string, tabs []workspace.Document) bool {
	old := false
	for i := range tabs {
		tab := &tabs[i]
		text, _, ok := l.builtOf(tab.ID)
		if !ok {
			continue
		}
		s, ok := l.seen[tab.ID]
		if !ok || s.content != tab.Content {
			if l.seen == nil {
				l.seen = map[string]seenText{}
			}
			s = seenText{content: tab.Content, old: editorText(tab.Content) != text}
			l.seen[tab.ID] = s
		}
		old = old || s.old && (tab.ID == shown || tab.ID == l.docID || !tab.Dirty)
	}
	return old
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

// builtOf returns the text document id was built with and the bytes of its
// lines, and whether the build read it at all.
func (l *builtListing) builtOf(id string) (string, map[int][]byte, bool) {
	if id == l.docID {
		return l.text, l.lines, true
	}
	for i := range l.included {
		if inc := &l.included[i]; inc.DocID == id {
			return inc.Text, l.includedLines[id], true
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
	for i := range included {
		included[i].Text = editorText(included[i].Text)
	}
	return &builtListing{docID: plan.DocID, text: editorText(text), lines: lines[plan.DocID], included: included, includedLines: lines}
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
