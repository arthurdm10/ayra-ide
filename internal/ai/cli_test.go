//go:build linux

package ai

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cliFake puts an executable shell script called name first on PATH.
func cliFake(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func cliRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

// cliPID reads a process ID a script wrote and kills that process when the
// test ends, in case the code under test did not.
func cliPID(t *testing.T, path string) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(cliRead(t, path)))
	require.NoError(t, err)
	require.Greater(t, pid, 1)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

func cliRequireGone(t *testing.T, pid int) {
	t.Helper()
	require.Eventually(t, func() bool {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}, 5*time.Second, 10*time.Millisecond)
}

func TestLookupCLI(t *testing.T) {
	for provider, name := range map[string]string{"claude": "Claude Code", "codex": "Codex"} {
		c, ok := LookupCLI(provider)
		require.True(t, ok, provider)
		assert.Equal(t, name, c.Name)
		assert.Equal(t, provider, c.Command)
		assert.NotEmpty(t, c.Note)
	}
	for _, provider := range []string{"http", "", "/bin/sh"} {
		_, ok := LookupCLI(provider)
		assert.False(t, ok, provider)
	}
}

func TestCLICompleteArguments(t *testing.T) {
	const system, user = "be brief", "mov rax, 1 ; $(secret) `tick`"
	tests := []struct {
		provider string
		args     []string
		stdin    string
	}{
		{
			"claude",
			[]string{"-p", "--tools", "", "--safe-mode", "--strict-mcp-config", "--no-session-persistence", "--system-prompt", system},
			user,
		},
		{
			"codex",
			[]string{"exec", "--sandbox", "read-only", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check", "--color", "never", "-"},
			system + "\n\n" + user,
		},
	}
	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			rec := t.TempDir()
			cliFake(t, tt.provider, "R='"+rec+"'\n"+
				`printf '%s\0' "$@" > "$R/args"
cat > "$R/stdin"
pwd > "$R/pwd"
ls -A > "$R/ls"
tr '\0' '\n' < /proc/$$/environ > "$R/env"
echo ' the answer '`)
			t.Setenv("AYRA_AI_API_KEY", "sk-secret")
			here, err := os.Getwd()
			require.NoError(t, err)
			t.Setenv("OLDPWD", here)
			c, ok := LookupCLI(tt.provider)
			require.True(t, ok)

			got, err := c.Complete(t.Context(), system, user)
			require.NoError(t, err)
			assert.Equal(t, "the answer", got)

			args := strings.Split(strings.TrimSuffix(cliRead(t, filepath.Join(rec, "args")), "\x00"), "\x00")
			assert.Equal(t, tt.args, args)
			for _, a := range args {
				assert.NotContains(t, a, user)
			}
			assert.Equal(t, tt.stdin, cliRead(t, filepath.Join(rec, "stdin")))

			dir := strings.TrimSpace(cliRead(t, filepath.Join(rec, "pwd")))
			assert.NotEqual(t, here, dir)
			assert.Empty(t, cliRead(t, filepath.Join(rec, "ls")))
			assert.NoDirExists(t, dir)

			env := cliRead(t, filepath.Join(rec, "env"))
			assert.NotContains(t, env, "AYRA_AI_API_KEY")
			assert.NotContains(t, env, "OLDPWD=")
			assert.NotContains(t, env, here, "the environment names the project directory")
		})
	}
}

func TestCLICompleteErrors(t *testing.T) {
	claude, ok := LookupCLI("claude")
	require.True(t, ok)

	t.Run("not installed", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, err := claude.Complete(t.Context(), "s", "u")
		require.ErrorIs(t, err, exec.ErrNotFound)
		assert.ErrorContains(t, err, "Claude Code is not installed")
	})

	t.Run("relative PATH", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho hi\n"), 0o755))
		t.Chdir(filepath.Dir(dir))
		t.Setenv("PATH", filepath.Base(dir))
		_, err := claude.Complete(t.Context(), "s", "u")
		require.ErrorIs(t, err, exec.ErrDot)
		assert.NotContains(t, err.Error(), "not installed")
	})

	tests := []struct {
		name, script string
		want         []string
	}{
		{"stderr", "echo ignored; echo 'Please run /login' >&2; exit 1", []string{"Claude Code: Please run /login"}},
		{"stdout only", "echo 'no credit left'; exit 1", []string{"Claude Code: no credit left"}},
		{"silent", "exit 3", []string{"Claude Code: exit status 3"}},
		{"blank answer", "echo; echo '  '", []string{"Claude Code returned no text"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cliFake(t, "claude", tt.script)
			_, err := claude.Complete(t.Context(), "s", "u")
			require.Error(t, err)
			for _, want := range tt.want {
				assert.ErrorContains(t, err, want)
			}
		})
	}

	// Codex warns on stderr before it says why it failed.
	cut := []struct{ name, script, want string }{
		{"codex warnings first", "printf '%0299d\\n' 0 >&2; echo 'ERROR: Not logged in' >&2", strings.Repeat("0", 299) + "\nERROR: Not logged in"},
		{"starts at a whole line", "i=0; while [ $i -lt 100 ]; do echo \"warning $i: ................................................\" >&2; i=$((i+1)); done; echo 'ERROR: Not logged in' >&2", ""},
		{"one long line", "head -c 6000 /dev/zero | tr '\\0' x >&2", strings.Repeat("x", 400)},
		{"stdout tail", "head -c 6000 /dev/zero | tr '\\0' x; echo END", strings.Repeat("x", 397) + "END"},
		{"rune boundary", "printf '\\303\\251' >&2; head -c 399 /dev/zero | tr '\\0' x >&2", strings.Repeat("x", 399)},
	}
	for _, tt := range cut {
		t.Run(tt.name, func(t *testing.T) {
			cliFake(t, "codex", tt.script+"; exit 1")
			codex, ok := LookupCLI("codex")
			require.True(t, ok)
			_, err := codex.Complete(t.Context(), "s", "u")
			require.Error(t, err)
			if tt.want != "" {
				assert.Equal(t, "Codex: "+tt.want, err.Error())
				return
			}
			assert.True(t, strings.HasPrefix(err.Error(), "Codex: warning "), err.Error())
			assert.True(t, strings.HasSuffix(err.Error(), "\nERROR: Not logged in"), err.Error())
			assert.LessOrEqual(t, len(err.Error()), len("Codex: ")+400)
		})
	}

	t.Run("too much output", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "pid")
		cliFake(t, "claude", "echo $$ > '"+pidFile+"'; head -c 2097152 /dev/zero; exec sleep 60")
		start := time.Now()
		_, err := claude.Complete(t.Context(), "s", "u")
		pid := cliPID(t, pidFile)
		require.ErrorContains(t, err, "over 1 MiB")
		assert.NotErrorIs(t, err, context.Canceled)
		assert.Less(t, time.Since(start), 10*time.Second)
		cliRequireGone(t, pid)
	})
}

func TestCLICompleteKillsWhatIsLeft(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	cliFake(t, "claude", "sleep 60 & echo $! > '"+pidFile+"'; echo done")
	c, ok := LookupCLI("claude")
	require.True(t, ok)

	got, err := c.Complete(t.Context(), "s", "u")
	pid := cliPID(t, pidFile)
	require.NoError(t, err)
	assert.Equal(t, "done", got)
	cliRequireGone(t, pid)
}

func TestCLICompleteCancelKillsChildren(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	cliFake(t, "claude", "sleep 60 & echo $! > '"+pidFile+".tmp'; mv '"+pidFile+".tmp' '"+pidFile+"'; wait")
	c, ok := LookupCLI("claude")
	require.True(t, ok)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := c.Complete(ctx, "s", "u")
		done <- err
	}()
	require.Eventually(t, func() bool {
		_, err := os.Stat(pidFile)
		return err == nil
	}, 5*time.Second, 10*time.Millisecond)
	pid := cliPID(t, pidFile)
	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "Complete did not return after cancel")
	}
	cliRequireGone(t, pid)
}
