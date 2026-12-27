package workspace

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

// ErrExists reports that an entry operation would have replaced something. The
// names come from the user's typing or a drop, and nothing has asked about
// replacing, unlike the file dialog that CreateFile and RenameFile rely on.
var ErrExists = errors.New("already exists")

// Moved is an open tab whose file got a new path.
type Moved struct {
	OldID string
	Doc   Document
}

// CreateEntry creates the empty file, or the folder, name in the folder dirRel
// ("" for the root) and returns its path. A file is opened in a tab. The cached
// tree is left to the caller to rescan, as in the other entry operations.
func (m *Manager) CreateEntry(dirRel, name string, isDir bool) (string, error) {
	if m.root == "" {
		return "", ErrNoWorkspace
	}
	if err := checkEntryName(name, isDir); err != nil {
		return "", err
	}
	abs, rel, err := SafeJoin(m.root, path.Join(dirRel, name))
	if err != nil {
		return "", err
	}
	if err := m.checkFree(abs, rel); err != nil {
		return "", err
	}
	if isDir {
		if err := os.Mkdir(abs, 0o755); err != nil {
			return "", fmt.Errorf("create folder %q: %w", rel, err)
		}
		return rel, nil
	}
	f, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", fmt.Errorf("create %q: %w", rel, err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("create %q: %w", rel, err)
	}
	if _, err := m.OpenFile(rel); err != nil {
		return "", err
	}
	return rel, nil
}

// RenameEntry gives the file or folder rel the name newName in the same folder.
// Open tabs of it, or of files inside it, follow with their edits and are
// returned.
func (m *Manager) RenameEntry(rel, newName string) (string, []Moved, error) {
	if path.Base(rel) == newName {
		return rel, nil, nil
	}
	return m.relocate(rel, path.Dir(rel), newName)
}

// CanMove reports whether moving rel into the folder dirRel ("" for the root)
// means anything: not where it already is, nor into itself.
func CanMove(rel, dirRel string) bool {
	return rel != "" && path.Dir(rel) != path.Clean(dirRel) && !isAtOrUnder(dirRel, rel)
}

// MoveEntry moves the file or folder rel into the existing folder dirRel, ""
// for the root. Open tabs follow as in RenameEntry. It fails where CanMove is
// false.
func (m *Manager) MoveEntry(rel, dirRel string) (string, []Moved, error) {
	if !CanMove(rel, dirRel) {
		return "", nil, fmt.Errorf("cannot move %q into %q", rel, cmp.Or(dirRel, "."))
	}
	if dirRel != "" {
		abs, clean, err := SafeJoin(m.root, dirRel)
		if err != nil {
			return "", nil, err
		}
		if st, err := os.Stat(abs); err != nil {
			return "", nil, fmt.Errorf("move to %q: %w", clean, err)
		} else if !st.IsDir() {
			return "", nil, fmt.Errorf("move to %q: not a folder", clean)
		}
	}
	return m.relocate(rel, dirRel, path.Base(rel))
}

func (m *Manager) relocate(rel, newDir, newName string) (string, []Moved, error) {
	if m.root == "" {
		return "", nil, ErrNoWorkspace
	}
	oldAbs, oldRel, err := SafeJoin(m.root, rel)
	if err != nil {
		return "", nil, err
	}
	st, err := os.Lstat(oldAbs)
	if err != nil {
		return "", nil, fmt.Errorf("stat %q: %w", oldRel, err)
	}
	if err := checkEntryName(newName, st.IsDir()); err != nil {
		return "", nil, err
	}
	newAbs, newRel, err := SafeJoin(m.root, path.Join(newDir, newName))
	if err != nil {
		return "", nil, err
	}
	if err := m.checkFree(newAbs, newRel); err != nil {
		return "", nil, err
	}
	if err := os.Rename(oldAbs, newAbs); err != nil {
		return "", nil, fmt.Errorf("rename %q to %q: %w", oldRel, newRel, err)
	}

	var moved []Moved
	for i := range m.tabs {
		tab := &m.tabs[i]
		if tab.Scratch || !isAtOrUnder(tab.RelPath, oldRel) {
			continue
		}
		oldID := tab.ID
		tab.RelPath = newRel + strings.TrimPrefix(tab.RelPath, oldRel)
		tab.ID = tab.RelPath
		tab.Title = path.Base(tab.RelPath)
		tab.AbsPath = filepath.Join(m.root, tab.RelPath)
		if m.activeID == oldID {
			m.activeID = tab.ID
		}
		moved = append(moved, Moved{OldID: oldID, Doc: tab.Clone()})
	}
	return newRel, moved, nil
}

// checkFree returns an error when something is at abs, or when a tab still
// shows unsaved edits of a file that was there. It closes the other stale tabs.
func (m *Manager) checkFree(abs, rel string) error {
	if _, err := os.Lstat(abs); err == nil {
		return fmt.Errorf("%q %w", rel, ErrExists)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat %q: %w", rel, err)
	}
	stale := m.TabsUnder(rel)
	for _, tab := range stale {
		if tab.Dirty {
			return fmt.Errorf("%q: %w", tab.RelPath, ErrUnsavedTarget)
		}
	}
	for _, tab := range stale {
		m.CloseTab(tab.ID)
	}
	return nil
}

// TabsUnder returns the open tabs of the file rel, or of the files inside the
// folder rel.
func (m *Manager) TabsUnder(rel string) []Document {
	var out []Document
	for _, tab := range m.tabs {
		if !tab.Scratch && isAtOrUnder(tab.RelPath, rel) {
			out = append(out, tab.Clone())
		}
	}
	return out
}

// DuplicateFile copies the file rel, as it is on disk, next to itself under the
// first free name of the form "name-copy.ext", "name-copy-2.ext", and returns
// the copy's path. It touches no Manager, so a large copy needs no lock.
func DuplicateFile(root, rel string) (string, error) {
	abs, rel, err := SafeJoin(root, rel)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("duplicate %q: %w", rel, err)
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("duplicate %q: not a regular file", rel)
	}
	src, err := os.Open(abs)
	if err != nil {
		return "", fmt.Errorf("duplicate %q: %w", rel, err)
	}
	defer func() { _ = src.Close() }()

	ext := path.Ext(rel)
	if ext == path.Base(rel) { // a dotfile
		ext = ""
	}
	stem := strings.TrimSuffix(rel, ext) + "-copy"
	for n := 1; ; n++ {
		copyRel := stem + ext
		if n > 1 {
			copyRel = fmt.Sprintf("%s-%d%s", stem, n, ext)
		}
		copyAbs := filepath.Join(filepath.Dir(abs), path.Base(copyRel))
		dst, err := os.OpenFile(copyAbs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("duplicate %q: %w", rel, err)
		}
		_, err = io.Copy(dst, src)
		if err := errors.Join(err, dst.Chmod(st.Mode().Perm()), dst.Close()); err != nil {
			_ = os.Remove(copyAbs)
			return "", fmt.Errorf("duplicate %q: %w", rel, err)
		}
		return copyRel, nil
	}
}

// DeleteEntry permanently deletes the file or folder rel. A symlink is deleted,
// not what it points at. It touches no Manager, as DuplicateFile.
func DeleteEntry(root, rel string) error {
	abs, clean, err := SafeJoin(root, rel)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(abs); err != nil {
		return fmt.Errorf("delete %q: %w", clean, err)
	}
	if err := os.RemoveAll(abs); err != nil {
		return fmt.Errorf("delete %q: %w", clean, err)
	}
	return nil
}

// Trash moves the file or folder at absPath to the desktop's trash. It fails
// where there is no gio, and on file systems that have no trash.
func Trash(ctx context.Context, absPath string) error {
	out, err := exec.CommandContext(ctx, "gio", "trash", "--", absPath).CombinedOutput()
	if err == nil {
		return nil
	}
	if msg := strings.TrimSpace(string(out)); msg != "" {
		return errors.New(msg)
	}
	return fmt.Errorf("gio trash: %w", err)
}

func checkEntryName(name string, isDir bool) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("type a name")
	case name == "." || name == ".." || strings.ContainsAny(name, "/\x00"):
		return fmt.Errorf("%q is not a valid name", name)
	case isDir && isIgnoredDir(name):
		return fmt.Errorf("the Explorer hides folders named %q; choose another name", name)
	}
	return nil
}

// isAtOrUnder reports whether rel is dir or inside it, for slash paths.
func isAtOrUnder(rel, dir string) bool {
	return rel == dir || strings.HasPrefix(rel, dir+"/")
}
