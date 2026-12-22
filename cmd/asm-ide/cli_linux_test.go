package main

import (
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// running returns the processes whose executable lies under dir.
func running(t *testing.T, dir string) (exes []string) {
	t.Helper()
	links, err := filepath.Glob("/proc/[0-9]*/exe")
	if err != nil {
		t.Error(err)
	}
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
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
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
	if !<-sent || code != 2 || time.Since(start) > 15*time.Second {
		t.Fatalf("exit %d after %s: %s", code, time.Since(start), stderr)
	}
	if exes := running(t, tmp); len(exes) != 0 {
		t.Errorf("still running: %v", exes)
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}
}
