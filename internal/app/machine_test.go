package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// machineProject opens a boot sector project whose build and debugger are fake.
// qemu is the script that stands in for QEMU, "" for none.
func machineProject(t *testing.T, dbg *fakeDebugEngine, qemu string) (*Controller, *fakeBackend) {
	t.Helper()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	backend.buildFn = func(_ context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		dir := filepath.Join(backend.baseDir, "build")
		return &toolchain.BuildResult{
			Assembler: backend.kind, WorkDir: dir, SourcePath: req.SourcePath,
			BinaryPath: filepath.Join(dir, "main"), ImagePath: filepath.Join(dir, "boot.img"),
		}, os.MkdirAll(dir, 0o700)
	}
	bin := t.TempDir()
	if qemu != "" {
		require.NoError(t, os.WriteFile(filepath.Join(bin, debug.QEMU), []byte("#!/bin/sh\n"+qemu), 0o700))
	}
	t.Setenv("PATH", bin)
	c := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	t.Cleanup(c.Close)
	openProject(t, c, "boot.s", "hlt\n", workspace.ProjectConfig{Assembler: "gas", EntryFile: "boot.s", Machine: workspace.MachineBootSector})
	return c, backend
}

func idle(t *testing.T, c *Controller) StateSnapshot {
	t.Helper()
	waitUntil(t, 10*time.Second, "the command to end", func() bool { return !c.Snapshot().Busy })
	return c.Snapshot()
}

func TestMachineDebug(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{RIP: 0xf1234, Machine: &debug.MachineState{Bits: 16}})}
	c, backend := machineProject(t, dbg, "exit 0")
	c.StartDebug("", "boot.s")
	waitUntil(t, 5*time.Second, "the first stop", func() bool { return c.Snapshot().DebugState == DebugStopped })
	assert.Equal(t, toolchain.MachineBootSector, backend.getLastReq().Machine)
	require.NotNil(t, dbg.getLastSpec().Machine)
	assert.Equal(t, filepath.Join(backend.baseDir, "build", "boot.img"), dbg.getLastSpec().Machine.Image)
	assert.Equal(t, "Paused @ 0xf1234 (stopped in the BIOS)", c.Snapshot().StatusText)

	for _, tt := range []struct {
		snap debug.Snapshot
		want string
	}{
		{debug.Snapshot{RIP: 0x9000, Machine: &debug.MachineState{}}, "Paused @ 0x9000 (stopped outside your program)"},
		{debug.Snapshot{RIP: 0x9000, Machine: &debug.MachineState{}, StopReason: "cpu-reset"}, "CPU reset (triple fault) @ 0x9000 (stopped outside your program)"},
		{debug.Snapshot{RIP: 0x9000}, "Paused @ 0x9000 (no source)"},
	} {
		dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: tt.snap})
		waitUntil(t, 5*time.Second, tt.want, func() bool { return c.Snapshot().StatusText == tt.want })
	}
	dbg.send(debug.Event{Kind: debug.EventExited, ExitCode: 33})
	waitUntil(t, 5*time.Second, "the exit", func() bool { return c.Snapshot().StatusText == "Machine stopped (33)" })
	assert.Contains(t, strings.Join(c.Snapshot().Logs, "\n"), "the machine stopped (QEMU exit status 33)")
}

func TestMachineRun(t *testing.T) {
	c, _ := machineProject(t, &fakeDebugEngine{available: true}, `printf '\033[2J\033[1;1HHello\r\n'; echo "$@"; exit 33`)
	c.RunBuildAndExec("", "boot.s")
	snap := idle(t, c)
	logs := strings.Join(snap.Logs, "\n")
	assert.Equal(t, "Machine stopped (33)", snap.StatusText, logs)
	assert.Contains(t, snap.Logs, "│ Hello")
	assert.Contains(t, logs, "file=./boot.img")
	assert.NotContains(t, logs, "-no-shutdown")
	assert.Contains(t, logs, "Debug shows where")
}

func TestMachineWithoutQEMU(t *testing.T) {
	c, backend := machineProject(t, &fakeDebugEngine{available: true}, "")
	for _, start := range []func(string, string){c.RunBuildAndExec, c.StartDebug} {
		start("", "boot.s")
		snap := idle(t, c)
		assert.Equal(t, "QEMU not installed", snap.StatusText)
		assert.Contains(t, strings.Join(snap.Logs, "\n"), "qemu-system-x86")
		assert.Equal(t, DebugIdle, snap.DebugState)
	}
	assert.Zero(t, backend.buildCounter)
}

func TestMachineRefusals(t *testing.T) {
	c, backend := machineProject(t, &fakeDebugEngine{available: true}, "exit 0")
	c.RunTestcases("", "boot.s")
	c.RecordAndReplay("", "boot.s")
	snap := idle(t, c)
	assert.Equal(t, "Not available for a boot-sector project", snap.StatusText)
	logs := strings.Join(snap.Logs, "\n")
	assert.Contains(t, logs, "[test] testcases: only for Linux programs")
	assert.Contains(t, logs, "[rr] Record and Replay: only for Linux programs")
	assert.Zero(t, backend.buildCounter)

	// A scratch tab is an ordinary program.
	c.NewScratchTab("")
	c.StartDebug("nop\n", c.Snapshot().ActiveTabID)
	waitUntil(t, 5*time.Second, "the build", func() bool { return backend.getLastReq().Source != "" })
	assert.Empty(t, backend.getLastReq().Machine)
}

func TestEscapeFilter(t *testing.T) {
	const in = "a\x1b[2J\x1b[1;31mb\x1b(Bc\x1b7d\x1b[?25l\r\ne\x1b"
	for size := 1; size <= len(in); size++ { // however the reads split it
		var f escapeFilter
		var out strings.Builder
		for rest := in; rest != ""; {
			n := min(size, len(rest))
			out.Write(f.strip([]byte(rest[:n])))
			rest = rest[n:]
		}
		assert.Equal(t, "abcd\r\ne", out.String(), "in reads of %d", size)
	}
}

func TestScreenLines(t *testing.T) {
	cells := make([]uint16, debug.ScreenRows*debug.ScreenCols)
	for i, ch := range []byte{'A', 0, 0xb0, 1, 0x7f, 0x82, ' '} {
		cells[i] = 0x1f00 | uint16(ch)
	}
	cells[len(cells)-1] = 'z'
	lines := ScreenLines(cells)
	require.Len(t, lines, debug.ScreenRows)
	assert.Equal(t, "A ░☺⌂é", lines[0], "code page 437, without the colors and the spaces at the end")
	assert.Empty(t, lines[1])
	assert.Equal(t, strings.Repeat(" ", debug.ScreenCols-1)+"z", lines[debug.ScreenRows-1])
	assert.Nil(t, ScreenLines(nil))
}

// The Stack tab of a machine names the registers of its mode, whose rows hold
// offsets when a segment has a base.
func TestMemoryNamesOfAMachine(t *testing.T) {
	snap := debug.Snapshot{RSP: 0x97c00, RIP: 0x7c10, Registers: []debug.RegisterEntry{{Name: "RSP", Value: 0x7c00}, {Name: "RIP", Value: 0x10}}}
	for _, expr := range []string{"sp+2", "$sp+2", "esp+2", "rsp+2", "ip", "$eip"} {
		snap.Machine = &debug.MachineState{Bits: 16}
		want := uint64(0x97c02)
		if strings.HasSuffix(expr, "ip") {
			want = 0x7c10
		}
		addr, engine, err := ResolveAddressExpr(expr, snap)
		require.NoError(t, err, expr)
		assert.False(t, engine, expr)
		assert.Equal(t, want, addr, expr)
	}
	snap.Machine = nil
	_, engine, err := ResolveAddressExpr("sp", snap)
	require.NoError(t, err)
	assert.True(t, engine, "a symbol of a Linux program")
}
