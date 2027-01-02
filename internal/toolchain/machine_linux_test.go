package toolchain_test

import (
	"debug/elf"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const (
	bootGAS = `.code16
start:
	movw $message, %si
	hlt
message: .ascii "hi"
.org 510
.word 0xaa55
`
	bootNASM = `bits 16
start:
	mov si, message
	hlt
message: db "hi"
times 510-($-$$) db 0
dw 0xaa55
`
	kernelGAS = `.section .note.pvh, "a", @note
.long 4, 4, 18
.asciz "Xen"
.long boot
.text
.code32
.globl _start
_start:
	nop
boot:
	hlt
.data
value: .long 42
.bss
.skip 4096
`
	kernelNASM = `section .note.pvh note alloc noexec nowrite align=4
dd 4, 4, 18
db "Xen", 0
dd boot
section .text
bits 32
global _start
_start:
	nop
boot:
	hlt
section .data
value: dd 42
section .bss
resb 4096
`
)

// machineBackends returns every assembler with its source for a boot sector and
// for a kernel.
func machineBackends() []struct {
	toolchain.Backend
	boot, kernel string
} {
	return []struct {
		toolchain.Backend
		boot, kernel string
	}{
		{toolchain.GASBackend{}, bootGAS, kernelGAS},
		{toolchain.NASMBackend{}, bootNASM, kernelNASM},
		{toolchain.ClangBackend{}, bootGAS, kernelGAS},
	}
}

func buildMachine(t *testing.T, b toolchain.Backend, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
	t.Helper()
	if !b.Available() {
		t.Skipf("%s not available on PATH", b.Kind())
	}
	br, err := b.Build(t.Context(), req)
	t.Cleanup(func() { _ = br.Cleanup() })
	require.NotNil(t, br)
	return br, err
}

func TestBuildBootSector(t *testing.T) {
	for _, b := range machineBackends() {
		t.Run(string(b.Kind()), func(t *testing.T) {
			br, err := buildMachine(t, b, toolchain.BuildRequest{Source: b.boot, Machine: toolchain.MachineBootSector})
			require.NoError(t, err, "log:\n%s", buildLog(br))
			assert.NotContains(t, br.BuildLog, "warning")

			assert.Equal(t, br.WorkDir, filepath.Dir(br.ImagePath))
			image, err := os.ReadFile(br.ImagePath)
			require.NoError(t, err)
			require.Len(t, image, 1474560)
			assert.Equal(t, []byte{0x55, 0xaa}, image[510:512])
			assert.Equal(t, []byte{0xbe, 0x04, 0x7c}, image[:3], "mov si, message at 0x7c04")

			f, err := elf.Open(br.BinaryPath)
			require.NoError(t, err)
			defer func() { _ = f.Close() }()
			assert.Equal(t, elf.ELFCLASS64, f.Class)
			assert.EqualValues(t, 0x7c00, f.Entry)
		})
	}
}

func TestBuildKernel(t *testing.T) {
	for _, b := range machineBackends() {
		t.Run(string(b.Kind()), func(t *testing.T) {
			br, err := buildMachine(t, b, toolchain.BuildRequest{Source: b.kernel, Machine: toolchain.MachineKernel})
			require.NoError(t, err, "log:\n%s", buildLog(br))
			assert.NotContains(t, br.BuildLog, "warning")
			assert.Empty(t, br.ImagePath)

			f, err := elf.Open(br.BinaryPath)
			require.NoError(t, err)
			defer func() { _ = f.Close() }()
			assert.GreaterOrEqual(t, f.Entry, uint64(0x100000))
			var note bool
			for _, p := range f.Progs {
				note = note || p.Type == elf.PT_NOTE
				if p.Type == elf.PT_LOAD {
					assert.GreaterOrEqual(t, p.Paddr, uint64(0x100000))
				}
			}
			assert.True(t, note, "QEMU finds the entry through a PT_NOTE segment")
		})
	}
}

func TestBuildBootSectorWithoutSignature(t *testing.T) {
	for _, source := range []string{".code16\nhlt\n", ".code16\nhlt\n.org 600\n"} {
		br, err := buildMachine(t, toolchain.GASBackend{}, toolchain.BuildRequest{Source: source, Machine: toolchain.MachineBootSector})
		require.Error(t, err)
		assert.Contains(t, br.BuildLog, "the BIOS will not boot this: bytes 510 and 511 must be 55 AA")
		assert.Empty(t, br.WorkDir)
	}
}

// The BIOS loads one sector; the rest must be in the image to be read from disk.
func TestBuildBootSectorKeepsLaterSectors(t *testing.T) {
	source := bootGAS + ".ascii \"second\"\n.data\n.ascii \"data\"\n.bss\n.skip 64\n"
	br, err := buildMachine(t, toolchain.GASBackend{}, toolchain.BuildRequest{Source: source, Machine: toolchain.MachineBootSector})
	require.NoError(t, err, "log:\n%s", buildLog(br))
	image, err := os.ReadFile(br.ImagePath)
	require.NoError(t, err)
	require.Len(t, image, 1474560)
	assert.Equal(t, "second", string(image[512:518]))
	assert.Contains(t, string(image[518:1024]), "data")
	assert.Contains(t, br.BuildLog, "the BIOS loads only the first 512 bytes: load the other ")
	assert.Contains(t, br.BuildLog, " bytes with int 0x13")

	br, err = buildMachine(t, toolchain.GASBackend{}, toolchain.BuildRequest{Source: bootGAS, Machine: toolchain.MachineBootSector})
	require.NoError(t, err)
	assert.NotContains(t, br.BuildLog, "int 0x13")
}

func TestBuildMachineWithOwnLinkerScript(t *testing.T) {
	dir := t.TempDir()
	script := "SECTIONS { . = 0x7c00; .text : { *(.text) } own_symbol = .; }\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "own.ld"), []byte(script), 0o600))
	for _, flags := range [][]string{{"-T", "own.ld"}, {"-Town.ld"}, {"--script=own.ld"}, {"--script", "own.ld"}} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			br, err := buildMachine(t, toolchain.GASBackend{}, toolchain.BuildRequest{
				Source: bootGAS, WorkDir: dir, ExtraLink: flags, Machine: toolchain.MachineBootSector,
			})
			require.NoError(t, err, "log:\n%s", buildLog(br))
			f, err := elf.Open(br.BinaryPath)
			require.NoError(t, err)
			defer func() { _ = f.Close() }()
			syms, err := f.Symbols()
			require.NoError(t, err)
			var names []string
			for _, s := range syms {
				names = append(names, s.Name)
			}
			assert.Contains(t, names, "own_symbol")
			assert.NotEmpty(t, br.ImagePath)
		})
	}

	// -Ttext is an address, so Ayra's script stays in use.
	br, err := buildMachine(t, toolchain.GASBackend{}, toolchain.BuildRequest{
		Source: bootGAS, ExtraLink: []string{"-Ttext=0x7c00"}, Machine: toolchain.MachineBootSector,
	})
	require.NoError(t, err, "log:\n%s", buildLog(br))
	assert.NotContains(t, br.BuildLog, "warning")
}

func TestBuildBootSectorExplainsOrg(t *testing.T) {
	const hint = "remove `org`: Ayra links boot sectors at 0x7c00"
	for _, org := range []string{"org 0x7c00", "[ORG 0x7c00]"} {
		br, err := buildMachine(t, toolchain.NASMBackend{}, toolchain.BuildRequest{
			Source: org + "\n" + bootNASM, Machine: toolchain.MachineBootSector,
		})
		require.Error(t, err)
		assert.Contains(t, br.BuildLog, hint)
	}
	br, err := buildMachine(t, toolchain.NASMBackend{}, toolchain.BuildRequest{Source: "organize\n nope 1", Machine: toolchain.MachineBootSector})
	require.Error(t, err)
	assert.NotContains(t, br.BuildLog, hint)
	br, err = buildMachine(t, toolchain.NASMBackend{}, toolchain.BuildRequest{Source: "org 0x7c00\n"})
	require.Error(t, err)
	assert.NotContains(t, br.BuildLog, hint, "only machine builds have a fixed address")
}
