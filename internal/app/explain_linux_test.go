package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	"github.com/arthurdm10/ayra-ide/internal/config"
)

// explainCLIFixture is explainFixture for the provider "claude", with a fake
// claude in dir. PATH holds only dir and extraPath.
func explainCLIFixture(t *testing.T, script, extraPath string) (ctrl *Controller, tabID, dir string, got *requestLog) {
	t.Helper()
	dir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\n"+strings.ReplaceAll(script, "DIR", dir)+"\n"), 0o755))
	t.Setenv("PATH", dir+extraPath)
	ctrl, tabID, got = explainFixture(t, "mov rax, 1", nil)
	ctrl.UpdateConfig(func(c *config.Config) { c.AI.Provider, c.AI.Model = config.AIProviderClaude, "" })
	return ctrl, tabID, dir, got
}

func TestExplainThroughCLI(t *testing.T) {
	ctrl, tab, dir, got := explainCLIFixture(t, "echo ran > DIR/ran\necho '`mov` copies'", "")
	cli, ok := ai.LookupCLI(config.AIProviderClaude)
	require.True(t, ok)

	ctrl.PrepareExplain(tab, 0, 0)
	st := requirePreview(t, ctrl)
	assert.Equal(t, "Claude Code", st.Dest)
	assert.False(t, st.Local)
	assert.Empty(t, st.Model)
	assert.Equal(t, cli.Note, st.Note)
	assert.NoFileExists(t, filepath.Join(dir, "ran"))

	ctrl.SendExplain()
	assert.Equal(t, "`mov` copies", waitExplain(t, ctrl, ExplainDone).Answer)
	assert.FileExists(t, filepath.Join(dir, "ran"))
	assert.Zero(t, got.count(), "nothing goes to the HTTP endpoint")
	logs := ctrl.Snapshot().Logs
	require.NotEmpty(t, logs)
	assert.True(t, strings.HasSuffix(logs[len(logs)-1], " bytes to Claude Code"), logs[len(logs)-1])

	require.NoError(t, os.Remove(filepath.Join(dir, "claude")))
	ctrl.PrepareExplain(tab, 0, 0)
	ctrl.SendExplain()
	msg := waitExplain(t, ctrl, ExplainFailed).Err
	assert.True(t, strings.HasPrefix(msg, "Claude Code is not installed"), msg)
}

// processEnded also takes a zombie as ended: an orphan stays one until PID 1
// reaps it, which the PID 1 of a container may never do.
func processEnded(pid int) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
	}
	// The state follows the command name, which is in parentheses.
	_, state, _ := strings.CutLast(string(stat), ") ")
	return strings.HasPrefix(state, "Z")
}

// The CLI has its own process group, so closing the IDE has to end it.
func TestControllerCloseEndsExplainCLI(t *testing.T) {
	ctrl, tab, dir, _ := explainCLIFixture(t, "sleep 300 &\necho $! > DIR/child\necho $$ > DIR/parent\nwait", ":/usr/bin:/bin")
	ctrl.PrepareExplain(tab, 0, 0)
	ctrl.SendExplain()
	pids := map[string]int{}
	waitUntil(t, 5*time.Second, "the CLI and its child", func() bool {
		for _, name := range []string{"child", "parent"} {
			b, _ := os.ReadFile(filepath.Join(dir, name))
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				return false
			}
			pids[name] = pid
		}
		return true
	})
	for name, pid := range pids {
		require.Greater(t, pid, 1, name)
		t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	}

	ctrl.Close()
	assert.ErrorIs(t, syscall.Kill(pids["parent"], 0), syscall.ESRCH, "Close must wait for the CLI")
	waitUntil(t, 5*time.Second, "the child to end", func() bool {
		return processEnded(pids["child"])
	})
}
