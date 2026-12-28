package workspace

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const maxDocumentBytes = 4 << 20 // 4 MiB safety cap for opened editor documents

var (
	// ErrScratchDocument reports an attempt to save an in-memory scratch tab
	// that is not backed by a workspace file path.
	ErrScratchDocument = errors.New("cannot save scratch document without a file path")

	// ErrNoWorkspace reports an operation that requires an open workspace folder.
	ErrNoWorkspace = errors.New("no workspace folder is open")

	// ErrDocumentNotFound reports that no open document tab matches the requested ID.
	ErrDocumentNotFound = errors.New("document tab not found")

	// ErrDiskConflict reports that SaveDocument refused to overwrite a file
	// that changed on disk while its tab had unsaved edits.
	ErrDiskConflict = errors.New("file changed on disk")

	// ErrUnsavedTarget reports a refusal to replace a file whose own tab has
	// unsaved edits.
	ErrUnsavedTarget = errors.New("that file is open with unsaved edits; save or close its tab first")
)

type diskStamp struct {
	mod   time.Time
	size  int64
	valid bool
}

func (s diskStamp) matches(st os.FileInfo) bool {
	return s.valid && st.Size() == s.size && st.ModTime().Equal(s.mod)
}

func (s diskStamp) equal(other diskStamp) bool {
	return s.valid == other.valid && s.size == other.size && s.mod.Equal(other.mod)
}

func statDiskStamp(absPath string) diskStamp {
	st, err := os.Stat(absPath)
	if err != nil {
		return diskStamp{}
	}
	return diskStamp{mod: st.ModTime(), size: st.Size(), valid: true}
}

// DiskTarget captures the metadata needed to probe one open file tab on disk
// without holding the coordinator lock.
type DiskTarget struct {
	ID      string
	RelPath string
	Deleted bool
	stamp   diskStamp
}

// DiskProbe holds the result of probing one open file tab on disk via ProbeDisk.
type DiskProbe struct {
	ID          string
	prevStamp   diskStamp
	prevDeleted bool
	missing     bool
	tooLarge    bool
	content     string
	stamp       diskStamp
	checked     bool
}

// DiskChangeKind classifies an external filesystem change detected by CheckDisk.
type DiskChangeKind uint8

// External disk change kinds.
const (
	DiskReloaded DiskChangeKind = iota + 1 // clean tab took the new disk text
	DiskConflict                           // dirty tab; disk text not loaded
	DiskDeleted                            // file disappeared from disk
	DiskRestored                           // deleted file reappeared with the saved text
)

// DiskChange describes one external change observed for an open document tab.
type DiskChange struct {
	ID      string
	RelPath string
	Kind    DiskChangeKind
}

// Document represents an open editor tab backed either by a workspace file
// or an in-memory scratch buffer.
type Document struct {
	ID           string // normalized forward-slash RelPath for workspace files, or "scratch:<n>"
	Title        string // display filename (e.g. "main.s")
	RelPath      string // workspace-relative forward-slash path (empty for scratch)
	AbsPath      string // absolute on-disk path (empty for scratch)
	Content      string
	SavedContent string
	Dirty        bool
	Scratch      bool
	Deleted      bool   // the file is gone from disk; the tab keeps its text and counts as dirty
	Conflict     bool   // the file changed on disk while the tab had unsaved edits
	Folds        []Fold // what the editor has folded; replaced as a whole, never changed in place
	stamp        diskStamp
}

// Fold is a folded part of a document. Text is what its first line, which stays
// visible, said when it was folded: a file can change while no editor has it
// open, and then Line alone would fold something else.
type Fold struct {
	Line int    `json:"line"` // 1-based
	Text string `json:"text"` // without surrounding space
}

// Clone returns a copy of d. Document contains only value fields, so returning
// a value copy isolates callers from manager-owned tab state.
func (d Document) Clone() Document {
	return d
}

// Manager holds the open workspace folder, project configuration, cached
// directory tree, and open editor document tabs.
//
// Manager is not concurrently safe on its own; external synchronization is
// owned by the application coordinator.
type Manager struct {
	root        string
	project     ProjectConfig
	tree        *FileNode
	tabs        []Document
	activeID    string
	nextScratch int
}

// NewManager returns an empty workspace Manager with no open folder or tabs.
func NewManager() *Manager {
	return &Manager{}
}

// Root returns the canonical path of the open workspace folder, or "" when no
// workspace is open.
func (m *Manager) Root() string {
	return m.root
}

// Name returns the display basename of the open workspace folder, or "" when
// no workspace is open.
func (m *Manager) Name() string {
	if m.root == "" {
		return ""
	}
	return filepath.Base(m.root)
}

// Project returns a deep copy of the active workspace project configuration.
func (m *Manager) Project() ProjectConfig {
	return m.project.Clone()
}

// SetProject replaces the workspace project configuration with a copy of cfg.
func (m *Manager) SetProject(cfg ProjectConfig) {
	m.project = cfg.Clone()
}

// Tree returns a deep copy of the cached workspace directory tree, or nil when
// no workspace has been scanned.
func (m *Manager) Tree() *FileNode {
	return m.tree.Clone()
}

// SetTree replaces the cached workspace directory tree with a deep copy of tree.
func (m *Manager) SetTree(tree *FileNode) {
	m.tree = tree.Clone()
}

// Tabs returns a fresh slice containing copies of all open document tabs in
// display order.
func (m *Manager) Tabs() []Document {
	if len(m.tabs) == 0 {
		return nil
	}
	out := make([]Document, len(m.tabs))
	for i, tab := range m.tabs {
		out[i] = tab.Clone()
	}
	return out
}

// Active returns a copy of the currently active document tab, or false when no
// tab is active.
func (m *Manager) Active() (Document, bool) {
	if m.activeID == "" {
		return Document{}, false
	}
	return m.DocumentByID(m.activeID)
}

// ActiveID returns the ID of the currently active document tab, or "" when no
// tab is active.
func (m *Manager) ActiveID() string {
	return m.activeID
}

// DocumentByID returns a copy of the open document tab with the given ID, or
// false when no such tab is open.
func (m *Manager) DocumentByID(id string) (Document, bool) {
	idx := m.indexByID(id)
	if idx < 0 {
		return Document{}, false
	}
	return m.tabs[idx].Clone(), true
}

// FolderScan holds the result of canonicalizing and scanning a workspace
// directory off-lock so callers can commit it atomically via ApplyFolderScan.
type FolderScan struct {
	Root    string
	Project ProjectConfig
	Tree    *FileNode
}

// ScanFolder canonicalizes root, verifies it is a directory, loads its
// .ayra.json project configuration, and scans its directory tree.
//
// Non-fatal project configuration issues are returned as warnings alongside a
// valid FolderScan so opening a workspace is never blocked.
func ScanFolder(root string) (FolderScan, []string, error) {
	if strings.TrimSpace(root) == "" {
		return FolderScan{}, nil, fmt.Errorf("empty workspace root")
	}

	absRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return FolderScan{}, nil, fmt.Errorf("resolve workspace root: %w", err)
	}

	info, err := os.Stat(absRoot)
	if err != nil {
		return FolderScan{}, nil, fmt.Errorf("stat workspace root %q: %w", absRoot, err)
	}
	if !info.IsDir() {
		return FolderScan{}, nil, fmt.Errorf("workspace root %q is not a directory", absRoot)
	}

	evalRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return FolderScan{}, nil, fmt.Errorf("resolve workspace root symlinks %q: %w", absRoot, err)
	}

	project, warnings, err := LoadProjectConfig(evalRoot)
	if err != nil {
		return FolderScan{}, nil, err
	}

	tree, err := ScanTree(evalRoot)
	if err != nil {
		return FolderScan{}, nil, err
	}

	return FolderScan{
		Root:    evalRoot,
		Project: project,
		Tree:    tree,
	}, warnings, nil
}

// OpenFolder resolves root via ScanFolder and commits the resulting workspace
// state into m, replacing any previously open workspace state and tabs.
// Non-fatal project configuration issues are returned as warnings.
func (m *Manager) OpenFolder(root string) ([]string, error) {
	scan, warnings, err := ScanFolder(root)
	if err != nil {
		return nil, err
	}
	m.ApplyFolderScan(scan)
	return warnings, nil
}

// ApplyFolderScan commits an externally loaded FolderScan into m, clearing any
// previous workspace tabs and active tab selection.
//
// Callers must pass a FolderScan produced by ScanFolder so scan.Root is a
// canonical, symlink-resolved absolute directory path.
func (m *Manager) ApplyFolderScan(scan FolderScan) {
	if trimmed := strings.TrimSpace(scan.Root); trimmed == "" {
		m.root = ""
	} else {
		m.root = filepath.Clean(trimmed)
	}
	m.project = scan.Project.Clone()
	m.tree = scan.Tree.Clone()
	m.tabs = nil
	m.activeID = ""
}

// RefreshTree rescans the open workspace folder and updates the cached tree.
// It returns ErrNoWorkspace when no folder is open.
func (m *Manager) RefreshTree() error {
	if m.root == "" {
		return ErrNoWorkspace
	}
	tree, err := ScanTree(m.root)
	if err != nil {
		return err
	}
	m.tree = tree
	return nil
}

// OpenFile opens relPath within the active workspace and activates its tab.
//
// If the file is already open, OpenFile focuses the existing tab and returns
// its current state without overwriting unsaved edits. Otherwise it validates
// relPath with SafeJoin, reads the file through os.OpenRoot with a 4 MiB cap
// (returning ErrFileTooLarge when exceeded), and rejects non-regular files.
func (m *Manager) OpenFile(relPath string) (Document, error) {
	if m.root == "" {
		return Document{}, ErrNoWorkspace
	}

	absPath, cleanRel, err := SafeJoin(m.root, relPath)
	if err != nil {
		return Document{}, err
	}

	if idx := m.indexByID(cleanRel); idx >= 0 {
		m.activeID = m.tabs[idx].ID
		return m.tabs[idx].Clone(), nil
	}

	content, err := readWorkspaceFile(m.root, absPath, cleanRel)
	if err != nil {
		return Document{}, err
	}

	doc := Document{
		ID:           cleanRel,
		Title:        filepath.Base(absPath),
		RelPath:      cleanRel,
		AbsPath:      absPath,
		Content:      content,
		SavedContent: content,
		Dirty:        false,
		Scratch:      false,
		stamp:        statDiskStamp(absPath),
	}
	m.tabs = append(m.tabs, doc)
	m.activeID = doc.ID
	return doc.Clone(), nil
}

// UntitledTitle is what a scratch tab without a name shows. It is not a file
// name, so do not suggest it when saving.
const UntitledTitle = "Untitled"

// NewScratch creates and activates an in-memory scratch document tab. If title
// is blank, the tab shows UntitledTitle.
func (m *Manager) NewScratch(title, content string) Document {
	m.nextScratch++
	id := fmt.Sprintf("scratch:%d", m.nextScratch)
	resolvedTitle := cmp.Or(strings.TrimSpace(title), UntitledTitle)
	doc := Document{
		ID:           id,
		Title:        resolvedTitle,
		Content:      content,
		SavedContent: content,
		Dirty:        false,
		Scratch:      true,
	}
	m.tabs = append(m.tabs, doc)
	m.activeID = doc.ID
	return doc.Clone()
}

// CreateFile creates a new file at relPath inside the open workspace, writing
// content atomically, performing a best-effort refresh of the cached tree, and
// opening/activating its tab. It fails with ErrNoWorkspace when no folder is
// open and ErrPathOutsideRoot on traversal. An existing file is replaced, since
// the file dialog has asked about that, unless its tab has unsaved edits
// (ErrUnsavedTarget).
func (m *Manager) CreateFile(relPath, content string) (Document, error) {
	if m.root == "" {
		return Document{}, ErrNoWorkspace
	}

	absPath, cleanRel, err := SafeJoin(m.root, relPath)
	if err != nil {
		return Document{}, err
	}

	if err := m.checkReplace(absPath, cleanRel, ""); err != nil {
		return Document{}, err
	}

	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return Document{}, fmt.Errorf("create parent directories for %q: %w", cleanRel, err)
	}
	if err := atomicWriteFile(absPath, []byte(content)); err != nil {
		return Document{}, fmt.Errorf("write file %q: %w", cleanRel, err)
	}

	if tree, err := ScanTree(m.root); err == nil {
		m.tree = tree
	}

	doc := Document{
		ID:           cleanRel,
		Title:        filepath.Base(absPath),
		RelPath:      cleanRel,
		AbsPath:      absPath,
		Content:      content,
		SavedContent: content,
		Dirty:        false,
		Scratch:      false,
		stamp:        statDiskStamp(absPath),
	}
	if idx := m.indexByID(cleanRel); idx >= 0 {
		m.tabs[idx] = doc
	} else {
		m.tabs = append(m.tabs, doc)
	}
	m.activeID = doc.ID
	return doc.Clone(), nil
}

// RenameFile renames a regular workspace file from oldRel to newRel within the
// open workspace and performs a best-effort refresh of the cached tree.
//
// If oldRel is currently open in a tab, any stale tab occupying newRel is
// closed and the renamed tab's path metadata is updated in place while
// preserving unsaved edits and its Dirty state (and keeping it active if it
// was active). If oldRel was not open, RenameFile closes any stale tab
// occupying newRel and returns metadata for the renamed file without opening
// a new tab. An existing destination is replaced only with replace, which says
// that the user agreed to it, and is ErrExists otherwise. RenameFile refuses to
// cross outside the workspace root (ErrPathOutsideRoot).
func (m *Manager) RenameFile(oldRel, newRel string, replace bool) (Document, error) {
	if m.root == "" {
		return Document{}, ErrNoWorkspace
	}

	oldAbs, oldClean, err := SafeJoin(m.root, oldRel)
	if err != nil {
		return Document{}, err
	}
	newAbs, newClean, err := SafeJoin(m.root, newRel)
	if err != nil {
		return Document{}, err
	}

	srcInfo, err := os.Lstat(oldAbs)
	if err != nil {
		return Document{}, fmt.Errorf("stat %q: %w", oldClean, err)
	}
	if !srcInfo.Mode().IsRegular() {
		return Document{}, fmt.Errorf("rename %q: not a regular file", oldClean)
	}

	if oldClean == newClean {
		if idx := m.indexByID(oldClean); idx >= 0 {
			return m.tabs[idx].Clone(), nil
		}
		return Document{
			ID:      oldClean,
			Title:   filepath.Base(oldAbs),
			RelPath: oldClean,
			AbsPath: oldAbs,
		}, nil
	}

	if err := m.checkReplace(newAbs, newClean, oldClean); err != nil {
		return Document{}, err
	}

	if err := os.MkdirAll(filepath.Dir(newAbs), 0o755); err != nil {
		return Document{}, fmt.Errorf("create parent directories for %q: %w", newClean, err)
	}
	rename := os.Rename
	if !replace {
		if _, err := os.Lstat(newAbs); err == nil {
			return Document{}, fmt.Errorf("%q %w", newClean, ErrExists)
		}
		rename = renameNoReplace
	}
	if err := rename(oldAbs, newAbs); !replace && errors.Is(err, os.ErrExist) {
		return Document{}, fmt.Errorf("%q %w", newClean, ErrExists)
	} else if err != nil {
		return Document{}, fmt.Errorf("rename %q to %q: %w", oldClean, newClean, err)
	}

	if tree, err := ScanTree(m.root); err == nil {
		m.tree = tree
	}

	if m.indexByID(oldClean) >= 0 {
		if staleIdx := m.indexByID(newClean); staleIdx >= 0 {
			m.CloseTab(newClean)
		}
		oldIdx := m.indexByID(oldClean)
		tab := &m.tabs[oldIdx]
		tab.ID = newClean
		tab.Title = filepath.Base(newAbs)
		tab.RelPath = newClean
		tab.AbsPath = newAbs
		tab.stamp = statDiskStamp(newAbs)
		if m.activeID == oldClean {
			m.activeID = newClean
		}
		return tab.Clone(), nil
	}

	if m.indexByID(newClean) >= 0 {
		m.CloseTab(newClean)
	}
	return Document{
		ID:      newClean,
		Title:   filepath.Base(newAbs),
		RelPath: newClean,
		AbsPath: newAbs,
	}, nil
}

// UpdateContent replaces the in-memory text of tab id and recomputes its Dirty
// flag against SavedContent and Deleted. It reports whether the tab existed and
// its content or dirty state changed.
func (m *Manager) UpdateContent(id, content string) bool {
	idx := m.indexByID(id)
	if idx < 0 {
		return false
	}
	doc := &m.tabs[idx]
	dirty := content != doc.SavedContent || doc.Deleted
	changed := doc.Content != content || doc.Dirty != dirty
	doc.Content = content
	doc.Dirty = dirty
	return changed
}

// checkReplace returns an error when writing cleanRel for tab id would lose
// something the file dialog did not ask about: a tab's unsaved edits, or
// something that is not a file.
func (m *Manager) checkReplace(absPath, cleanRel, id string) error {
	if st, err := os.Lstat(absPath); err == nil {
		if !st.Mode().IsRegular() && st.Mode()&fs.ModeSymlink == 0 {
			return fmt.Errorf("replace %q: not a regular file", cleanRel)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat %q: %w", cleanRel, err)
	}
	if idx := m.indexByID(cleanRel); idx >= 0 && cleanRel != id && m.tabs[idx].Dirty {
		return fmt.Errorf("replace %q: %w", cleanRel, ErrUnsavedTarget)
	}
	return nil
}

// SaveAs writes open tab id atomically to the workspace-relative file relPath
// and turns that tab into a file-backed document at the new path, keeping its
// position and active state. For file tabs, the original file on disk is left
// untouched. It returns ErrNoWorkspace when no folder is open,
// ErrDocumentNotFound when id is not open, and ErrPathOutsideRoot on traversal.
// It replaces an existing file, as CreateFile does, and closes that file's tab.
func (m *Manager) SaveAs(id, relPath string) (Document, error) {
	if m.root == "" {
		return Document{}, ErrNoWorkspace
	}
	idx := m.indexByID(id)
	if idx < 0 {
		return Document{}, fmt.Errorf("save as %q: %w", id, ErrDocumentNotFound)
	}
	absPath, cleanRel, err := SafeJoin(m.root, relPath)
	if err != nil {
		return Document{}, err
	}
	if err := m.checkReplace(absPath, cleanRel, id); err != nil {
		return Document{}, err
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return Document{}, fmt.Errorf("create parent directories for %q: %w", cleanRel, err)
	}
	if err := atomicWriteFile(absPath, []byte(m.tabs[idx].Content)); err != nil {
		return Document{}, fmt.Errorf("save as %q: %w", cleanRel, err)
	}
	if cleanRel != id {
		m.CloseTab(cleanRel) // showed what was just replaced
	}
	tab := &m.tabs[m.indexByID(id)]
	oldID := tab.ID
	tab.ID = cleanRel
	tab.Title = filepath.Base(absPath)
	tab.RelPath = cleanRel
	tab.AbsPath = absPath
	tab.SavedContent = tab.Content
	tab.Dirty = false
	tab.Scratch = false
	tab.Deleted = false
	tab.Conflict = false
	tab.stamp = statDiskStamp(absPath)
	if m.activeID == oldID {
		m.activeID = cleanRel
	}
	if tree, err := ScanTree(m.root); err == nil {
		m.tree = tree
	}
	return tab.Clone(), nil
}

// SaveDocument writes the open tab id atomically to its workspace path and
// clears its Dirty, Deleted, and Conflict flags. It returns ErrDiskConflict
// without writing when Conflict is already set or when the file on disk
// changed since the last read or write (setting Conflict in that case).
// Saving a Deleted document recreates the file.
//
// It returns ErrDocumentNotFound if id is not open, ErrScratchDocument for
// scratch tabs, ErrNoWorkspace if no folder is open, or ErrPathOutsideRoot if
// the path can no longer resolve inside the workspace.
func (m *Manager) SaveDocument(id string) error {
	return m.saveDocument(id, false)
}

// OverwriteDocument writes the open tab id atomically to its workspace path
// without checking for external disk conflicts, clearing Dirty, Deleted, and
// Conflict.
func (m *Manager) OverwriteDocument(id string) error {
	return m.saveDocument(id, true)
}

func (m *Manager) saveDocument(id string, force bool) error {
	idx := m.indexByID(id)
	if idx < 0 {
		return fmt.Errorf("save %q: %w", id, ErrDocumentNotFound)
	}
	doc := &m.tabs[idx]
	if doc.Scratch {
		return ErrScratchDocument
	}
	if m.root == "" {
		return ErrNoWorkspace
	}

	absPath, cleanRel, err := SafeJoin(m.root, doc.RelPath)
	if err != nil {
		return err
	}
	if !force {
		if doc.Conflict {
			return fmt.Errorf("save %q: %w", doc.RelPath, ErrDiskConflict)
		}
		if !doc.Deleted {
			if st, statErr := os.Stat(absPath); statErr == nil && st.Mode().IsRegular() && !doc.stamp.matches(st) {
				diskContent, readErr := readWorkspaceFile(m.root, absPath, cleanRel)
				if readErr != nil {
					if errors.Is(readErr, ErrFileTooLarge) {
						doc.stamp = statDiskStamp(absPath)
						doc.Conflict = true
						return fmt.Errorf("save %q: %w", doc.RelPath, ErrDiskConflict)
					}
					return fmt.Errorf("check %q before save: %w", doc.RelPath, readErr)
				}
				doc.stamp = statDiskStamp(absPath)
				if diskContent != doc.SavedContent {
					doc.Conflict = true
					return fmt.Errorf("save %q: %w", doc.RelPath, ErrDiskConflict)
				}
			}
		}
	}
	if st, err := os.Lstat(absPath); err == nil {
		if !st.Mode().IsRegular() && st.Mode()&fs.ModeSymlink == 0 {
			return fmt.Errorf("save %q: target is not a regular file", doc.RelPath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat %q: %w", doc.RelPath, err)
	} else if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return fmt.Errorf("create parent directories for %q: %w", doc.RelPath, err)
	}
	if err := atomicWriteFile(absPath, []byte(doc.Content)); err != nil {
		return fmt.Errorf("save %q: %w", doc.RelPath, err)
	}

	doc.AbsPath = absPath
	doc.SavedContent = doc.Content
	doc.Dirty = false
	doc.Deleted = false
	doc.Conflict = false
	doc.stamp = statDiskStamp(absPath)
	return nil
}

// ReloadDocument replaces tab id's content from disk, clears Dirty, Conflict,
// and Deleted, and refreshes its disk stamp. It returns ErrDocumentNotFound
// for unknown tabs, ErrScratchDocument for scratch tabs, ErrNoWorkspace when
// no folder is open, or a wrapped os.ErrNotExist if the file was deleted.
func (m *Manager) ReloadDocument(id string) error {
	idx := m.indexByID(id)
	if idx < 0 {
		return fmt.Errorf("reload %q: %w", id, ErrDocumentNotFound)
	}
	doc := &m.tabs[idx]
	if doc.Scratch {
		return ErrScratchDocument
	}
	if m.root == "" {
		return ErrNoWorkspace
	}
	absPath, cleanRel, err := SafeJoin(m.root, doc.RelPath)
	if err != nil {
		return err
	}
	content, err := readWorkspaceFile(m.root, absPath, cleanRel)
	if err != nil {
		return err
	}
	doc.AbsPath = absPath
	doc.Content = content
	doc.SavedContent = content
	doc.Dirty = false
	doc.Deleted = false
	doc.Conflict = false
	doc.stamp = statDiskStamp(absPath)
	return nil
}

// DiskTargets returns the workspace root and a snapshot of metadata for every
// non-scratch open tab so callers can run ProbeDisk without holding locks.
func (m *Manager) DiskTargets() (root string, targets []DiskTarget) {
	if m.root == "" {
		return "", nil
	}
	for _, tab := range m.tabs {
		if tab.Scratch {
			continue
		}
		targets = append(targets, DiskTarget{
			ID:      tab.ID,
			RelPath: tab.RelPath,
			Deleted: tab.Deleted,
			stamp:   tab.stamp,
		})
	}
	return m.root, targets
}

// ProbeDisk checks targets against the filesystem rooted at root, reading file
// contents (up to maxDocumentBytes) only when size or mtime differs from each
// target's last recorded stamp. It performs no Manager access and is safe to
// run without holding locks.
func ProbeDisk(root string, targets []DiskTarget) []DiskProbe {
	if root == "" || len(targets) == 0 {
		return nil
	}
	var probes []DiskProbe
	for _, t := range targets {
		absPath, cleanRel, err := SafeJoin(root, t.RelPath)
		if err != nil {
			continue
		}
		st, err := os.Stat(absPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				probes = append(probes, DiskProbe{
					ID:          t.ID,
					prevStamp:   t.stamp,
					prevDeleted: t.Deleted,
					missing:     true,
					checked:     true,
				})
			}
			continue
		}
		if !st.Mode().IsRegular() {
			continue
		}
		if !t.Deleted && t.stamp.matches(st) {
			continue
		}

		diskContent, err := readWorkspaceFile(root, absPath, cleanRel)
		if err != nil {
			if errors.Is(err, ErrFileTooLarge) {
				probes = append(probes, DiskProbe{
					ID:          t.ID,
					prevStamp:   t.stamp,
					prevDeleted: t.Deleted,
					tooLarge:    true,
					stamp:       statDiskStamp(absPath),
					checked:     true,
				})
			}
			continue
		}
		probes = append(probes, DiskProbe{
			ID:          t.ID,
			prevStamp:   t.stamp,
			prevDeleted: t.Deleted,
			content:     diskContent,
			stamp:       statDiskStamp(absPath),
			checked:     true,
		})
	}
	return probes
}

// ApplyDiskProbes applies probes collected by ProbeDisk to matching open tabs,
// skipping stale results whose recorded stamp or Deleted state changed since
// DiskTargets was called.
func (m *Manager) ApplyDiskProbes(probes []DiskProbe) []DiskChange {
	if m.root == "" || len(probes) == 0 {
		return nil
	}
	var changes []DiskChange
	for _, p := range probes {
		if !p.checked {
			continue
		}
		idx := m.indexByID(p.ID)
		if idx < 0 {
			continue
		}
		tab := &m.tabs[idx]
		if tab.Scratch {
			continue
		}
		if !tab.stamp.equal(p.prevStamp) || tab.Deleted != p.prevDeleted {
			continue
		}

		if p.missing {
			if !tab.Deleted {
				tab.Deleted = true
				tab.Dirty = true
				tab.Conflict = false
				tab.stamp = diskStamp{}
				changes = append(changes, DiskChange{ID: tab.ID, RelPath: tab.RelPath, Kind: DiskDeleted})
			}
			continue
		}

		if p.tooLarge {
			tab.stamp = p.stamp
			tab.Deleted = false
			if !tab.Conflict {
				tab.Conflict = true
				changes = append(changes, DiskChange{ID: tab.ID, RelPath: tab.RelPath, Kind: DiskConflict})
			}
			continue
		}

		tab.stamp = p.stamp
		if tab.Deleted {
			tab.Deleted = false
			switch {
			case p.content == tab.SavedContent:
				tab.Dirty = tab.Content != tab.SavedContent
				tab.Conflict = false
				changes = append(changes, DiskChange{ID: tab.ID, RelPath: tab.RelPath, Kind: DiskRestored})
			case tab.Content == tab.SavedContent:
				tab.Content = p.content
				tab.SavedContent = p.content
				tab.Dirty = false
				tab.Conflict = false
				changes = append(changes, DiskChange{ID: tab.ID, RelPath: tab.RelPath, Kind: DiskReloaded})
			default:
				tab.Conflict = true
				tab.Dirty = true
				changes = append(changes, DiskChange{ID: tab.ID, RelPath: tab.RelPath, Kind: DiskConflict})
			}
			continue
		}

		if p.content == tab.SavedContent {
			if tab.Conflict {
				tab.Conflict = false
				changes = append(changes, DiskChange{ID: tab.ID, RelPath: tab.RelPath, Kind: DiskRestored})
			}
			continue
		}
		if !tab.Dirty {
			tab.Content = p.content
			tab.SavedContent = p.content
			tab.Dirty = false
			tab.Conflict = false
			changes = append(changes, DiskChange{ID: tab.ID, RelPath: tab.RelPath, Kind: DiskReloaded})
			continue
		}
		if !tab.Conflict {
			tab.Conflict = true
			changes = append(changes, DiskChange{ID: tab.ID, RelPath: tab.RelPath, Kind: DiskConflict})
		}
	}
	return changes
}

// CheckDisk checks every non-scratch open tab against its file on disk,
// reading file contents (up to maxDocumentBytes) only when size or mtime
// differs from the last recorded stamp. Clean tabs reload silently
// (DiskReloaded); dirty tabs keep their edits and are marked Conflict
// (DiskConflict, reported once); removed files are marked Deleted and Dirty
// (DiskDeleted, reported once); a deleted or conflicted file that matches its
// saved text again emits DiskRestored. Scratch tabs are ignored.
func (m *Manager) CheckDisk() []DiskChange {
	root, targets := m.DiskTargets()
	if root == "" || len(targets) == 0 {
		return nil
	}
	return m.ApplyDiskProbes(ProbeDisk(root, targets))
}

// SetActive switches the active tab to id and reports whether id exists.
func (m *Manager) SetActive(id string) bool {
	if m.indexByID(id) < 0 {
		return false
	}
	m.activeID = id
	return true
}

// CloseTab removes tab id and reports whether it was open. If the closed tab
// was active, the neighboring tab is activated (or "" if no tabs remain).
func (m *Manager) CloseTab(id string) bool {
	idx := m.indexByID(id)
	if idx < 0 {
		return false
	}
	wasActive := m.activeID == id
	m.tabs = slices.Delete(m.tabs, idx, idx+1)
	if wasActive {
		if len(m.tabs) == 0 {
			m.activeID = ""
		} else {
			m.activeID = m.tabs[min(idx, len(m.tabs)-1)].ID
		}
	}
	return true
}

// SessionState captures the current workspace root, non-scratch open tab paths
// in order, and active workspace tab path for session persistence.
func (m *Manager) SessionState() SessionState {
	var (
		openTabs []string
		folds    map[string][]Fold
	)
	for _, tab := range m.tabs {
		if tab.Scratch || tab.RelPath == "" {
			continue
		}
		openTabs = append(openTabs, tab.RelPath)
		if len(tab.Folds) > 0 {
			if folds == nil {
				folds = map[string][]Fold{}
			}
			folds[tab.RelPath] = tab.Folds
		}
	}

	activeTab := ""
	if active, ok := m.Active(); ok && !active.Scratch {
		activeTab = active.RelPath
	}

	return SessionState{
		LastFolder: m.root,
		OpenTabs:   openTabs,
		ActiveTab:  activeTab,
		Folds:      folds,
	}
}

// SetFolds records what is folded in the open document id, and reports whether
// that is new. The manager keeps folds, so the caller must not change it later.
func (m *Manager) SetFolds(id string, folds []Fold) bool {
	i := m.indexByID(id)
	if i < 0 || slices.Equal(m.tabs[i].Folds, folds) {
		return false
	}
	m.tabs[i].Folds = folds
	return true
}

// RestoreFolds sets the folds of the open documents from a saved session, by
// relative path.
func (m *Manager) RestoreFolds(folds map[string][]Fold) {
	for i := range m.tabs {
		if tab := &m.tabs[i]; !tab.Scratch {
			tab.Folds = folds[tab.RelPath]
		}
	}
}

// RestoreTabs reopens each valid relative path in relPaths, skipping missing
// or invalid files with human-readable warnings, and activates activeRel if it
// was opened.
func (m *Manager) RestoreTabs(relPaths []string, activeRel string) []string {
	if len(relPaths) == 0 {
		return nil
	}
	if m.root == "" {
		return []string{ErrNoWorkspace.Error()}
	}

	var warnings []string
	for _, raw := range relPaths {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if _, err := m.OpenFile(trimmed); err != nil {
			warnings = append(warnings, fmt.Sprintf("could not restore tab %q: %v", raw, err))
		}
	}

	if active := strings.TrimSpace(activeRel); active != "" {
		if _, cleanActive, err := SafeJoin(m.root, active); err == nil {
			m.SetActive(cleanActive)
		}
	}

	return warnings
}

func (m *Manager) indexByID(id string) int {
	return slices.IndexFunc(m.tabs, func(d Document) bool {
		return d.ID == id
	})
}

func readWorkspaceFile(root, absPath, cleanRel string) (string, error) {
	evalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve workspace root %q: %w", root, err)
	}

	resolved, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", cleanRel, err)
	}
	if !isWithinRoot(evalRoot, resolved) {
		return "", fmt.Errorf("%w: %q", ErrPathOutsideRoot, cleanRel)
	}
	if resolved == evalRoot {
		return "", fmt.Errorf("open %q: not a regular file", cleanRel)
	}

	resolvedRel, err := filepath.Rel(evalRoot, resolved)
	if err != nil || resolvedRel == "." || resolvedRel == ".." || strings.HasPrefix(resolvedRel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", ErrPathOutsideRoot, cleanRel)
	}

	dirRoot, err := os.OpenRoot(evalRoot)
	if err != nil {
		return "", fmt.Errorf("open workspace root %q: %w", evalRoot, err)
	}
	defer func() { _ = dirRoot.Close() }()

	slashRel := filepath.ToSlash(resolvedRel)
	preInfo, err := dirRoot.Stat(slashRel)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", cleanRel, err)
	}
	if !preInfo.Mode().IsRegular() {
		return "", fmt.Errorf("open %q: not a regular file", cleanRel)
	}

	f, err := dirRoot.Open(slashRel)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", cleanRel, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", cleanRel, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("open %q: not a regular file", cleanRel)
	}

	raw, err := io.ReadAll(io.LimitReader(f, maxDocumentBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %q: %w", cleanRel, err)
	}
	if len(raw) > maxDocumentBytes {
		return "", fmt.Errorf("open %q exceeds %d bytes: %w", cleanRel, maxDocumentBytes, ErrFileTooLarge)
	}
	return string(raw), nil
}
