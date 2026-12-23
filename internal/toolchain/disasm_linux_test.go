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
	if err := os.WriteFile(asm, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("as", "--64", asm, "-o", obj).CombinedOutput(); err != nil {
		t.Fatalf("as: %v: %s", err, out)
	}
	return obj
}

func buildExe(t *testing.T, src string, ldArgs ...string) string {
	t.Helper()
	obj := buildObject(t, src)
	exe := strings.TrimSuffix(obj, ".o")
	if out, err := exec.Command("ld", append(ldArgs, obj, "-o", exe)...).CombinedOutput(); err != nil {
		t.Fatalf("ld: %v: %s", err, out)
	}
	return exe
}

// patchELF writes a copy of path with edit applied to its bytes.
func patchELF(t *testing.T, path string, edit func([]byte)) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edit(b)
	out := path + ".patched"
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return out
}

func disasm(t *testing.T, path string, opts DisasmOptions) *Disassembly {
	t.Helper()
	d, err := Disassemble(t.Context(), path, opts)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func byLabel(t *testing.T, d *Disassembly, label string) Insn {
	t.Helper()
	i := slices.IndexFunc(d.Insns, func(in Insn) bool { return in.Label == label })
	if i < 0 {
		t.Fatalf("no instruction labelled %q in %+v", label, d.Insns)
	}
	return d.Insns[i]
}

func firstCall(t *testing.T, d *Disassembly) Insn {
	t.Helper()
	i := slices.IndexFunc(d.Insns, func(in Insn) bool { return strings.HasPrefix(in.Text, "call") })
	if i < 0 {
		t.Fatalf("no call in %+v", d.Insns)
	}
	return d.Insns[i]
}

func TestDisassembleBuild(t *testing.T) {
	exe := buildExe(t, disasmSrc)
	for syntax, want := range map[string]string{"intel": "mov    eax,0x3c", "att": "$0x3c,%eax", "": "$0x3c,%eax"} {
		d := disasm(t, exe, DisasmOptions{Syntax: syntax})
		call := firstCall(t, d)
		if f := byLabel(t, d, "f"); !call.HasTarget || call.Target != f.Addr {
			t.Errorf("%q: call target %#x, want f at %#x", syntax, call.Target, f.Addr)
		}
		if !slices.ContainsFunc(d.Insns, func(in Insn) bool { return strings.Contains(in.Text, want) }) {
			t.Errorf("%q: no instruction contains %q", syntax, want)
		}
		if d.Truncated || !d.Anchored || !slices.Equal(d.Sections, []string{".text"}) || d.Path != exe {
			t.Errorf("%q: truncated=%v anchored=%v sections=%q path=%q", syntax, d.Truncated, d.Anchored, d.Sections, d.Path)
		}
	}
}

func TestDisassembleStripped(t *testing.T) {
	d := disasm(t, buildExe(t, disasmSrc, "-s"), DisasmOptions{})
	if call := firstCall(t, d); !call.HasTarget {
		t.Errorf("call has no target: %+v", call)
	}
	for _, in := range d.Insns {
		if in.Label != "" {
			t.Errorf("label %q in a stripped file", in.Label)
		}
	}
}

func TestDisassembleNoSectionHeaders(t *testing.T) {
	exe := buildExe(t, disasmSrc)
	bare := patchELF(t, exe, func(b []byte) {
		clear(b[0x28:0x30]) // e_shoff
		clear(b[0x3c:0x40]) // e_shnum, e_shstrndx
	})
	want, got := disasm(t, exe, DisasmOptions{}), disasm(t, bare, DisasmOptions{})
	if !slices.Equal(got.Sections, []string{"segment 0"}) {
		t.Fatalf("sections = %q", got.Sections)
	}
	same := func(a, b Insn) bool { return a.Addr == b.Addr && a.Opcodes == b.Opcodes }
	if !slices.EqualFunc(got.Insns, want.Insns, same) {
		t.Fatalf("insns differ:\n got %+v\nwant %+v", got.Insns, want.Insns)
	}

	start := want.Insns[1].Addr
	d := disasm(t, bare, DisasmOptions{Section: "segment 0", HasStart: true, Start: start})
	if len(d.Insns) == 0 || d.Insns[0].Addr != start {
		t.Fatalf("start %#x: %+v", start, d.Insns)
	}
}

func TestDisassembleObject(t *testing.T) {
	obj := buildObject(t, ".text\nstart:\n\tcall puts\n\tret\n.section .text2,\"ax\"\nother:\n\tret\n")
	d := disasm(t, obj, DisasmOptions{})
	call := firstCall(t, d)
	if call.HasTarget || call.Symbol != "puts" {
		t.Errorf("call = %+v, want no target and symbol puts", call)
	}
	if !slices.Equal(d.Sections, []string{".text", ".text2"}) {
		t.Fatalf("sections = %q", d.Sections)
	}
	for label, section := range map[string]int32{"start": 0, "other": 1} {
		if in := byLabel(t, d, label); in.Section != section || in.Addr != 0 {
			t.Errorf("%s = %+v", label, in)
		}
	}
	one := disasm(t, obj, DisasmOptions{Section: ".text2"})
	if !slices.Equal(one.Sections, []string{".text2"}) || len(one.Insns) != 1 {
		t.Errorf("section .text2: %q %+v", one.Sections, one.Insns)
	}
}

func TestDisassembleStart(t *testing.T) {
	exe := buildExe(t, disasmSrc)
	all := disasm(t, exe, DisasmOptions{})
	f := byLabel(t, all, "f")
	d := disasm(t, exe, DisasmOptions{HasStart: true, Start: f.Addr})
	if len(d.Insns) == 0 || d.Insns[0].Addr != f.Addr || d.Insns[0].Label != "f" {
		t.Fatalf("start at f: %+v", d.Insns)
	}
	inside := all.Insns[1].Addr
	d = disasm(t, exe, DisasmOptions{HasStart: true, Start: inside})
	if len(d.Insns) == 0 || d.Insns[0].Addr != inside || d.Insns[0].Label != "" {
		t.Fatalf("start inside _start: %+v", d.Insns)
	}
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
		if got := disasm(t, exe, tt.opts).Anchored; got != tt.want {
			t.Errorf("%s: Anchored = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestDisassembleMaxOutput(t *testing.T) {
	d := disasm(t, buildExe(t, disasmSrc), DisasmOptions{MaxOutput: 200})
	if !d.Truncated {
		t.Fatalf("not truncated: %+v", d.Insns)
	}
}

func TestDisassembleRejects(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	text := write("text", "hello\n")
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{text, write("short", "\x7fELF\x02\x01"), dir, fifo, filepath.Join(dir, "absent")} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		_, err := Disassemble(ctx, path, DisasmOptions{})
		if err == nil || ctx.Err() != nil {
			t.Errorf("%s: err=%v ctx=%v", path, err, ctx.Err())
		}
		if path == text && !errors.Is(err, ErrNotELF) {
			t.Errorf("text file: %v, want ErrNotELF", err)
		}
		cancel()
	}
	if IsELF(text) || IsELF(dir) || IsELF(fifo) || !IsELF(buildExe(t, disasmSrc)) {
		t.Error("IsELF misclassified a file")
	}

	arm := patchELF(t, buildExe(t, disasmSrc), func(b []byte) {
		binary.LittleEndian.PutUint16(b[0x12:], 0xb7) // e_machine
	})
	// A multi-architecture objdump decodes it; others must say what it is.
	if _, err := Disassemble(t.Context(), arm, DisasmOptions{}); err != nil && !strings.Contains(err.Error(), "EM_AARCH64") {
		t.Errorf("aarch64: %v", err)
	}
}

func TestDisassembleCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Disassemble(ctx, buildExe(t, disasmSrc), DisasmOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestDisassembleIgnoresLocale(t *testing.T) {
	exe := buildExe(t, disasmSrc)
	t.Setenv("LC_ALL", "pt_BR.UTF-8")
	if d := disasm(t, exe, DisasmOptions{}); len(d.Insns) == 0 {
		t.Fatal("no instructions")
	}
}

// A stripped shared library keeps only .dynsym, whose names objdump prints with
// their version.
func TestDisassembleVersionedSymbols(t *testing.T) {
	script := filepath.Join(t.TempDir(), "v.map")
	if err := os.WriteFile(script, []byte("V1 { global: f; };\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	so := buildExe(t, ".globl f, g\n.type f, @function\n.type g, @function\n.text\nf:\n\tret\ng:\n\tret\n",
		"-shared", "-s", "--version-script="+script)
	d := disasm(t, so, DisasmOptions{})
	byLabel(t, d, "f@@V1")
	byLabel(t, d, "g@@Base")
}
