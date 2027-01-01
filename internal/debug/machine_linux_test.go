package debug

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func TestQEMUArgs(t *testing.T) {
	boot := strings.Join(QEMUArgs(MachineSpec{Image: "/tmp/b,snapshot=on/boot.img"}, "/tmp/b,snapshot=on/main", "/dev/pts/7"), " ")
	assert.Contains(t, boot, "-accel tcg")
	assert.Contains(t, boot, "-nic none")
	assert.Contains(t, boot, "-serial /dev/pts/7")
	assert.True(t, strings.HasSuffix(boot, "-drive file=./boot.img,format=raw"), boot)
	assert.NotContains(t, boot, "snapshot")
	assert.NotContains(t, boot, "-no-shutdown", "Run has to end when the machine powers off")

	kernel := strings.Join(QEMUArgs(MachineSpec{}, "/tmp/b/main", ""), " ")
	assert.Contains(t, kernel, "-serial stdio")
	assert.True(t, strings.HasSuffix(kernel, "-kernel ./main"), kernel)

	comma := strings.Join(QEMUArgs(MachineSpec{Image: "/tmp/a,b"}, "", ""), " ")
	assert.Contains(t, comma, "file=./a,,b,format=raw")
}

func TestMachineSpecRefusals(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "main")
	require.NoError(t, os.WriteFile(bin, []byte("not ELF"), 0o600))
	eng := NewGDBEngine()
	t.Cleanup(eng.Stop)

	_, err := eng.Start(t.Context(), LaunchSpec{BinaryPath: bin, Machine: &MachineSpec{Image: "boot.img"}, ReplayTrace: "/trace"})
	require.ErrorContains(t, err, "an rr recording cannot run on an emulated machine")

	t.Setenv("PATH", t.TempDir())
	_, err = eng.Start(t.Context(), LaunchSpec{BinaryPath: bin, Machine: &MachineSpec{Image: "boot.img"}})
	require.ErrorContains(t, err, "qemu-system-x86_64 not found on PATH")
}

const pvhNote = `.section .note.pvh, "a", @note
.long 4, 4, 18
.asciz "Xen"
.long boot
`

func TestMachineEntry(t *testing.T) {
	build := func(source string) string {
		br, err := toolchain.GASBackend{}.Build(t.Context(), toolchain.BuildRequest{Source: source, Machine: toolchain.MachineKernel})
		t.Cleanup(func() { _ = br.Cleanup() })
		require.NoError(t, err)
		return br.BinaryPath
	}
	const code = ".text\n.code32\n.globl _start\n_start: nop\nboot: hlt\n"

	entry, err := machineEntry(MachineSpec{Image: "boot.img"}, "")
	require.NoError(t, err)
	assert.Equal(t, uint64(0x7c00), entry)

	bin := build(pvhNote + code)
	entry, err = machineEntry(MachineSpec{}, bin)
	require.NoError(t, err)
	assert.Equal(t, loadELFSymbols(bin).entry+1, entry, "the note names boot, not _start")

	_, err = machineEntry(MachineSpec{}, build(code))
	require.ErrorContains(t, err, "no PVH note")
	_, err = machineEntry(MachineSpec{}, build(".section .note.pvh, \"a\", @note\n.long 4, 0xffffffff, 18\n.asciz \"Xen\"\n"+code))
	require.ErrorContains(t, err, "no PVH note")
}
