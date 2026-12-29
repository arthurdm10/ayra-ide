package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// maxMoveSourceBytes bounds the sources a move reads. The tree limits of the
// Explorer do not apply: a source past them is built all the same.
const maxMoveSourceBytes = 64 << 20

// maxMoveEntries bounds the files and folders a move visits to find them, so
// that renaming in a huge folder does not wait for all of it.
const maxMoveEntries = 200_000

// maxMoveNotes is how many sources that were not read, and how many lines whose
// file cannot be told, a move names one by one.
const maxMoveNotes = 10

// includeSnapshot is what the include lines of a workspace meant before a file
// or folder was moved.
type includeSnapshot struct {
	root        string
	files       map[string]string
	includeDirs []string
	flagDirs    []string
	assembler   string
	notes       []string // the sources that were not read
}

// includesBeforeMove reads the workspace from disk, since the index cache can be
// older than the files, with the open tabs over it. Call it off the frame loop.
func (c *Controller) includesBeforeMove() includeSnapshot {
	c.mu.Lock()
	proj, kind := c.ws.Project(), c.currentAssemblerLocked()
	s := includeSnapshot{
		root:        c.ws.Root(),
		includeDirs: slices.Clone(proj.IncludePaths),
		assembler:   string(kind),
	}
	tabs := c.ws.Tabs()
	c.mu.Unlock()
	if s.root == "" {
		return s
	}
	s.flagDirs = flagIncludeDirs(kind, proj.ExtraAsmFlags, s.root)
	s.files, s.notes = readSources(c.baseCtx, s.root, tabs, maxMoveSourceBytes, maxMoveEntries)
	return s
}

// readSources returns the assembly sources under root by workspace path, with
// the open tabs over them, and says what it did not read: at most limit bytes are
// taken from disk, and at most entries files and folders are visited. Folders that
// a workspace scan leaves out or does not follow are left out too.
func readSources(ctx context.Context, root string, tabs []workspace.Document, limit, entries int) (files map[string]string, notes []string) {
	files = make(map[string]string, len(tabs))
	for _, tab := range tabs {
		if isAsmSourcePath(tab.ID) || isScratchID(tab.ID) {
			files[tab.ID] = tab.Content
		}
	}
	unread := 0
	missed := func(id string, err error) {
		if unread++; unread <= maxMoveNotes {
			notes = append(notes, fmt.Sprintf("[include] %s was not checked for include lines: %v", id, err))
		}
	}
	osRoot, err := os.OpenRoot(root)
	if err != nil {
		missed(root, err)
		return files, notes
	}
	defer func() { _ = osRoot.Close() }()

	full := errors.New("too many bytes of source to read")
	_ = fs.WalkDir(osRoot.FS(), ".", func(id string, d fs.DirEntry, err error) error {
		entries--
		switch {
		case ctx.Err() != nil:
			return fs.SkipAll
		case entries < 0:
			notes = append(notes, "[include] too many files to look through; some sources were not checked for include lines")
			return fs.SkipAll
		case err != nil:
			missed(id, err)
			return nil
		case d.IsDir():
			if id != "." && workspace.IsIgnoredDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		case !isAsmSourcePath(id):
			return nil
		}
		if _, open := files[id]; open {
			return nil
		}
		// Not for a FIFO, which would block, nor for a link to a folder. A link
		// that leaves root fails here.
		st, err := osRoot.Stat(id)
		switch {
		// A broken link or one out of root, which the tree leaves out too.
		case err != nil && d.Type()&fs.ModeSymlink != 0:
			return nil
		case err != nil:
			missed(id, err)
			return nil
		case !st.Mode().IsRegular():
			return nil
		}
		if st.Size() > int64(limit) {
			missed(id, full)
			return nil
		}
		data, err := osRoot.ReadFile(id)
		if err != nil {
			missed(id, err)
			return nil
		}
		limit -= len(data)
		if !bytes.ContainsRune(data, 0) {
			files[id] = string(data)
		}
		return nil
	})
	if unread > maxMoveNotes {
		notes = append(notes, fmt.Sprintf("[include] %d more sources were not checked", unread-maxMoveNotes))
	}
	return files, notes
}

// flagIncludeDirs returns the folders that flags, the extra_asm_flags of the
// project at root, add to the include search of kind, relative to root as
// document IDs are. One outside root starts with "..".
func flagIncludeDirs(kind toolchain.Kind, flags []string, root string) []string {
	var dirs []string
	for _, dir := range toolchain.ExtraIncludeDirs(kind, flags, root) {
		if rel, err := filepath.Rel(root, dir); err == nil {
			dirs = append(dirs, filepath.ToSlash(rel))
		}
	}
	return dirs
}

// isWorkspaceFile reports whether the workspace path id, which can start with
// "..", is a regular file on disk.
func isWorkspaceFile(root, id string) bool {
	st, err := os.Stat(filepath.Join(root, filepath.FromSlash(id)))
	return err == nil && st.Mode().IsRegular()
}

// unrewritable names the include and incbin lines of s that RelocateIncludes
// does not see: those that name a moved file by its absolute path, and those
// whose file cannot be told at all, which every move reports.
func unrewritable(s includeSnapshot, moved func(string) string, after func(string) bool) []string {
	roots := []string{s.root}
	if resolved, err := filepath.EvalSymlinks(s.root); err == nil && resolved != s.root {
		roots = append(roots, resolved)
	}
	namesMoved := func(target string) bool {
		return filepath.IsAbs(target) && slices.ContainsFunc(roots, func(root string) bool {
			rel, err := filepath.Rel(root, target)
			id := filepath.ToSlash(rel)
			return err == nil && moved(id) != id && after(moved(id))
		})
	}
	var logs []string
	unnamed := 0
	for _, id := range slices.Sorted(maps.Keys(s.files)) {
		src := s.files[id]
		for _, ref := range slices.Concat(lang.ExtractIncludes(id, src, s.assembler), lang.ExtractIncbins(id, src, s.assembler)) {
			if namesMoved(ref.Target) {
				logs = append(logs, fmt.Sprintf("[include] %s:%d: %q names a moved file by its absolute path; change it by hand", moved(id), ref.Line, ref.Target))
			}
		}
		for _, d := range lang.UnnamedDirectives(id, src, s.assembler) {
			if unnamed++; unnamed <= maxMoveNotes {
				logs = append(logs, fmt.Sprintf("[include] %s:%d: could not be checked, the file name cannot be read from the line: %s", moved(id), d.Line, d.Text))
			}
		}
	}
	if unnamed > maxMoveNotes {
		logs = append(logs, fmt.Sprintf("[include] %d more lines could not be checked", unnamed-maxMoveNotes))
	}
	return logs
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
			isFile = isWorkspaceFile(s.root, p)
			known[p] = isFile
		}
		return isFile
	}
	before := func(p string) bool { return !workspace.IsAtOrUnder(p, newRel) && after(moved(p)) }
	// RenameFile may have replaced this one.
	delete(s.files, newRel)
	edits, skipped := lang.RelocateIncludes(s.files, s.includeDirs, s.flagDirs, s.assembler, before, after, moved)
	logs := slices.Concat(s.notes, unrewritable(s, moved, after))
	if len(edits) == 0 && len(skipped) == 0 && len(logs) == 0 {
		return
	}

	c.mu.Lock()
	if c.closed || c.ws.Root() != s.root {
		c.mu.Unlock()
		return
	}
	prevActive := c.ws.ActiveID()
	var changed []string
	count := 0
	for _, sk := range skipped {
		logs = append(logs, fmt.Sprintf("[include] %s:%d: %q was left as it is: %s; change it by hand", sk.Source, sk.Line, sk.Target, sk.Reason))
	}
	for _, id := range slices.Sorted(maps.Keys(edits)) {
		doc, open := c.ws.DocumentByID(id)
		if !open {
			var err error
			if doc, err = c.openTabLocked(id); err != nil {
				logs = append(logs, fmt.Sprintf("[include] the include lines of %s were not updated: %v", id, err))
				continue
			}
		}
		text, n := lang.RewriteIncludes(id, doc.Content, s.assembler, edits[id])
		if n == 0 {
			if !open {
				c.closeTabLocked(id)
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
