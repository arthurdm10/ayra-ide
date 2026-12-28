package toolchain

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const disasmSrc = `.intel_syntax noprefix
.globl _start
.text
_start:
	call f
	lea rsi, [rip+msg]
	mov eax, 60
	syscall
f:
	ret
.data
msg: .ascii "hi"
`

// buildObject assembles src with as and returns the object path.
func buildObject(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	asm, obj := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o")
	require.NoError(t, os.WriteFile(asm, []byte(src), 0o644))
	out, err := exec.Command("as", "--64", asm, "-o", obj).CombinedOutput()
	require.NoError(t, err, "as: %v: %s", err, out)
	return obj
}

func buildExe(t *testing.T, src string, ldArgs ...string) string {
	t.Helper()
	obj := buildObject(t, src)
	exe := strings.TrimSuffix(obj, ".o")
	out, err := exec.Command("ld", append(ldArgs, obj, "-o", exe)...).CombinedOutput()
	require.NoError(t, err, "ld: %v: %s", err, out)
	return exe
}

// patchELF writes a copy of path with edit applied to its bytes.
func patchELF(t *testing.T, path string, edit func([]byte)) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	edit(b)
	out := path + ".patched"
	require.NoError(t, os.WriteFile(out, b, 0o644))
	return out
}

func disasm(t *testing.T, path string, opts DisasmOptions) *Disassembly {
	t.Helper()
	d, err := Disassemble(t.Context(), path, opts)
	require.NoError(t, err)
	return d
}

func byLabel(t *testing.T, d *Disassembly, label string) Insn {
	t.Helper()
	i := slices.IndexFunc(d.Insns, func(in Insn) bool { return in.Label == label })
	require.GreaterOrEqual(t, i, 0, "no instruction labelled %q in %+v", label, d.Insns)
	return d.Insns[i]
}

func firstCall(t *testing.T, d *Disassembly) Insn {
	t.Helper()
	i := slices.IndexFunc(d.Insns, func(in Insn) bool { return strings.HasPrefix(in.Text, "call") })
	require.GreaterOrEqual(t, i, 0, "no call in %+v", d.Insns)
	return d.Insns[i]
}

func TestDisassembleBuild(t *testing.T) {
	exe := buildExe(t, disasmSrc)
	for syntax, want := range map[string]string{"intel": "mov    eax,0x3c", "att": "$0x3c,%eax", "": "$0x3c,%eax"} {
		d := disasm(t, exe, DisasmOptions{Syntax: syntax})
		call := firstCall(t, d)
		f := byLabel(t, d, "f")
		assert.True(t, call.HasTarget, "%q: call target %#x, want f at %#x", syntax, call.Target, f.Addr)
		assert.Equal(t, f.Addr, call.Target, "%q: call target %#x, want f at %#x", syntax, call.Target, f.Addr)
		assert.True(t, slices.ContainsFunc(d.Insns, func(in Insn) bool { return strings.Contains(in.Text, want) }), "%q: no instruction contains %q", syntax, want)
		assert.False(t, d.Truncated, "%q: truncated=%v anchored=%v sections=%q path=%q", syntax, d.Truncated, d.Anchored, d.Sections, d.Path)
		assert.True(t, d.Anchored, "%q: truncated=%v anchored=%v sections=%q path=%q", syntax, d.Truncated, d.Anchored, d.Sections, d.Path)
		assert.Equal(t, []string{".text"}, d.Sections, "%q: truncated=%v anchored=%v sections=%q path=%q", syntax, d.Truncated, d.Anchored, d.Sections, d.Path)
		assert.Equal(t, exe, d.Path, "%q: truncated=%v anchored=%v sections=%q path=%q", syntax, d.Truncated, d.Anchored, d.Sections, d.Path)
	}
}

func TestDisassembleStripped(t *testing.T) {
	d := disasm(t, buildExe(t, disasmSrc, "-s"), DisasmOptions{})
	call := firstCall(t, d)
	assert.True(t, call.HasTarget, "call has no target: %+v", call)
	for _, in := range d.Insns {
		assert.Empty(t, in.Label, "label %q in a stripped file", in.Label)
	}
}

func TestDisassembleNoSectionHeaders(t *testing.T) {
	exe := buildExe(t, disasmSrc)
	bare := patchELF(t, exe, func(b []byte) {
		clear(b[0x28:0x30]) // e_shoff
		clear(b[0x3c:0x40]) // e_shnum, e_shstrndx
	})
	want, got := disasm(t, exe, DisasmOptions{}), disasm(t, bare, DisasmOptions{})
	require.Equal(t, []string{"segment 0"}, got.Sections)
	same := func(a, b Insn) bool { return a.Addr == b.Addr && a.Opcodes == b.Opcodes }
	require.True(t, slices.EqualFunc(got.Insns, want.Insns, same), "insns differ:\n got %+v\nwant %+v", got.Insns, want.Insns)

	start := want.Insns[1].Addr
	d := disasm(t, bare, DisasmOptions{Section: "segment 0", HasStart: true, Start: start})
	require.NotEmpty(t, d.Insns)
	require.Equal(t, start, d.Insns[0].Addr)
}

func TestDisassembleObject(t *testing.T) {
	obj := buildObject(t, ".text\nstart:\n\tcall puts\n\tret\n.section .text2,\"ax\"\nother:\n\tret\n")
	d := disasm(t, obj, DisasmOptions{})
	call := firstCall(t, d)
	assert.False(t, call.HasTarget, "call = %+v, want no target and symbol puts", call)
	assert.Equal(t, "puts", call.Symbol, "call = %+v, want no target and symbol puts", call)
	require.Equal(t, []string{".text", ".text2"}, d.Sections)
	for label, section := range map[string]int32{"start": 0, "other": 1} {
		in := byLabel(t, d, label)
		assert.Equal(t, section, in.Section, "%s", label)
		assert.Zero(t, in.Addr, "%s", label)
	}
	one := disasm(t, obj, DisasmOptions{Section: ".text2"})
	assert.Equal(t, []string{".text2"}, one.Sections, "section .text2")
	assert.Len(t, one.Insns, 1, "section .text2")
}

// as names a local label by its section and an addend.
func TestDisassembleObjectOffsets(t *testing.T) {
	d := disasm(t, buildObject(t, ".data\n.zero 8\nbuf: .quad 1\n.bss\n.zero 4\nz: .zero 8\n.text\n"+
		"mov buf(%rip),%rax\nmovl $buf,z(%rip)\ncall g\nmov $buf,%rcx\nmov ext@GOTPCREL(%rip),%rax\n.section .text2,\"ax\"\nnop\ng: ret\n"), DisasmOptions{})
	var got [][2]string
	for _, in := range d.Insns[:5] {
		got = append(got, [2]string{in.Symbol, in.Symbol2})
	}
	assert.Equal(t, [][2]string{{".data+0x8"}, {".bss+0x4", ".data+0x8"}, {".text2+0x1"}, {".data+0x8"}, {"ext"}}, got)
}

func TestDisassembleStart(t *testing.T) {
	exe := buildExe(t, disasmSrc)
	all := disasm(t, exe, DisasmOptions{})
	f := byLabel(t, all, "f")
	d := disasm(t, exe, DisasmOptions{HasStart: true, Start: f.Addr})
	require.NotEmpty(t, d.Insns, "start at f")
	require.Equal(t, f.Addr, d.Insns[0].Addr, "start at f")
	require.Equal(t, "f", d.Insns[0].Label, "start at f")
	inside := all.Insns[1].Addr
	d = disasm(t, exe, DisasmOptions{HasStart: true, Start: inside})
	require.NotEmpty(t, d.Insns, "start inside _start")
	require.Equal(t, inside, d.Insns[0].Addr, "start inside _start")
	require.Empty(t, d.Insns[0].Label, "start inside _start")
}

func TestDisassembleAnchored(t *testing.T) {
	exe := buildExe(t, disasmSrc)
	all := disasm(t, exe, DisasmOptions{})
	mid := all.Insns[0].Addr + 1 // inside the call
	tests := []struct {
		name string
		opts DisasmOptions
		want bool
	}{
		{"whole file", DisasmOptions{}, true},
		{"section start and entry", DisasmOptions{HasStart: true, Start: all.Insns[0].Addr}, true},
		{"symbol", DisasmOptions{HasStart: true, Start: byLabel(t, all, "f").Addr}, true},
		{"mid-instruction", DisasmOptions{HasStart: true, Start: mid}, false},
		{"vouched", DisasmOptions{HasStart: true, Start: mid, StartAnchored: true}, true},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, disasm(t, exe, tt.opts).Anchored, "%s: Anchored", tt.name)
	}
}

func TestDisassembleMaxOutput(t *testing.T) {
	d := disasm(t, buildExe(t, disasmSrc), DisasmOptions{MaxOutput: 200})
	require.True(t, d.Truncated, "not truncated: %+v", d.Insns)
}

func TestDisassembleRejects(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	text := write("text", "hello\n")
	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o644))
	for _, path := range []string{text, write("short", "\x7fELF\x02\x01"), dir, fifo, filepath.Join(dir, "absent")} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		_, err := Disassemble(ctx, path, DisasmOptions{})
		if assert.Error(t, err, "%s", path) {
			assert.NoError(t, ctx.Err(), "%s", path)
		}
		assert.False(t, path == text && !errors.Is(err, ErrNotELF), "text file: %v, want ErrNotELF", err)
		cancel()
	}
	assert.False(t, IsELF(text), "IsELF misclassified the text file")
	assert.False(t, IsELF(dir), "IsELF misclassified the directory")
	assert.False(t, IsELF(fifo), "IsELF misclassified the FIFO")
	assert.True(t, IsELF(buildExe(t, disasmSrc)), "IsELF misclassified the executable")

	arm := patchELF(t, buildExe(t, disasmSrc), func(b []byte) {
		binary.LittleEndian.PutUint16(b[0x12:], 0xb7) // e_machine
	})
	// A multi-architecture objdump decodes it; others must say what it is.
	_, err := Disassemble(t.Context(), arm, DisasmOptions{})
	assert.False(t, err != nil && !strings.Contains(err.Error(), "EM_AARCH64"), "aarch64: %v", err)
}

func TestDisassembleCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Disassemble(ctx, buildExe(t, disasmSrc), DisasmOptions{})
	require.ErrorIs(t, err, context.Canceled, "err = %v, want context.Canceled", err)
}

func TestDisassembleIgnoresLocale(t *testing.T) {
	exe := buildExe(t, disasmSrc)
	t.Setenv("LC_ALL", "pt_BR.UTF-8")
	require.NotEmpty(t, disasm(t, exe, DisasmOptions{}).Insns, "no instructions")
}

// A stripped shared library keeps only .dynsym, whose names objdump prints with
// their version.
func TestDisassembleVersionedSymbols(t *testing.T) {
	script := filepath.Join(t.TempDir(), "v.map")
	require.NoError(t, os.WriteFile(script, []byte("V1 { global: f; };\n"), 0o644))
	so := buildExe(t, ".globl f, g\n.type f, @function\n.type g, @function\n.text\nf:\n\tret\ng:\n\tret\n",
		"-shared", "-s", "--version-script="+script)
	d := disasm(t, so, DisasmOptions{})
	byLabel(t, d, "f@@V1")
	byLabel(t, d, "g@@Base")
}

// In an object file another section's symbol has the same address, and a
// constant's value is no address at all.
func TestDisassembleAnchoredBySection(t *testing.T) {
	requireAnchored := func(want bool, path string, opts DisasmOptions) {
		t.Helper()
		opts.HasStart = true
		assert.Equal(t, want, disasm(t, path, opts).Anchored, "%+v", opts)
	}
	obj := buildObject(t, ".text\n_start:\n\tcall g\nh:\n\tret\n.section .text2,\"ax\"\n\tnop\ng:\n\tret\n")
	requireAnchored(false, obj, DisasmOptions{Section: ".text", Start: 1}) // g's address, inside the call
	requireAnchored(true, obj, DisasmOptions{Section: ".text2", Start: 1})
	requireAnchored(true, obj, DisasmOptions{Section: ".text", Start: 5})
	requireAnchored(true, obj, DisasmOptions{Section: ".text", Start: 0})

	exe := buildExe(t, ".globl _start, size\n.equ size, 0x401001\n_start:\n\tcall f\nf:\n\tret\n", "-Ttext=0x401000")
	requireAnchored(false, exe, DisasmOptions{Start: 0x401001})
	requireAnchored(true, exe, DisasmOptions{Start: 0x401005})
}
