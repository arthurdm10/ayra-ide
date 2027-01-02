package debug

import (
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// decodeSource is instructions a boot sector or kernel uses, for 16 and 32-bit
// code.
const decodeSource = `start:
	cli
	cld
	xor %ax, %ax
	mov %ax, %ds
	mov $0x7000, %sp
	mov $0x7000, %esp
	lgdt 0x7c98
	lidt 0x7c98
	mov %cr0, %eax
	or $1, %eax
	mov %eax, %cr0
	in $0x92, %al
	out %al, $0x92
	in %dx, %al
	out %ax, %dx
	int $0x10
	int3
	rep stosl
	rep movsb
	lodsb
	test %al, %al
	jz start
	jne start
	jmp start
	call start
	loop start
	push %ds
	pop %es
	pushf
	popf
	pusha
	popa
	rdmsr
	wrmsr
	cpuid
	ltr %ax
	mov %eax, 4(%ebx)
	movzbl %al, %eax
	inc %eax
	dec %ebx
	iret
	ret
	lret
	hlt
`

func TestDecodeMachineCode(t *testing.T) {
	suffix := regexp.MustCompile(`[bwl]$`)
	for bits, arch := range map[int]string{16: "i8086", 32: "i386"} {
		t.Run(arch, func(t *testing.T) {
			directive := map[int]string{16: ".code16\n", 32: ".code32\n"}[bits]
			br, err := toolchain.GASBackend{}.Build(t.Context(), toolchain.BuildRequest{
				Source: directive + decodeSource, Machine: toolchain.MachineKernel, ExtraLink: []string{"-e", "start"},
			})
			t.Cleanup(func() { _ = br.Cleanup() })
			require.NoError(t, err, br.BuildLog)
			f, err := elf.Open(br.BinaryPath)
			require.NoError(t, err)
			defer func() { _ = f.Close() }()
			text := f.Section(".text")
			code, err := text.Data()
			require.NoError(t, err)

			out, err := exec.Command("objdump", "-d", "-w", "-m", arch, "-j", ".text", br.BinaryPath).Output()
			require.NoError(t, err)
			var want []string
			for line := range strings.Lines(string(out)) {
				if f := strings.Split(strings.TrimSpace(line), "\t"); len(f) == 3 {
					want = append(want, f[0]+" "+strings.TrimSpace(f[1])+" "+suffix.ReplaceAllString(mnemonicOf(f[2]), ""))
				}
			}
			table := loadLineTable(br.BinaryPath)
			require.NotEmpty(t, table)
			var got []string
			for _, dl := range decodeWindow(code, text.Addr, bits, "att", table, text.Addr, loadELFSymbols(br.BinaryPath)) {
				got = append(got, fmt.Sprintf("%x: ", dl.Address)+dl.Opcodes+" "+suffix.ReplaceAllString(mnemonicOf(dl.Text), ""))
				assert.Positive(t, dl.Line)
			}
			assert.Equal(t, want, got)
		})
	}
}

func TestDecodeWindow(t *testing.T) {
	table := lineTable{{0x7c00, "a.s", 1}, {0x7c02, "a.s", 2}, {0x7c04, "a.s", 3}, {0x7c06, "", 0}}
	syms := &elfSymbols{segs: []elfSeg{{vaddr: 0x7c00, memsz: 0x200, exec: true}}, syms: []elfSym{{name: "start", value: 0x7c00}}}

	// 0f ff at line 2 is no instruction, and decoding starts again at line 3.
	lines := decodeWindow([]byte{0x31, 0xc0, 0x0f, 0xff, 0xeb, 0xfa, 0x90}, 0x7c00, 16, "att", table, 0x7c00, syms)
	require.Len(t, lines, 5)
	assert.Equal(t, "(bad)", lines[1].Text)
	assert.Equal(t, "(bad)", lines[2].Text)
	assert.Equal(t, []int{1, 2, 2, 3, 0}, []int{lines[0].Line, lines[1].Line, lines[2].Line, lines[3].Line, lines[4].Line})
	assert.Equal(t, "start", lines[3].Func)
	assert.Equal(t, uint64(4), lines[3].Offset)
	assert.Contains(t, lines[3].Text, "0x7c00 <start>")
	assert.Equal(t, "eb fa", lines[3].Opcodes)

	// e9 would read into the next line, and into the program counter.
	lines = decodeWindow([]byte{0x31, 0xe9, 0x90, 0x90}, 0x7c00, 16, "intel", lineTable{{0x7c00, "a.s", 1}, {0x7c01, "a.s", 2}}, 0x7c02, syms)
	assert.Equal(t, []uint64{0x7c00, 0x7c01, 0x7c02, 0x7c03}, []uint64{lines[0].Address, lines[1].Address, lines[2].Address, lines[3].Address})
	assert.Equal(t, "nop", lines[2].Text)
	assert.Empty(t, decodeWindow(nil, 0x7c00, 16, "att", nil, 0x7c00, nil))
}

// ExplainBranch has to know the names the decoder prints.
func TestDecodedBranchesAreExplained(t *testing.T) {
	flags := []FlagEntry{{Name: "ZF", Set: true}}
	for op := byte(0x70); op < 0x80; op++ {
		for _, flavor := range []string{"att", "intel"} {
			lines := decodeWindow([]byte{op, 0x02}, 0x7c00, 16, flavor, nil, 0x7c00, nil)
			require.Len(t, lines, 1)
			_, ok := ExplainBranch(lines[0].Text, flags, nil)
			assert.True(t, ok, lines[0].Text)
		}
	}
	lines := decodeWindow([]byte{0xe3, 0x02, 0xe2, 0x02}, 0x7c00, 16, "att", nil, 0x7c00, nil)
	require.Len(t, lines, 2)
	_, ok := ExplainBranch(lines[0].Text, flags, nil)
	assert.True(t, ok, lines[0].Text)
	assert.Equal(t, "loop 0x7c06", lines[1].Text, "GDB adds no size")
}

func TestLoadLineTable(t *testing.T) {
	for _, tt := range []struct {
		backend toolchain.Backend
		src     string
	}{
		{toolchain.GASBackend{}, ".code16\nstart: nop\n\njmp start\n" + bootTail},
		{toolchain.ClangBackend{}, ".code16\nstart: nop\n\njmp start\n" + bootTail},
		{toolchain.NASMBackend{}, "bits 16\nstart: nop\n\njmp start\ntimes 510-($-$$) db 0\ndw 0xaa55\n"},
	} {
		t.Run(string(tt.backend.Kind()), func(t *testing.T) {
			if !tt.backend.Available() {
				t.Skip("not installed")
			}
			src := filepath.Join(t.TempDir(), "boot.s")
			require.NoError(t, os.WriteFile(src, []byte(tt.src), 0o600))
			br, err := tt.backend.Build(t.Context(), toolchain.BuildRequest{SourcePath: src, WorkDir: filepath.Dir(src), Machine: toolchain.MachineBootSector})
			t.Cleanup(func() { _ = br.Cleanup() })
			require.NoError(t, err, br.BuildLog)
			table := loadLineTable(br.BinaryPath)
			for addr, line := range map[uint64]int{0x7c00: 2, 0x7c01: 4, 0x7c02: 4, 0x7bff: 0, 0x9000: 0} {
				file, got := table.lookup(addr)
				assert.Equal(t, line, got, "%#x", addr)
				if line > 0 {
					assert.Equal(t, src, file)
				}
			}
			assert.True(t, table.starts(0x7c01))
			assert.False(t, table.starts(0x7c02))
		})
	}
	assert.Nil(t, loadLineTable("/nonexistent"))
}

const bootTail = ".org 510\n.word 0xaa55\n"
