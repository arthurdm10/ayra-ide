package app

import (
	"fmt"
	"maps"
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
	paths       []string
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
	s.files, s.paths = collectWorkspaceFilesCtx(c.baseCtx, s.root, tree, tabs, true)
	return s
}

// followIncludes rewrites the include lines that the move from oldRel to newRel
// broke. Like RenameSymbol it opens every affected file as a tab, leaves it
// unsaved and writes nothing to disk. It works on the text the tabs have by now,
// so edits typed meanwhile are kept.
func (c *Controller) followIncludes(s includeSnapshot, oldRel, newRel string) {
	edits := lang.RelocateIncludes(s.files, s.paths, s.includeDirs, s.assembler, func(p string) string {
		if workspace.IsAtOrUnder(p, oldRel) {
			return newRel + strings.TrimPrefix(p, oldRel)
		}
		return p
	})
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
