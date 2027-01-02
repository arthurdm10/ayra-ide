//go:build linux && qemu

package app

import (
	"fmt"
	"os"
	"regexp"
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

// echoSector prints a line with the BIOS, waits for Enter and powers off.
const echoSector = `.code16
start:
	xor %ax, %ax
	mov %ax, %ds
	mov $text, %si
next:
	lodsb
	test %al, %al
	jz wait
	mov $0x0e, %ah
	int $0x10
	jmp next
wait:
	xor %ax, %ax
	int $0x16
	cmp $13, %al
	jne wait
	mov $0x604, %dx
	mov $0x2000, %ax
	out %ax, %dx
	hlt
text: .asciz "Hello from the boot sector\r\n"
.org 510
.word 0xaa55
`

func TestQEMUProject(t *testing.T) {
	c := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{toolchain.GASBackend{}}, debug.NewGDBEngine(), nil)
	t.Cleanup(c.Close)
	openProject(t, c, "boot.s", echoSector, workspace.ProjectConfig{Assembler: "gas", EntryFile: "boot.s", Machine: workspace.MachineBootSector})
	logs := func() string { return strings.Join(c.Snapshot().Logs, "\n") }
	answer := func() {
		t.Helper()
		waitUntil(t, 15*time.Second, "the text", func() bool {
			return strings.Contains(logs(), "│ Hello from the boot sector\n") || strings.HasSuffix(logs(), "│ Hello from the boot sector")
		})
		time.Sleep(200 * time.Millisecond) // the BIOS drops keys typed before it polls the port
		require.NoError(t, c.SendConsoleInput(""))
		waitUntil(t, 15*time.Second, "the end: "+logs(), func() bool { return strings.HasPrefix(c.Snapshot().StatusText, "Machine stopped") })
		assert.NotContains(t, logs(), "\x1b")
	}

	c.StartDebug("", "boot.s")
	waitUntil(t, 20*time.Second, "the first stop", func() bool { return c.Snapshot().DebugState == DebugStopped })
	assert.Equal(t, "Paused @ line 3 (RIP 0x7c00)", c.Snapshot().StatusText, logs())
	assert.NotContains(t, logs(), "deprecated", "QEMU warns about an option")
	c.StepDebug("continue")
	waitUntil(t, 15*time.Second, "the text", func() bool { return strings.Contains(logs(), "Hello from") })
	before, _, _ := strings.Cut(echoSector, "cmp $13")
	line0 := strings.Count(before, "\n")
	c.ToggleBreakpoint("boot.s", line0) // while it waits for a key
	waitUntil(t, 5*time.Second, "the breakpoint", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.bpSent == c.bpWant
	})
	assert.Equal(t, DebugRunning, c.Snapshot().DebugState)
	time.Sleep(200 * time.Millisecond) // as in answer
	require.NoError(t, c.SendConsoleInput(""))
	waitUntil(t, 15*time.Second, "the stop", func() bool { return c.Snapshot().DebugState == DebugStopped })
	assert.Contains(t, c.Snapshot().StatusText, fmt.Sprintf("line %d ", line0+1))
	assert.NotContains(t, logs(), "SIGINT")
	c.StepDebug("continue")
	waitUntil(t, 15*time.Second, "the end", func() bool { return strings.HasPrefix(c.Snapshot().StatusText, "Machine stopped") })

	c.ClearLogs()
	c.RunBuildAndExec("", "boot.s")
	answer()
	t.Log(logs())
}

// The programs in docs/bare-metal.md do what the page says.
func TestQEMUDocPrograms(t *testing.T) {
	doc, err := os.ReadFile("../../docs/bare-metal.md")
	require.NoError(t, err)
	programs := regexp.MustCompile("(?s)```asm (gas|nasm) (\\S+)\n(.*?)```").FindAllStringSubmatch(string(doc), -1)
	require.Len(t, programs, 4)
	for _, p := range programs {
		t.Run(p[1]+" "+p[2], func(t *testing.T) {
			t.Parallel()
			c := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{toolchain.GASBackend{}, toolchain.NASMBackend{}}, debug.NewGDBEngine(), nil)
			t.Cleanup(c.Close)
			openProject(t, c, "boot.s", p[3], workspace.ProjectConfig{Assembler: p[1], EntryFile: "boot.s", Machine: p[2]})
			logs := func() string { return strings.Join(c.Snapshot().Logs, "\n") }
			if p[2] == workspace.MachineBootSector {
				c.RunBuildAndExec("", "boot.s")
				waitUntil(t, 20*time.Second, "the end", func() bool { return strings.HasPrefix(c.Snapshot().StatusText, "Machine stopped") })
				assert.Contains(t, c.Snapshot().StatusText, "33")
				assert.Contains(t, logs(), "Loaded from sector 2")
				return
			}
			c.StartDebug("", "boot.s")
			waitUntil(t, 20*time.Second, "the first stop", func() bool { return c.Snapshot().DebugState == DebugStopped })
			assert.Equal(t, "32-bit protected", c.Snapshot().Debug.Machine.Mode(), logs())
			c.StepDebug("continue")
			waitUntil(t, 15*time.Second, "the serial output", func() bool { return strings.Contains(logs(), "│ K") })
			c.InterruptDebug()
			waitUntil(t, 15*time.Second, "the pause", func() bool { return c.Snapshot().DebugState == DebugStopped })
			assert.Regexp(t, "^OK", ScreenLines(c.Snapshot().Debug.Machine.Screen)[0])
		})
	}
}
