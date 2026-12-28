package workspace

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// renameNoReplace renames oldPath to newPath and fails with os.ErrExist rather
// than replace anything that is at newPath. On a file system without
// RENAME_NOREPLACE it is a plain os.Rename, so the caller must still have
// checked that the name is free.
func renameNoReplace(oldPath, newPath string) error {
	var err error = unix.EINTR
	for errors.Is(err, unix.EINTR) {
		err = unix.Renameat2(unix.AT_FDCWD, oldPath, unix.AT_FDCWD, newPath, unix.RENAME_NOREPLACE)
	}
	switch {
	case err == nil:
		return nil
	// ErrUnsupported covers ENOSYS and EOPNOTSUPP. NFS, FUSE and others answer
	// EINVAL to a flag they do not know, and some sandboxes EPERM to the call;
	// os.Rename reports a real one again.
	case errors.Is(err, errors.ErrUnsupported), errors.Is(err, unix.EINVAL), errors.Is(err, unix.EPERM):
		return os.Rename(oldPath, newPath)
	}
	return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: err}
}
