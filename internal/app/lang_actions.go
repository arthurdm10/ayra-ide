package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"asm-ide/internal/lang"
	"asm-ide/internal/workspace"
)

const (
	maxSearchFiles      = 2000
	maxSearchFileBytes  = 2 << 20
	maxWorkspaceMatches = 500
)

// WorkspaceIndex builds an immutable symbol and include index across open tabs
// and readable on-disk assembly files in the active workspace.
func (c *Controller) WorkspaceIndex() *lang.WorkspaceIndex {
	c.mu.Lock()
	root := c.ws.Root()
	tree := c.ws.Tree()
	openTabs := c.ws.Tabs()
	c.mu.Unlock()

	files, allRelPaths := collectWorkspaceFiles(root, tree, openTabs, true)
	return lang.BuildWorkspaceIndex(files, allRelPaths)
}

// RevealLocation opens docID if needed, moves the editor reveal cursor to the
// 1-based (line, col) position, and signals a UI redraw.
func (c *Controller) RevealLocation(docID string, line, col int) {
	if docID == "" {
		return
	}
	c.showDocument(docID)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.reveal = Reveal{
		DocID: docID,
		Line:  max(line, 1),
		Col:   max(col, 1),
		Seq:   c.reveal.Seq + 1,
	}
	c.mu.Unlock()
	c.notify()
}

// GotoDefinition resolves the symbol or include path at runeOff in docID and
// reveals its destination. Returns true when a definition was found.
func (c *Controller) GotoDefinition(docID string, runeOff int) bool {
	idx := c.WorkspaceIndex()
	target, ok := idx.ResolveDefinition(docID, runeOff)
	if !ok {
		c.AppendLog("[nav] no definition found")
		c.notify()
		return false
	}
	c.RevealLocation(target.DocID, target.Line, target.Col)
	return true
}

// FindReferences resolves all definitions and references to the symbol at
// runeOff in docID, publishes them to StateSnapshot, and returns the count.
func (c *Controller) FindReferences(docID string, runeOff int) int {
	idx := c.WorkspaceIndex()
	sym, refs := idx.FindReferences(docID, runeOff)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0
	}
	c.refSymbol = sym
	c.references = refs
	c.refVersion++
	c.mu.Unlock()

	if sym == "" {
		c.AppendLog("[nav] no symbol at caret")
	} else {
		c.AppendLog(fmt.Sprintf("[nav] found %d reference(s) to %s", len(refs), sym))
	}
	c.notify()
	return len(refs)
}

// SearchWorkspace runs an asynchronous search across open tabs and safe on-disk
// workspace files. Canceling a prior search prevents stale results from
// overwriting newer ones.
func (c *Controller) SearchWorkspace(query string, opts lang.SearchOptions) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if c.searchCancel != nil {
		c.searchCancel()
		c.searchCancel = nil
	}
	c.searchGen++
	gen := c.searchGen
	c.searchQuery = query
	c.searchErr = ""
	c.searchTruncated = false
	if query == "" {
		c.searchResults = nil
		c.searchBusy = false
		c.mu.Unlock()
		c.notify()
		return
	}
	c.searchBusy = true
	c.searchResults = nil
	root := c.ws.Root()
	tree := c.ws.Tree()
	openTabs := c.ws.Tabs()
	ctx, cancel := context.WithCancel(c.baseCtx)
	c.searchCancel = cancel
	c.mu.Unlock()
	c.notify()

	c.wg.Go(func() {
		defer cancel()
		files, _ := collectWorkspaceFilesCtx(ctx, root, tree, openTabs, false)
		var (
			results   []lang.FileMatch
			truncated bool
			searchErr string
		)
		for docID, content := range files {
			if ctx.Err() != nil {
				return
			}
			matches, err := lang.FindMatches(content, query, opts)
			if err != nil {
				searchErr = err.Error()
				break
			}
			for _, m := range matches {
				results = append(results, lang.FileMatch{
					DocID:   docID,
					RelPath: docID,
					Match:   m,
				})
				if len(results) >= maxWorkspaceMatches {
					truncated = true
					break
				}
			}
			if truncated {
				break
			}
		}
		if ctx.Err() != nil {
			return
		}

		c.mu.Lock()
		if !c.closed && c.searchGen == gen {
			c.searchResults = results
			c.searchTruncated = truncated
			c.searchErr = searchErr
			c.searchBusy = false
			c.searchCancel = nil
		}
		c.mu.Unlock()
		c.notify()
	})
}

// ClearWorkspaceSearch cancels any in-flight search and clears stored results.
func (c *Controller) ClearWorkspaceSearch() {
	c.mu.Lock()
	if c.searchCancel != nil {
		c.searchCancel()
		c.searchCancel = nil
	}
	c.searchGen++
	c.searchQuery = ""
	c.searchResults = nil
	c.searchTruncated = false
	c.searchBusy = false
	c.searchErr = ""
	c.mu.Unlock()
	c.notify()
}

func collectWorkspaceFiles(root string, tree *workspace.FileNode, openTabs []workspace.Document, asmOnly bool) (files map[string]string, allRelPaths []string) {
	return collectWorkspaceFilesCtx(context.Background(), root, tree, openTabs, asmOnly)
}

func collectWorkspaceFilesCtx(ctx context.Context, root string, tree *workspace.FileNode, openTabs []workspace.Document, asmOnly bool) (files map[string]string, allRelPaths []string) {
	files = make(map[string]string, len(openTabs)+16)

	// Collect open tabs first so unsaved edits always win over disk contents.
	for _, tab := range openTabs {
		id := tab.ID
		if id == "" {
			continue
		}
		files[id] = tab.Content
		if tab.RelPath != "" {
			allRelPaths = append(allRelPaths, tab.RelPath)
		}
	}

	if root == "" || tree == nil {
		return files, allRelPaths
	}

	osRoot, err := os.OpenRoot(root)
	if err != nil {
		return files, allRelPaths
	}
	defer func() { _ = osRoot.Close() }()

	count := 0
	var walk func(n *workspace.FileNode)
	walk = func(n *workspace.FileNode) {
		if n == nil || count >= maxSearchFiles || ctx.Err() != nil {
			return
		}
		if n.IsDir {
			for _, child := range n.Children {
				walk(child)
			}
			return
		}
		rel := n.RelPath
		if rel == "" {
			return
		}
		allRelPaths = append(allRelPaths, rel)
		if _, alreadyOpen := files[rel]; alreadyOpen {
			return
		}
		if asmOnly && !isAsmSourcePath(rel) {
			return
		}
		if _, _, err := workspace.SafeJoin(root, rel); err != nil {
			return
		}
		f, err := osRoot.Open(rel)
		if err != nil {
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, maxSearchFileBytes+1))
		_ = f.Close()
		if err != nil || len(data) > maxSearchFileBytes {
			return
		}
		// Skip binary files containing NUL bytes.
		if bytes.IndexByte(data, 0) >= 0 {
			return
		}
		files[rel] = string(data)
		count++
	}
	walk(tree)
	return files, allRelPaths
}

func isAsmSourcePath(rel string) bool {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".s", ".asm", ".inc", ".mac", ".nasm", ".gas", ".def":
		return true
	}
	return false
}
