package workspace

import (
	"errors"
	"os"
	"syscall"
)

// renameNoReplace renames oldPath to newPath and fails with os.ErrExist rather
// than replace anything that is at newPath. A folder, or a file on a file system
// without hard links, is renamed with a plain os.Rename where the system or the
// file system cannot refuse to replace, so the caller must still have checked
// that the name is free.
func renameNoReplace(oldPath, newPath string) error {
	var err error = syscall.EINTR
	for errors.Is(err, syscall.EINTR) {
		err = renameExclusive(oldPath, newPath)
	}
	switch {
	case err == nil:
		return nil
	// ErrUnsupported covers ENOSYS and EOPNOTSUPP. NFS, FUSE and others answer
	// EINVAL to a flag they do not know, and some sandboxes EPERM to the call;
	// the fallback reports a real one again.
	case errors.Is(err, errors.ErrUnsupported), errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.EPERM):
		return renameByLink(oldPath, newPath)
	}
	return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: err}
}

// renameByLink is renameNoReplace for systems without such a call: a hard link
// is never made over an existing name.
func renameByLink(oldPath, newPath string) error {
	st, err := os.Lstat(oldPath)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return os.Rename(oldPath, newPath)
	}
	if err := os.Link(oldPath, newPath); errors.Is(err, os.ErrExist) {
		return err
	} else if err != nil {
		return os.Rename(oldPath, newPath)
	}
	if err := os.Remove(oldPath); err != nil {
		return errors.Join(err, os.Remove(newPath))
	}
	return nil
}
