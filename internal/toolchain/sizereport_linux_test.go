package toolchain_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const sizeNASM = `section .data
msg: db "hi", 10
buf: times 4 db 0
section .text
global _start
_start:
    mov ecx, 3
.loop:
    add rax, rcx
    mov rdi, 0x1122334455667788
    dec rcx
    jnz .loop
    call helper
    mov eax, 60
    xor edi, edi
    syscall
helper:
    lea rsi, [rel msg]
    inc rbx
    ret
`

func nasmReport(t *testing.T) toolchain.SizeReport {
	t.Helper()
	backend := toolchain.NASMBackend{}
	if !backend.Available() {
		t.Skip("nasm/ld not available on PATH")
	}
	br, err := backend.Build(t.Context(), toolchain.BuildRequest{Source: sizeNASM})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	require.NoError(t, err, "build:\n%s", buildLog(br))
	r, err := toolchain.AnalyzeSizes(br.BinaryPath)
	require.NoError(t, err)
	return r
}

// stripAddrs drops addresses, which depend on the linker's layout.
func stripAddrs(r toolchain.SizeReport) (sections, symbols []string) {
	for _, s := range r.Sections {
		sections = append(sections, fmt.Sprintf("%s %s %d", s.Name, s.Kind, s.Size))
	}
	for _, s := range r.Symbols {
		symbols = append(symbols, fmt.Sprintf("%s %s %d", s.Name, s.Section, s.Size))
	}
	return sections, symbols
}

func TestAnalyzeSizesNASM(t *testing.T) {
	r := nasmReport(t)
	sections, symbols := stripAddrs(r)
	assert.True(t, slices.Equal(sections, []string{".text code 48", ".data data 7"}), "sections = %q", sections)
	want := []string{"_start .text 37", "helper .text 11", "buf .data 4", "msg .data 3"}
	assert.True(t, slices.Equal(symbols, want), "symbols = %q", symbols)
	assert.Equal(t, uint64(55), r.Total)
	assert.Equal(t, 1, r.Schema)
}

func TestAnalyzeSizesGASWithBSS(t *testing.T) {
	br := buildGAS(t, ".global _start\n.bss\nbuf: .space 64\n.text\n_start: ret\n")
	r, err := toolchain.AnalyzeSizes(br.BinaryPath)
	require.NoError(t, err)
	sections, symbols := stripAddrs(r)
	require.Contains(t, sections, ".bss bss 64")
	require.Contains(t, symbols, "buf .bss 64")
}

// A recorded size leaves out the padding after a function and keeps the labels
// inside it, but cannot reach past the section.
func TestAnalyzeSizesRecorded(t *testing.T) {
	gas := buildGAS(t, ".global _start\n.text\n_start: nop\ninner: ret\n.type _start, @function\n.size _start, .-_start\n.balign 16\n"+
		"plain: ret\n.balign 16\nhuge: ret\n.type huge, @function\n.size huge, 0x7fffffffffffffff\n").BinaryPath
	want := map[string][]string{gas: {"plain .text 16", "inner .text 15", "_start .text 2", "huge .text 1"}}

	if nasm := (toolchain.NASMBackend{}); nasm.Available() {
		br, err := nasm.Build(t.Context(), toolchain.BuildRequest{Source: "section .text\nglobal _start:function (_start.end-_start)\n" +
			"_start: nop\n ret\n.end:\nalign 16\nplain: ret\n"})
		if br != nil {
			t.Cleanup(func() { _ = br.Cleanup() })
		}
		require.NoError(t, err, "build:\n%s", buildLog(br))
		want[br.BinaryPath] = []string{"_start .text 2", "plain .text 1"}
	}
	for path, want := range want {
		r, err := toolchain.AnalyzeSizes(path)
		require.NoError(t, err)
		_, symbols := stripAddrs(r)
		assert.Equal(t, want, symbols)
	}
}

func TestAnalyzeSizesNotELF(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "hello"})
	for _, p := range []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "nope")} {
		_, err := toolchain.AnalyzeSizes(p)
		assert.Error(t, err, "%s: want error", p)
	}
}

func TestFormatSizeReport(t *testing.T) {
	lines := strings.Split(toolchain.FormatSizeReport(nasmReport(t)), "\n")
	has := func(match func(f []string) bool) bool {
		return slices.ContainsFunc(lines, func(l string) bool { return match(strings.Fields(l)) })
	}
	for _, header := range []string{"section kind addr size", "symbol section size"} {
		assert.True(t, has(func(f []string) bool { return strings.Join(f, " ") == header }), "no header %q in %q", header, lines)
	}
	assert.True(t, has(func(f []string) bool { return len(f) == 3 && f[0] == "_start" && f[2] == "37" }), "no _start row in %q", lines)
	if assert.Equal(t, "total 55 bytes", lines[len(lines)-2], "tail = %q", lines) {
		assert.Empty(t, lines[len(lines)-1], "tail = %q", lines)
	}
}

func TestAnalyzeSizesSkipsLinkerSymbols(t *testing.T) {
	br := buildGAS(t, ".bss\nbuf: .space 64\n.data\nd: .byte 1\n.text\n.global _start\n_start: nop\n_end: nop\n")
	r, err := toolchain.AnalyzeSizes(br.BinaryPath)
	require.NoError(t, err)
	var names []string
	for _, s := range r.Symbols {
		names = append(names, s.Name)
	}
	slices.Sort(names)
	require.Equal(t, []string{"_end", "_start", "buf", "d"}, names, "symbols")
}
