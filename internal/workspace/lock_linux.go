package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// lockWait bounds the wait for another window's write, which takes
// milliseconds: a save can run on the UI goroutine.
const lockWait = 100 * time.Millisecond

// flock is a variable so that a test can make locking fail.
var flock = syscall.Flock

// LockFolderStates keeps other windows from writing the folder states beside the
// one at path until unlock is called, so that one can be read and written again
// without losing a write between. ok is false when the lock was not got within
// lockWait, or cannot be got at all; unlock is then a no-op, as a save must not
// fail for want of a lock.
func LockFolderStates(path string) (unlock func(), ok bool) {
	// The directory of the session file is locked: it needs no lock file, and it
	// is there before the first state is.
	dir, err := os.Open(filepath.Dir(filepath.Dir(path)))
	if err != nil {
		return func() {}, false
	}
	for deadline := time.Now().Add(lockWait); ; time.Sleep(time.Millisecond) {
		err := flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = dir.Close() }, true // closing releases it
		}
		// Only another window's lock ends: a filesystem that locks no directory,
		// as NFS, fails the same way each time.
		held := errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EINTR)
		if !held || time.Now().After(deadline) {
			_ = dir.Close()
			return func() {}, false
		}
	}
}
