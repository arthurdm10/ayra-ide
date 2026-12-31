package workspace

import (
	"path/filepath"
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
