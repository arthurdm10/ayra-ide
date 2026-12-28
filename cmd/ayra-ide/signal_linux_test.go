package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	ideapp "github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
)

func TestCloseOnSignalStopsAICLI(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGHUP, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			// Keeps a signal the code under test misses from killing the test binary.
			guard := make(chan os.Signal, 1)
			signal.Notify(guard, sig)
			defer signal.Stop(guard)

			bin, tmp := t.TempDir(), t.TempDir()
			pids := filepath.Join(bin, "pids")
			require.NoError(t, os.WriteFile(filepath.Join(bin, "claude"),
				[]byte("#!/bin/sh\nsleep 60 &\necho $$ $! > '"+pids+".new'\nmv '"+pids+".new' '"+pids+"'\nwait\n"), 0o755))
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("TMPDIR", tmp)

			cfg := config.DefaultConfig()
			cfg.AI.Enabled, cfg.AI.Provider = true, config.AIProviderClaude
			ctrl := ideapp.NewController(cfg, "", "", nil, nil, nil)
			t.Cleanup(ctrl.Close)
			tab := ctrl.Snapshot().ActiveTabID
			ctrl.UpdateTabContent(tab, "mov rax, 1")
			ctrl.PrepareExplain(tab, 0, 0)
			ctrl.SendExplain()

			var started []int
			require.Eventually(t, func() bool {
				b, err := os.ReadFile(pids)
				return err == nil && len(b) > 0
			}, 10*time.Second, 10*time.Millisecond, "the CLI did not start")
			b, err := os.ReadFile(pids)
			require.NoError(t, err)
			for f := range strings.FieldsSeq(string(b)) {
				pid, err := strconv.Atoi(f)
				require.NoError(t, err)
				started = append(started, pid)
			}
			require.Len(t, started, 2)
			left, err := os.ReadDir(tmp)
			require.NoError(t, err)
			require.NotEmpty(t, left, "the CLI has a temporary directory")

			exited := make(chan int, 1)
			closeOnSignal(ctrl.Close, func(code int) { exited <- code })
			require.NoError(t, syscall.Kill(os.Getpid(), sig))
			select {
			case code := <-exited:
				assert.Equal(t, 128+int(sig), code)
			case <-time.After(10 * time.Second):
				require.FailNow(t, "the signal did not end the IDE")
			}

			for _, pid := range started {
				// The orphaned child is reaped by init, a moment after its death.
				assert.Eventually(t, func() bool {
					return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
				}, 5*time.Second, 10*time.Millisecond, "process %d is alive", pid)
			}
			left, err = os.ReadDir(tmp)
			require.NoError(t, err)
			assert.Empty(t, left)
		})
	}
}

// The test runs itself as the IDE whose shutdown hangs.
func TestCloseOnSignalSecondSignalExits(t *testing.T) {
	const helper = "AYRA_TEST_HUNG_CLOSE"
	if os.Getenv(helper) != "" {
		closeOnSignal(func() {
			_, _ = os.Stdout.WriteString("closing\n")
			time.Sleep(time.Minute)
		}, os.Exit)
		_, _ = os.Stdout.WriteString("ready\n")
		time.Sleep(time.Minute)
		return
	}

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), helper+"=1")
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	lines := bufio.NewScanner(out)
	for _, want := range []string{"ready", "closing"} {
		require.True(t, lines.Scan(), want)
		require.Equal(t, want, lines.Text())
		require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	}
	start := time.Now()
	_ = cmd.Wait() // reports the signal
	assert.Less(t, time.Since(start), 30*time.Second)
	status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	assert.True(t, status.Signaled(), "%v", cmd.ProcessState)
	assert.Equal(t, syscall.SIGTERM, status.Signal())
}
