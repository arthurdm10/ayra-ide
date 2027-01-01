//go:build linux && qemu

package app

import (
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
	c.StepDebug("continue")
	answer()

	c.ClearLogs()
	c.RunBuildAndExec("", "boot.s")
	answer()
	t.Log(logs())
}
