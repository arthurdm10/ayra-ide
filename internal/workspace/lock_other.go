//go:build !linux

package workspace

// LockFolderStates does not lock on this system: of two windows that save at the
// same moment, one can undo the other's changes.
func LockFolderStates(string) (unlock func(), ok bool) { return func() {}, false }
