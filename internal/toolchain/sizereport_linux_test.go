package toolchain_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"asm-ide/internal/toolchain"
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
	if err != nil {
		t.Fatalf("build: %v\n%s", err, buildLog(br))
	}
	r, err := toolchain.AnalyzeSizes(br.BinaryPath)
	if err != nil {
		t.Fatal(err)
	}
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
	if want := []string{".text code 48", ".data data 7"}; !slices.Equal(sections, want) {
		t.Errorf("sections = %q", sections)
	}
	want := []string{"_start .text 37", "helper .text 11", "buf .data 4", "msg .data 3"}
	if !slices.Equal(symbols, want) {
		t.Errorf("symbols = %q", symbols)
	}
	if r.Total != 55 || r.Schema != 1 {
		t.Errorf("total %d schema %d", r.Total, r.Schema)
	}
}

func TestAnalyzeSizesGASWithBSS(t *testing.T) {
	br := buildGAS(t, ".global _start\n.bss\nbuf: .space 64\n.text\n_start: ret\n")
	r, err := toolchain.AnalyzeSizes(br.BinaryPath)
	if err != nil {
		t.Fatal(err)
	}
	sections, symbols := stripAddrs(r)
	if !slices.Contains(sections, ".bss bss 64") || !slices.Contains(symbols, "buf .bss 64") {
		t.Fatalf("sections %q symbols %q", sections, symbols)
	}
}

func TestAnalyzeSizesNotELF(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "hello"})
	for _, p := range []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "nope")} {
		if _, err := toolchain.AnalyzeSizes(p); err == nil {
			t.Errorf("%s: want error", p)
		}
	}
}

func TestFormatSizeReport(t *testing.T) {
	lines := strings.Split(toolchain.FormatSizeReport(nasmReport(t)), "\n")
	has := func(match func(f []string) bool) bool {
		return slices.ContainsFunc(lines, func(l string) bool { return match(strings.Fields(l)) })
	}
	for _, header := range []string{"section kind addr size", "symbol section size"} {
		if !has(func(f []string) bool { return strings.Join(f, " ") == header }) {
			t.Errorf("no header %q in %q", header, lines)
		}
	}
	if !has(func(f []string) bool { return len(f) == 3 && f[0] == "_start" && f[2] == "37" }) {
		t.Errorf("no _start row in %q", lines)
	}
	if lines[len(lines)-2] != "total 55 bytes" || lines[len(lines)-1] != "" {
		t.Errorf("tail = %q", lines)
	}
}

func TestAnalyzeSizesSkipsLinkerSymbols(t *testing.T) {
	br := buildGAS(t, ".bss\nbuf: .space 64\n.data\nd: .byte 1\n.text\n.global _start\n_start: nop\n_end: nop\n")
	r, err := toolchain.AnalyzeSizes(br.BinaryPath)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range r.Symbols {
		names = append(names, s.Name)
	}
	if slices.Sort(names); !slices.Equal(names, []string{"_end", "_start", "buf", "d"}) {
		t.Fatalf("symbols = %q", names)
	}
}
