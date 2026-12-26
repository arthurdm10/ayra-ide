package main

import (
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// running returns the processes whose executable lies under dir.
func running(t *testing.T, dir string) (exes []string) {
	t.Helper()
	links, err := filepath.Glob("/proc/[0-9]*/exe")
	assert.NoError(t, err)
	for _, l := range links {
		if target, err := os.Readlink(l); err == nil && strings.HasPrefix(target, dir) {
			exes = append(exes, target)
		}
	}
	return exes
}

func TestRunCLIGradeCleansUpOnSIGTERM(t *testing.T) {
	// Keeps a signal the code under test misses from killing the test binary.
	guard := make(chan os.Signal, 1)
	signal.Notify(guard, syscall.SIGTERM)
	defer signal.Stop(guard)

	programs, tests, tmp := t.TempDir(), t.TempDir(), t.TempDir()
	for path, content := range map[string]string{
		filepath.Join(programs, "loop.s"): ".global _start\n_start: jmp _start\n",
		filepath.Join(tests, "a.out"):     "",
	} {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	t.Setenv("TMPDIR", tmp)

	sent := make(chan bool, 1)
	go func() {
		for range 500 {
			if len(running(t, tmp)) > 0 {
				sent <- syscall.Kill(os.Getpid(), syscall.SIGTERM) == nil
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		sent <- false
	}()

	start := time.Now()
	code, _, _, _, stderr := cli(t, "--grade", "--tests", tests, "--timeout", "30", programs)
	ok := <-sent
	elapsed := time.Since(start)
	require.True(t, ok, "exit %d after %s: %s", code, elapsed, stderr)
	require.Equal(t, 2, code, "exit after %s: %s", elapsed, stderr)
	require.LessOrEqual(t, elapsed, 15*time.Second, "exit %d: %s", code, stderr)
	assert.Empty(t, running(t, tmp), "still running")
	left, err := os.ReadDir(tmp)
	assert.NoError(t, err, "left behind")
	assert.Empty(t, left, "left behind")
}
