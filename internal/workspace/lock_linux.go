package workspace

import (
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// lockWait bounds the wait for another window's write, which takes
// milliseconds: a save can run on the UI goroutine.
const lockWait = 100 * time.Millisecond

// LockFolderStates keeps other windows from writing the folder states beside the
// one at path until unlock is called, so that one can be read and written again
// without losing a write between. ok is false when the lock was not got within
// lockWait; unlock is then a no-op, as a save must not fail for want of a lock.
func LockFolderStates(path string) (unlock func(), ok bool) {
	// The directory of the session file is locked: it needs no lock file, and it
	// is there before the first state is.
	dir, err := os.Open(filepath.Dir(filepath.Dir(path)))
	if err != nil {
		return func() {}, false
	}
	for deadline := time.Now().Add(lockWait); ; time.Sleep(time.Millisecond) {
		if syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			return func() { _ = dir.Close() }, true // closing releases it
		}
		if time.Now().After(deadline) {
			_ = dir.Close()
			return func() {}, false
		}
	}
}
