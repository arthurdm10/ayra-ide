//go:build !linux

package workspace

import "os"

// renameNoReplace is a plain os.Rename here: it replaces a file at newPath, so
// the caller must have checked that the name is free.
func renameNoReplace(oldPath, newPath string) error {
	return os.Rename(oldPath, newPath)
}
