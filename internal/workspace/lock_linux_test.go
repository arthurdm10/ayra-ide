package workspace

import (
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLockFolderStates(t *testing.T) {
	session := filepath.Join(t.TempDir(), "session.json")
	first, second := FolderStatePath(session, "/a"), FolderStatePath(session, "/b")
	unlock, ok := LockFolderStates(first)
	require.True(t, ok)

	free, ok := LockFolderStates(second)
	assert.False(t, ok, "the states of all folders share the lock")
	free() // no-op: it must not release the other's lock
	_, ok = LockFolderStates(first)
	assert.False(t, ok, "still held after the bounded wait")

	unlock()
	unlock, ok = LockFolderStates(second)
	assert.True(t, ok)
	unlock()
}

// Waiting helps only against another window: NFS, for one, locks no directory.
func TestLockFolderStatesDoesNotWaitWhereLockingFails(t *testing.T) {
	calls := 0
	flock = func(int, int) error {
		calls++
		return syscall.ENOLCK
	}
	t.Cleanup(func() { flock = syscall.Flock })

	unlock, ok := LockFolderStates(FolderStatePath(filepath.Join(t.TempDir(), "session.json"), "/a"))
	assert.False(t, ok)
	assert.Equal(t, 1, calls)
	unlock()
}
