package app

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// includeSnapshot is what the include lines of a workspace meant before a file
// or folder was moved.
type includeSnapshot struct {
	root        string
	files       map[string]string
	includeDirs []string
	assembler   string
}

// includesBeforeMove reads the workspace from disk, since the index cache can be
// older than the files, with the open tabs over it. Call it off the frame loop.
func (c *Controller) includesBeforeMove() includeSnapshot {
	c.mu.Lock()
	s := includeSnapshot{
		root:        c.ws.Root(),
		includeDirs: slices.Clone(c.ws.Project().IncludePaths),
		assembler:   string(c.currentAssemblerLocked()),
	}
	tabs := c.ws.Tabs()
	c.mu.Unlock()
	if s.root == "" {
		return s
	}
	tree, err := workspace.ScanTree(s.root)
	if err != nil {
		return s // the rescan after the move reports it
	}
	s.files, _ = collectWorkspaceFilesCtx(c.baseCtx, s.root, tree, tabs, true)
	maps.DeleteFunc(s.files, func(id, _ string) bool { return !isAsmSourcePath(id) && !isScratchID(id) })
	return s
}

// followIncludes rewrites the include lines that the move from oldRel to newRel
// broke. Like RenameSymbol it opens every affected file as a tab, leaves it
// unsaved and writes nothing to disk. It works on the text the tabs have by now,
// so edits typed meanwhile are kept.
func (c *Controller) followIncludes(s includeSnapshot, oldRel, newRel string) {
	moved := func(p string) string {
		if workspace.IsAtOrUnder(p, oldRel) {
			return newRel + strings.TrimPrefix(p, oldRel)
		}
		return p
	}
	// Ask the disk and not the tree, which leaves out what a build finds: ignored
	// and linked folders, and everything past its size limit.
	known := make(map[string]bool)
	after := func(p string) bool {
		isFile, ok := known[p]
		if !ok {
			st, err := os.Stat(filepath.Join(s.root, filepath.FromSlash(p)))
			isFile = err == nil && st.Mode().IsRegular()
			known[p] = isFile
		}
		return isFile
	}
	before := func(p string) bool { return !workspace.IsAtOrUnder(p, newRel) && after(moved(p)) }
	// RenameFile may have replaced this one.
	delete(s.files, newRel)
	edits := lang.RelocateIncludes(s.files, s.includeDirs, s.assembler, before, after, moved)
	if len(edits) == 0 {
		return
	}

	c.mu.Lock()
	if c.closed || c.ws.Root() != s.root {
		c.mu.Unlock()
		return
	}
	prevActive := c.ws.ActiveID()
	var changed, logs []string
	count := 0
	for _, id := range slices.Sorted(maps.Keys(edits)) {
		for _, target := range slices.Sorted(maps.Keys(edits[id])) {
			if edits[id][target] == "" {
				logs = append(logs, fmt.Sprintf("[include] %s includes %s, which moved to a path that cannot be written in quotes; change it by hand", id, target))
			}
		}
		doc, open := c.ws.DocumentByID(id)
		if !open {
			var err error
			if doc, err = c.ws.OpenFile(id); err != nil {
				logs = append(logs, fmt.Sprintf("[include] the include lines of %s were not updated: %v", id, err))
				continue
			}
		}
		text, n := lang.RewriteIncludes(id, doc.Content, s.assembler, edits[id])
		if n == 0 {
			if !open {
				c.ws.CloseTab(id)
			}
			continue
		}
		c.replaceContentLocked(id, text)
		changed = append(changed, id)
		count += n
	}
	c.ws.SetActive(prevActive)
	c.mu.Unlock()

	if count > 0 {
		logs = append(logs, fmt.Sprintf("[include] updated %d include lines in %s; save the modified tabs to write them to disk", count, strings.Join(changed, ", ")))
	}
	c.AppendLog(logs...)
	c.notify()
}
