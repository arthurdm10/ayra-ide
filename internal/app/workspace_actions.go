package app

import (
	"cmp"
	"errors"
	"fmt"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// CycleAssembler advances to the next available assembler backend, stopping
// any active debug session first. When the active tab is an unmodified scratch
// buffer in a syntax the new assembler cannot read, its title and content are
// updated to that assembler's starter template and DocVersion is incremented;
// blank or dirty scratch tabs and workspace files are left untouched. It returns the
// newly active assembler kind and true if the assembler changed, or the current
// kind and false when fewer than two assemblers are available or a background
// task is busy.
func (c *Controller) CycleAssembler() (toolchain.Kind, bool) {
	c.mu.Lock()
	if len(c.assemblerList) <= 1 || c.refuseBusyLocked() {
		cur := c.currentAssemblerLocked()
		c.mu.Unlock()
		c.notify()
		return cur, false
	}
	prev := c.currentAssemblerLocked()
	wasDebugging, dbg, br := c.stopDebugLocked()
	c.assemblerIdx = (c.assemblerIdx + 1) % len(c.assemblerList)
	next := c.assemblerList[c.assemblerIdx]
	if active, ok := c.ws.Active(); ok && active.Scratch && !active.Dirty && active.Content != "" && !sameSyntax(prev, next) {
		c.ws.CloseTab(active.ID)
		delete(c.scratchLibc, active.ID)
		c.ws.NewScratch(defaultScratchTitle(next), toolchain.DefaultSource(next))
		c.docVersion++
	}
	c.mu.Unlock()

	if wasDebugging && dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}

	c.AppendLog(fmt.Sprintf("Switched assembler to %s", strings.ToUpper(string(next))))
	return next, true
}

// SetAssembler selects kind when a backend for it is available, ending any
// debug session when the assembler changes.
func (c *Controller) SetAssembler(kind toolchain.Kind) bool {
	c.mu.Lock()
	if c.closed || c.backends[kind] == nil {
		c.mu.Unlock()
		return false
	}
	_, wasDebugging, dbg, br := c.switchAssemblerLocked(kind)
	c.mu.Unlock()

	if wasDebugging && dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}
	c.notify()
	return true
}

// OpenFolder asynchronously scans dir, loads any .ayra.json project config,
// switches to the project's assembler when available, opens the entry file (or
// first assembly file, falling back to a starter scratch tab), persists the
// session, and triggers a UI redraw. Blank paths or calls after Close are
// ignored.
//
// Opening a folder replaces every open tab, so when any tab has unsaved edits
// the folder is not opened; the request is held as Snapshot().Unsaved until
// ResolveUnsaved decides it.
func (c *Controller) OpenFolder(dir string) {
	if trimmed := strings.TrimSpace(dir); trimmed != "" {
		c.openFolder(pendingAction{kind: pendingOpenFolder, arg: trimmed}, false)
	}
}

// openFolder runs p, a pendingOpenFolder action.
func (c *Controller) openFolder(p pendingAction, force bool) {

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if !force && c.holdIfDirtyLocked(p) {
		c.mu.Unlock()
		c.notify()
		return
	}
	c.wsGen++
	gen := c.wsGen
	curAsm := c.currentAssemblerLocked()
	asmList := slices.Clone(c.assemblerList)

	c.wg.Go(func() {
		c.loadFolderAsync(gen, p, curAsm, asmList, force)
	})
	c.mu.Unlock()
}

// CloseFolder closes the open workspace folder and its tabs, ends any debug
// session, and leaves a starter scratch tab. The saved session is cleared too,
// so the next launch does not reopen the folder. With no folder open it does
// nothing.
//
// Like OpenFolder, it is held as Snapshot().Unsaved while any tab has unsaved
// edits.
func (c *Controller) CloseFolder() {
	c.closeFolder(false)
}

func (c *Controller) closeFolder(force bool) {
	c.lockForSwap(force, func() {})
	name := c.ws.Name()
	if c.closed || name == "" {
		c.mu.Unlock()
		return
	}
	if !force && c.holdIfDirtyLocked(pendingAction{kind: pendingCloseFolder}) {
		c.mu.Unlock()
		c.notify()
		return
	}
	c.wsGen++ // a folder scan still running must not land after the close
	asm := c.currentAssemblerLocked()
	mgr := workspace.NewManager()
	mgr.NewScratch(defaultScratchTitle(asm), toolchain.DefaultSource(asm))
	wasDebugging, dbg, br := c.stopDebugLocked()
	c.swapWorkspaceLocked(mgr, workspace.FolderScan{}, nil, nil, savedBreakpoints{})
	c.mu.Unlock()

	if wasDebugging && dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}

	c.persistSession()
	c.AppendLog(fmt.Sprintf("[workspace] closed %s", name))
}

// OpenPath asynchronously inspects path: directories are opened via folder
// scan, and regular files open their parent directory as the workspace while
// opening and focusing that file, unless it is in the open folder already. An ELF file goes to OpenBinary instead and
// opens no folder. Blank paths or calls after Close are ignored.
func (c *Controller) OpenPath(path string) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.wsGen++
	gen := c.wsGen
	root := c.ws.Root()
	curAsm := c.currentAssemblerLocked()
	asmList := slices.Clone(c.assemblerList)

	c.wg.Go(func() {
		info, err := os.Stat(trimmed)
		if err != nil {
			if c.setStatusIfWSGen(gen, statusErr, "Failed to open path") {
				c.AppendLog(fmt.Sprintf("[workspace] failed to open path: %v", err))
			}
			return
		}
		if c.isWSGenStale(gen) {
			return
		}
		if info.IsDir() {
			c.loadFolderAsync(gen, pendingAction{kind: pendingOpenFolder, arg: trimmed}, curAsm, asmList, false)
			return
		}
		if !info.Mode().IsRegular() {
			if c.setStatusIfWSGen(gen, statusErr, "Failed to open path") {
				c.AppendLog(fmt.Sprintf("[workspace] path %q is not a regular file or directory", trimmed))
			}
			return
		}
		absPath, err := filepath.Abs(filepath.Clean(trimmed))
		if err != nil {
			if c.setStatusIfWSGen(gen, statusErr, "Failed to open path") {
				c.AppendLog(fmt.Sprintf("[workspace] failed to resolve path: %v", err))
			}
			return
		}
		if resolved, evalErr := filepath.EvalSymlinks(absPath); evalErr == nil {
			absPath = resolved
		}
		if toolchain.IsELF(absPath) {
			c.OpenBinary(absPath)
			return
		}
		if rel, ok := workspace.RelInside(root, absPath); ok {
			if err := c.OpenFile(rel); err != nil {
				c.AppendLog(fmt.Sprintf("[workspace] failed to open file: %v", err))
			}
			return
		}
		c.loadFolderAsync(gen, openFileAction(absPath), curAsm, asmList, false)
	})
	c.mu.Unlock()
}

// RestoreSession asynchronously reads the configured session file and reopens
// the previously active workspace folder and tabs. When no session path is set
// or the saved folder no longer exists, the initial scratch tab is left intact.
func (c *Controller) RestoreSession() {
	c.mu.Lock()
	if c.closed || c.sessionPath == "" {
		c.mu.Unlock()
		return
	}
	c.wsGen++
	gen := c.wsGen
	sessionPath := c.sessionPath
	curAsm := c.currentAssemblerLocked()
	asmList := slices.Clone(c.assemblerList)

	c.wg.Go(func() {
		state, loadWarnings, err := workspace.LoadSession(sessionPath)
		if c.isWSGenStale(gen) {
			return
		}
		for _, w := range loadWarnings {
			c.AppendLog("[workspace] " + w)
		}
		if err != nil {
			c.AppendLog(fmt.Sprintf("[workspace] failed to load session: %v", err))
			return
		}
		if state.LastFolder == "" {
			return
		}

		scan, scanWarnings, err := workspace.ScanFolder(state.LastFolder)
		if c.isWSGenStale(gen) {
			return
		}
		if err != nil {
			c.AppendLog(fmt.Sprintf("[workspace] previous folder unavailable (%s): %v", state.LastFolder, err))
			return
		}

		targetAsm := resolveTargetAssembler(curAsm, asmList, scan.Project.Assembler)
		mgr := workspace.NewManager()
		mgr.ApplyFolderScan(scan)

		tabWarnings := mgr.RestoreTabs(state.OpenTabs, state.ActiveTab)
		mgr.RestoreFolds(state.Folds)
		warnings := slices.Concat(scanWarnings, tabWarnings)
		if len(mgr.Tabs()) == 0 {
			warnings = append(warnings, openInitialWorkspaceTab(mgr, scan, "", targetAsm)...)
		}

		diskFiles, diskPaths := collectDiskAsmFiles(scan.Root, scan.Tree)
		wsName := mgr.Name()
		var saved savedBreakpoints
		c.lockForSwap(false, func() { saved = c.readBreakpoints(scan.Root, mgr) })
		if c.closed || c.wsGen != gen || c.baseCtx.Err() != nil {
			c.mu.Unlock()
			return
		}
		// Edits typed while the session was loading must not be dropped.
		if c.holdIfDirtyLocked(pendingAction{kind: pendingOpenFolder, arg: state.LastFolder}) {
			c.mu.Unlock()
			c.notify()
			return
		}
		wasDebugging, dbg, br := c.stopDebugLocked()
		c.swapWorkspaceLocked(mgr, scan, diskFiles, diskPaths, saved)
		c.mu.Unlock()

		if wasDebugging && dbg != nil {
			dbg.Stop()
		}
		if br != nil {
			_ = br.Cleanup()
		}

		logLines := make([]string, 0, 1+len(warnings))
		logLines = append(logLines, fmt.Sprintf("[workspace] restored %s", wsName))
		for _, w := range slices.Concat(warnings, saved.warnings) {
			logLines = append(logLines, "[workspace] "+w)
		}
		c.AppendLog(logLines...)
	})
	c.mu.Unlock()
}

// applyDiskScanLocked stores a scan of the open folder. built is the listing
// there was when the scan began.
func (c *Controller) applyDiskScanLocked(built *builtListing, tree *workspace.FileNode, files map[string]string, paths []string) {
	c.ws.SetTree(tree)
	c.diskAsmFiles = files
	c.diskRelPaths = paths
	// A build that ended during the scan may have read a newer text than the
	// scan did, so the texts it noted as out of date can still be.
	if c.listing == built {
		c.listing.diskRead(files)
	}
}

// RefreshWorkspace asynchronously rescans the currently open workspace tree
// and reloads .ayra.json without replacing open tabs or bumping DocVersion.
// Calls made when no folder is open or after Close are ignored.
func (c *Controller) RefreshWorkspace() {
	c.mu.Lock()
	root := c.ws.Root()
	if c.closed || root == "" {
		c.mu.Unlock()
		return
	}
	gen := c.wsGen
	c.treeGen++
	treeGen := c.treeGen
	built := c.listing

	c.wg.Go(func() {
		tree, treeErr := workspace.ScanTree(root)
		proj, projWarnings, projErr := workspace.LoadProjectConfig(root)
		var (
			diskFiles map[string]string
			diskPaths []string
		)
		if treeErr == nil {
			diskFiles, diskPaths = collectDiskAsmFiles(root, tree)
		}

		c.mu.Lock()
		if c.closed || c.wsGen != gen || c.treeGen != treeGen || c.ws.Root() != root || c.baseCtx.Err() != nil {
			c.mu.Unlock()
			return
		}
		if treeErr == nil {
			c.applyDiskScanLocked(built, tree, diskFiles, diskPaths)
		}
		if projErr != nil { // keep the last settings, but not the permission to use AI
			broken := proj
			proj = c.ws.Project()
			proj.DisableAI, proj.Unreadable = broken.DisableAI, broken.Unreadable
		}
		c.ws.SetProject(proj)
		c.mu.Unlock()

		var logLines []string
		if treeErr != nil {
			logLines = append(logLines, fmt.Sprintf("[workspace] refresh tree failed: %v", treeErr))
		}
		if projErr != nil {
			logLines = append(logLines, fmt.Sprintf("[workspace] reload project config failed: %v", projErr))
		}
		for _, w := range projWarnings {
			logLines = append(logLines, "[workspace] "+w)
		}
		if len(logLines) > 0 {
			c.AppendLog(logLines...)
			return
		}
		c.notify()
	})
	c.mu.Unlock()
}

// OpenFile opens or focuses a workspace-relative file tab, increments
// DocVersion when the active tab changes, persists the session, and notifies
// the UI. An ELF file goes to OpenBinary instead of becoming a tab.
func (c *Controller) OpenFile(relPath string) error {
	c.mu.Lock()
	root := c.ws.Root()
	c.mu.Unlock()
	if abs, _, err := workspace.SafeJoin(root, relPath); err == nil && root != "" && toolchain.IsELF(abs) {
		c.OpenBinary(abs)
		return nil
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	prevActive := c.ws.ActiveID()
	doc, err := c.openTabLocked(relPath)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if doc.ID != prevActive {
		c.docVersion++
	}
	c.mu.Unlock()

	c.persistSession()
	c.notify()
	return nil
}

// SelectTab switches the active editor tab to id and reports whether the tab
// exists. When the active tab changes, DocVersion is incremented, session
// state is persisted, and a redraw is triggered.
func (c *Controller) SelectTab(id string) bool {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	prevActive := c.ws.ActiveID()
	if !c.ws.SetActive(id) {
		c.mu.Unlock()
		return false
	}
	changed := prevActive != id
	if changed {
		c.docVersion++
	}
	c.mu.Unlock()

	if changed {
		c.persistSession()
		c.notify()
	}
	return true
}

// CloseTab closes tab id and reports whether it was closed. Closing the
// last tab leaves none open, so Snapshot().ActiveTabID is then empty.
//
// A tab with unsaved edits is not closed: CloseTab returns false and the
// request is held as Snapshot().Unsaved until ResolveUnsaved decides it.
func (c *Controller) CloseTab(id string) bool {
	return c.closeTab(id, false)
}

func (c *Controller) closeTab(id string, force bool) bool {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	if !force && c.holdIfDirtyLocked(pendingAction{kind: pendingCloseTab, arg: id}) {
		c.mu.Unlock()
		c.notify()
		return false
	}
	prevActive := c.ws.ActiveID()
	if !c.closeTabLocked(id) {
		c.mu.Unlock()
		return false
	}
	delete(c.scratchLibc, id)
	if c.ws.ActiveID() != prevActive {
		c.docVersion++
	}
	c.mu.Unlock()

	c.persistSession()
	c.notify()
	return true
}

// NewScratchTab creates and activates a new in-memory scratch tab initialized
// from templateID, or a blank one without a name when templateID is empty or
// unrecognized. When the active assembler cannot read
// the template's syntax, the template's own assembler becomes active if it is
// available, which ends any debug session.
func (c *Controller) NewScratchTab(templateID string) workspace.Document {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return workspace.Document{}
	}

	var (
		title        string
		src          string
		linkLibc     bool
		wasDebugging bool
		dbg          debug.Engine
		br           *toolchain.BuildResult
	)
	if tpl, ok := toolchain.TemplateByID(strings.TrimSpace(templateID)); ok {
		title = cmp.Or(tpl.DefaultFile, defaultScratchTitle(tpl.Kind))
		src = tpl.Source
		linkLibc = tpl.LinkLibc
		if tpl.Kind != "" && !sameSyntax(tpl.Kind, c.currentAssemblerLocked()) {
			_, wasDebugging, dbg, br = c.switchAssemblerLocked(tpl.Kind)
		}
	}

	doc := c.ws.NewScratch(title, src)
	if linkLibc {
		c.scratchLibc[doc.ID] = true
	}
	c.docVersion++
	c.mu.Unlock()

	if wasDebugging && dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}

	c.notify()
	return doc
}

func templateSource(templateID string) string {
	tpl, _ := toolchain.TemplateByID(strings.TrimSpace(templateID))
	return tpl.Source
}

// openFileAction opens the folder of the file at path, and the file in it.
func openFileAction(path string) pendingAction {
	return pendingAction{kind: pendingOpenFolder, arg: filepath.Dir(path), focus: filepath.Base(path)}
}

// CreateFileAt is CreateFile for the absolute path the user chose. A file outside
// the open folder is written, and its folder opened as OpenFolder does.
func (c *Controller) CreateFileAt(path, templateID string) error {
	root, err := c.openRoot()
	if err != nil {
		return err
	}
	if rel, ok := workspace.RelInside(root, path); ok {
		return c.CreateFile(rel, templateID)
	}
	if err := workspace.WriteFile(path, templateSource(templateID)); err != nil {
		return err
	}
	c.AppendLog(fmt.Sprintf("[workspace] created %s", path))
	c.openFolder(openFileAction(path), false)
	return nil
}

// SaveAsFile is SaveAs for the absolute path the user chose. A file outside the
// open folder is written, and its folder opened as OpenFolder does; if the user
// then keeps the current folder, the tab stays as it was and the file is a copy.
func (c *Controller) SaveAsFile(id, path string) error {
	root, err := c.openRoot()
	if err != nil {
		return err
	}
	if rel, ok := workspace.RelInside(root, path); ok {
		return c.SaveAs(id, rel)
	}
	c.mu.Lock()
	doc, ok := c.ws.DocumentByID(id)
	c.mu.Unlock()
	if !ok {
		return fmt.Errorf("save as %q: %w", path, workspace.ErrDocumentNotFound)
	}
	if err := workspace.WriteFile(path, doc.Content); err != nil {
		return err
	}
	c.AppendLog(fmt.Sprintf("[workspace] saved %s as %s", doc.Title, path))
	p := openFileAction(path)
	p.savedID, p.savedContent = id, doc.Content
	c.openFolder(p, false)
	return nil
}

func (c *Controller) openRoot() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return "", errControllerClosed
	}
	return c.ws.Root(), nil
}

// CreateFile creates a new workspace file at relPath, optionally seeded with
// the built-in template matching templateID, activates its tab, bumps
// DocVersion, persists session state, and logs the creation.
func (c *Controller) CreateFile(relPath, templateID string) error {
	content := templateSource(templateID)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	before := c.ws.Tabs()
	doc, err := c.ws.CreateFile(relPath, content)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if i := slices.IndexFunc(before, func(d workspace.Document) bool { return d.ID == doc.ID }); i >= 0 {
		c.linesReloadedLocked(doc.ID, before[i].Content, content)
	} else {
		c.linesReopenedLocked(doc)
	}
	c.setDiskCacheLocked(doc, content)
	c.treeGen++
	c.docVersion++
	c.mu.Unlock()

	c.persistSession()
	c.AppendLog(fmt.Sprintf("[workspace] created %s", doc.RelPath))
	return nil
}

// retargetDocLocked moves per-document coordinator references (breakpoints, trace,
// stop history, coverage, debug session paths, diagnostics, listing, and any
// pending reveal or run-through target) from oldID to newID.
func (c *Controller) retargetDocLocked(oldID, newID string) {
	if oldID == "" || oldID == newID {
		return
	}
	if set, ok := c.breakpoints[oldID]; ok {
		delete(c.breakpoints, oldID)
		c.breakpoints[newID] = set
		c.saveBreakpointsSoonLocked()
	}
	if removed, ok := c.removedBPs[oldID]; ok {
		delete(c.removedBPs, oldID)
		c.removedBPs[newID] = removed
	}
	delete(c.builtLines, newID) // of the file that was replaced, if any
	if lines, ok := c.builtLines[oldID]; ok {
		delete(c.builtLines, oldID)
		c.builtLines[newID] = lines
	}
	delete(c.closedTexts, newID)
	if text, ok := c.closedTexts[oldID]; ok {
		delete(c.closedTexts, oldID)
		c.closedTexts[newID] = text
	}
	if c.debugBuiltID == oldID {
		c.debugBuiltID = newID
	}
	if c.trace.Spec.DocID == oldID {
		c.trace.Spec.DocID = newID
	}
	if c.stopDocID == oldID {
		c.stopDocID = newID
	}
	c.history.retarget(oldID, newID)
	c.coverage.retarget(oldID, newID)
	if c.listing != nil {
		c.listing.retarget(oldID, newID)
	}
	if c.through != nil && c.through.docID == oldID {
		c.through.docID = newID
	}
	diagsChanged := false
	for i := range c.diags {
		if c.diags[i].DocID == oldID {
			c.diags[i].DocID = newID
			diagsChanged = true
		}
	}
	if diagsChanged {
		c.diagVersion++
	}
	if c.reveal.DocID == oldID {
		c.reveal.DocID = newID
	}
}

// RenameFile renames a regular workspace file from oldRel to newRel, updates
// open tab metadata in place, moves the file's breakpoints, debug-session, and
// diagnostic references to the new name, bumps DocVersion, persists session
// state, and logs the rename. The paths in .ayra.json and the include lines of
// the sources follow as in RenameEntry. Call it off the frame loop, as soon as
// the user has chosen newRel: a file that is there by now is replaced, since the
// file dialog has asked, and one that appears later is workspace.ErrExists.
func (c *Controller) RenameFile(oldRel, newRel string) error {
	openRoot, err := c.openRoot()
	if err != nil {
		return err
	}
	replace := false
	if abs, _, err := workspace.SafeJoin(openRoot, newRel); err == nil {
		_, err = os.Lstat(abs)
		replace = err == nil
	}
	includes := c.includesBeforeMove()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	root := c.ws.Root()
	_, oldID, _ := workspace.SafeJoin(root, oldRel)
	doc, err := c.ws.RenameFile(oldRel, newRel, replace)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	c.recordMoveLocked(oldID, doc.ID)
	c.retargetDocLocked(oldID, doc.ID)
	c.retargetResultsLocked(oldID, doc.ID)
	c.setDiskCacheOnRenameLocked(oldID, doc)
	projectDirty := c.projectDirtyLocked()
	c.treeGen++
	c.docVersion++
	c.mu.Unlock()

	if doc.ID != oldID {
		c.followProjectPaths(root, oldID, doc.ID, projectDirty)
	}
	c.followIncludes(includes, oldID, doc.ID)
	c.entriesChanged(fmt.Sprintf("renamed %s -> %s", strings.TrimSpace(oldRel), doc.RelPath))
	return nil
}

// SaveAs writes open tab id atomically to the workspace-relative file at
// relPath, retargets breakpoints, debug-session state, and diagnostics to the
// new document ID, persists the session, and logs the save.
func (c *Controller) SaveAs(id, relPath string) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	oldTitle := id
	prev, ok := c.ws.DocumentByID(id)
	if ok && prev.Title != "" {
		oldTitle = prev.Title
	}
	doc, err := c.ws.SaveAs(id, relPath)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	// The saved file stays on disk, so the includes of the last build still
	// name it.
	var included []string
	if c.listing != nil && !prev.Scratch {
		included = slices.Clone(c.listing.names)
	}
	c.retargetDocLocked(id, doc.ID)
	if included != nil {
		c.listing.names = included
	}
	if prev.Scratch { // a file stays where it was, with what was found in it
		c.retargetResultsLocked(id, doc.ID)
	}
	c.setDiskCacheOnSaveAsLocked(id, doc)
	if !prev.Scratch && !prev.Deleted && id != doc.ID {
		c.setDiskCacheLocked(prev, prev.SavedContent)
	}
	delete(c.scratchLibc, id)
	c.treeGen++
	c.docVersion++
	c.mu.Unlock()

	c.persistSession()
	c.AppendLog(fmt.Sprintf("[workspace] saved %s as %s", oldTitle, doc.RelPath))
	return nil
}

// SaveTab atomically writes open workspace tab id to disk, clears its Dirty flag,
// and logs the save. The UI passes the tab its editor shows, as for
// UpdateTabContent; the active tab stays as it is. A tab that is no longer open
// fails with workspace.ErrDocumentNotFound and a scratch tab with
// workspace.ErrScratchDocument. When the file changed on disk while the tab had
// unsaved edits, SaveTab holds a disk-conflict prompt (Snapshot().Unsaved with
// Conflict=true) and returns nil.
func (c *Controller) SaveTab(id string) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	doc, ok := c.ws.DocumentByID(id)
	if !ok {
		c.mu.Unlock()
		return workspace.ErrDocumentNotFound
	}
	if err := c.ws.SaveDocument(id); err != nil {
		if errors.Is(err, workspace.ErrDiskConflict) {
			c.pending = &pendingAction{kind: pendingDiskConflict, arg: id}
			c.mu.Unlock()
			c.notify()
			return nil
		}
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()

	c.AppendLog(fmt.Sprintf("[workspace] saved %s", doc.RelPath))
	return nil
}

// CheckDisk polls every open workspace tab for external changes or deletion,
// running filesystem I/O outside c.mu so slow mounts cannot stall UI frames,
// reloading clean tabs, marking conflicted/deleted tabs, bumping DocVersion
// only when the active tab reloaded, and logging each event to the Console.
func (c *Controller) CheckDisk() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	gen := c.wsGen
	root, targets := c.ws.DiskTargets()
	c.mu.Unlock()

	if root == "" || len(targets) == 0 {
		return
	}
	probes := workspace.ProbeDisk(root, targets)
	if len(probes) == 0 {
		return
	}

	c.mu.Lock()
	if c.closed || c.wsGen != gen || c.ws.Root() != root {
		c.mu.Unlock()
		return
	}
	before := c.ws.Tabs()
	changes := c.ws.ApplyDiskProbes(probes)
	if len(changes) == 0 {
		c.mu.Unlock()
		return
	}
	activeID := c.ws.ActiveID()
	lines := make([]string, 0, len(changes))
	for _, ch := range changes {
		switch ch.Kind {
		case workspace.DiskReloaded:
			if i := slices.IndexFunc(before, func(d workspace.Document) bool { return d.ID == ch.ID }); i >= 0 {
				after, _ := c.ws.DocumentByID(ch.ID)
				c.linesReloadedLocked(ch.ID, before[i].Content, after.Content)
			}
			if ch.ID == activeID {
				c.docVersion++
			}
			lines = append(lines, fmt.Sprintf("[workspace] reloaded %s (changed on disk)", ch.RelPath))
		case workspace.DiskConflict:
			lines = append(lines, fmt.Sprintf("[workspace] %s changed on disk; your unsaved edits are kept", ch.RelPath))
		case workspace.DiskDeleted:
			c.dropDiskCacheLocked(ch.ID)
			lines = append(lines, fmt.Sprintf("[workspace] %s was deleted on disk; save to recreate it", ch.RelPath))
		case workspace.DiskRestored:
			lines = append(lines, fmt.Sprintf("[workspace] %s is back on disk", ch.RelPath))
		}
	}
	c.mu.Unlock()

	c.AppendLog(lines...)
}

// WatchDisk starts a background ticker that calls CheckDisk every interval
// until Close cancels the controller context. Calling it more than once or
// with a non-positive interval is a no-op.
func (c *Controller) WatchDisk(interval time.Duration) {
	if interval <= 0 {
		return
	}
	c.mu.Lock()
	if c.closed || c.watchingDisk {
		c.mu.Unlock()
		return
	}
	c.watchingDisk = true
	baseCtx := c.baseCtx
	c.wg.Go(func() {
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-baseCtx.Done():
				return
			case <-tick.C:
				c.CheckDisk()
			}
		}
	})
	c.mu.Unlock()
}

// UpdateTabContent records live editor edits for tab id without incrementing
// DocVersion (so the editor does not reload or lose cursor position). The UI
// passes the tab its editor was loaded with: a debugger stop can switch the
// active tab between the UI's snapshot and this call, and the text belongs to
// the loaded tab, not the new one. Tabs that are no longer open are ignored.
// A UI redraw is signaled only when the tab's Dirty state flips.
func (c *Controller) UpdateTabContent(id, content string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	doc, ok := c.ws.DocumentByID(id)
	if !ok {
		c.mu.Unlock()
		return
	}
	wasDirty := doc.Dirty
	c.ws.UpdateContent(id, content)
	c.linesEditedLocked(id, doc.Content, content)
	updated, _ := c.ws.DocumentByID(id)
	dirtyFlipped := updated.Dirty != wasDirty
	c.mu.Unlock()

	if dirtyFlipped {
		c.notify()
	}
}

// TabContent returns the text of open tab id, which need not be the active one;
// ok is false once the tab is closed.
func (c *Controller) TabContent(id string) (content string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	doc, ok := c.ws.DocumentByID(id)
	return doc.Content, ok
}

// SetFolds records what the editor has folded in tab id, for when the tab is
// shown again and for the next session. The session file is written with the
// next change of tabs or when the controller closes, not on every fold. The
// caller must not change folds afterwards.
func (c *Controller) SetFolds(id string, folds []workspace.Fold) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed && c.ws.SetFolds(id, folds) {
		c.foldsUnsaved = true
	}
}

// Folds returns what was last folded in tab id. The caller must not change it.
func (c *Controller) Folds(id string) []workspace.Fold {
	c.mu.Lock()
	defer c.mu.Unlock()
	doc, _ := c.ws.DocumentByID(id)
	return doc.Folds
}

// swapWorkspaceLocked replaces the open workspace and clears state tied to
// the previous folder's document IDs. saved has the breakpoints of the new folder;
// lock with lockForSwap, or changes to those of the old one are lost.
func (c *Controller) swapWorkspaceLocked(mgr *workspace.Manager, scan workspace.FolderScan, files map[string]string, paths []string, saved savedBreakpoints) {
	oldRoot := c.ws.Root()
	c.ws = mgr
	c.wsSeq++
	c.lastRename = nil
	c.diskAsmFiles = files
	c.diskRelPaths = paths
	c.resetLangStateLocked()
	clear(c.scratchLibc)
	clear(c.removedBPs)
	clear(c.breakpoints) // IDs name documents of the replaced workspace
	maps.Copy(c.breakpoints, saved.lines)
	c.bpPath, c.bpSavedVersion, c.bpOnDisk = saved.path, c.bpVersion, saved.state
	c.builtLines = nil
	c.closedTexts = saved.texts
	c.values = saved.values
	c.trace = TraceState{}
	c.listing = nil
	c.diags = nil
	c.diagCursor = -1
	c.diagVersion++
	c.tests = nil
	if c.testCancel != nil {
		c.testCancel() // the results would count for the new workspace
	}
	if scan.Project.Assembler != "" {
		if idx := slices.Index(c.assemblerList, toolchain.Kind(scan.Project.Assembler)); idx >= 0 {
			c.assemblerIdx = idx
		}
	}
	if !c.busy && c.debugState == DebugIdle {
		c.statusKind = statusIdle
		c.statusText = "Ready"
	}
	c.treeGen++
	c.docVersion++
	c.recordReturnToLocked(oldRoot, mgr.Root())
	c.attachLessonLocked()
}

// loadFolderAsync scans dir and swaps it in as the workspace. Unless force is
// set, the swap is held as an UnsavedPrompt when a tab became dirty while the
// scan was running, since replacing the workspace drops every open tab.
func (c *Controller) loadFolderAsync(gen uint64, p pendingAction, curAsm toolchain.Kind, asmList []toolchain.Kind, force bool) {
	scan, warnings, err := workspace.ScanFolder(p.arg)
	if err != nil {
		if c.setStatusIfWSGen(gen, statusErr, "Failed to open folder") {
			c.AppendLog(fmt.Sprintf("[workspace] failed to open folder: %v", err))
		}
		return
	}
	if c.isWSGenStale(gen) {
		return
	}

	targetAsm := resolveTargetAssembler(curAsm, asmList, scan.Project.Assembler)
	mgr := workspace.NewManager()
	mgr.ApplyFolderScan(scan)
	warnings = append(warnings, openInitialWorkspaceTab(mgr, scan, p.focus, targetAsm)...)

	diskFiles, diskPaths := collectDiskAsmFiles(scan.Root, scan.Tree)
	wsName := mgr.Name()
	var saved savedBreakpoints
	discard := force || p.savedID != ""
	c.lockForSwap(discard, func() { saved = c.readBreakpoints(scan.Root, mgr) })
	// keepTabs writes the editor's lines again when the tabs stay after all.
	keepTabs := func() {
		if discard && c.unsavedBreakpointsLocked() {
			c.saveBreakpointsSoonLocked()
		}
	}
	if c.closed || c.wsGen != gen || c.baseCtx.Err() != nil {
		keepTabs()
		c.mu.Unlock()
		return
	}
	if !force && c.holdIfDirtyLocked(p) {
		keepTabs()
		c.mu.Unlock()
		c.notify()
		return
	}
	wasDebugging, dbg, br := c.stopDebugLocked()
	c.swapWorkspaceLocked(mgr, scan, diskFiles, diskPaths, saved)
	c.mu.Unlock()

	if wasDebugging && dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}

	c.persistSession()

	logLines := make([]string, 0, 1+len(warnings))
	logLines = append(logLines, fmt.Sprintf("[workspace] opened %s", wsName))
	for _, w := range slices.Concat(warnings, saved.warnings) {
		logLines = append(logLines, "[workspace] "+w)
	}
	c.AppendLog(logLines...)
}

func (c *Controller) persistSession() {
	c.sessionMu.Lock()

	c.mu.Lock()
	if c.closed || c.sessionPath == "" {
		c.mu.Unlock()
		c.sessionMu.Unlock()
		return
	}
	path := c.sessionPath
	state := c.ws.SessionState()
	c.foldsUnsaved = false
	c.mu.Unlock()

	err := workspace.SaveSession(path, state)
	c.sessionMu.Unlock()

	if err != nil {
		c.AppendLog(fmt.Sprintf("[workspace] failed to save session: %v", err))
	}
}

func (c *Controller) switchAssemblerLocked(kind toolchain.Kind) (bool, bool, debug.Engine, *toolchain.BuildResult) {
	idx := slices.Index(c.assemblerList, kind)
	if idx < 0 || idx == c.assemblerIdx {
		return false, false, nil, nil
	}
	wasDebugging, dbg, br := c.stopDebugLocked()
	c.assemblerIdx = idx
	return true, wasDebugging, dbg, br
}

func (c *Controller) setStatusIfWSGen(gen uint64, kind, msg string) bool {
	c.mu.Lock()
	if c.closed || c.wsGen != gen || c.baseCtx.Err() != nil {
		c.mu.Unlock()
		return false
	}
	c.statusKind = kind
	c.statusText = msg
	c.mu.Unlock()
	c.notify()
	return true
}

func (c *Controller) isWSGenStale(gen uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed || c.wsGen != gen || c.baseCtx.Err() != nil
}

// sameSyntax reports whether a source written for one of a and b suits the
// other, as with GAS and Clang.
func sameSyntax(a, b toolchain.Kind) bool {
	return lang.UsesGASSyntax(string(a)) == lang.UsesGASSyntax(string(b))
}

func defaultScratchTitle(kind toolchain.Kind) string {
	if kind == toolchain.KindNASM {
		return "main.asm"
	}
	return "main.s"
}

func resolveTargetAssembler(cur toolchain.Kind, asmList []toolchain.Kind, projectAsm string) toolchain.Kind {
	if projectAsm != "" {
		candidate := toolchain.Kind(projectAsm)
		if slices.Contains(asmList, candidate) {
			return candidate
		}
	}
	return cur
}

func openInitialWorkspaceTab(mgr *workspace.Manager, scan workspace.FolderScan, focusRel string, targetAsm toolchain.Kind) []string {
	var warnings []string
	if focusRel != "" {
		if _, err := mgr.OpenFile(focusRel); err != nil {
			warnings = append(warnings, fmt.Sprintf("could not open %q: %v", focusRel, err))
		}
	} else if scan.Project.EntryFile != "" {
		if _, err := mgr.OpenFile(scan.Project.EntryFile); err != nil {
			warnings = append(warnings, fmt.Sprintf("could not open entry_file %q: %v", scan.Project.EntryFile, err))
		}
	}

	if len(mgr.Tabs()) == 0 {
		if first := firstAssemblyFile(scan.Tree); first != "" {
			if _, err := mgr.OpenFile(first); err != nil {
				warnings = append(warnings, fmt.Sprintf("could not open %q: %v", first, err))
			}
		}
	}

	if len(mgr.Tabs()) == 0 {
		mgr.NewScratch(defaultScratchTitle(targetAsm), toolchain.DefaultSource(targetAsm))
	}
	return warnings
}

func firstAssemblyFile(root *workspace.FileNode) string {
	if found := findAssemblyFile(root, false); found != "" {
		return found
	}
	return findAssemblyFile(root, true)
}

func findAssemblyFile(node *workspace.FileNode, allowInclude bool) string {
	if node == nil {
		return ""
	}
	if !node.IsDir {
		if !node.IsAsm {
			return ""
		}
		if !allowInclude && strings.EqualFold(filepath.Ext(node.RelPath), ".inc") {
			return ""
		}
		return node.RelPath
	}
	for _, child := range node.Children {
		if found := findAssemblyFile(child, allowInclude); found != "" {
			return found
		}
	}
	return ""
}
