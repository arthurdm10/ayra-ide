package toolchain

import (
	"bytes"
	"compress/zlib"
	"context"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const elfSrc = `.intel_syntax noprefix
.globl _start
.text
	nop
_start:
	nop
f:
	nop
	ret
.data
msg: .ascii "hi"
`

func readELF(t *testing.T, path string) *ELFInfo {
	t.Helper()
	e, err := ReadELFInfo(path)
	require.NoError(t, err)
	return e
}

func lookup(t *testing.T, e *ELFInfo, name string) ELFSymbol {
	t.Helper()
	s, ok := e.Lookup(name)
	require.True(t, ok, "no symbol %q in %+v", name, e.Symbols)
	return s
}

func TestReadELFInfo(t *testing.T) {
	tests := []struct {
		name, typ              string
		ld                     []string // nil = the object itself
		pie, dynamic, stripped bool
	}{
		{name: "static", typ: "EXEC", ld: []string{}},
		{name: "static pie", typ: "DYN", ld: []string{"-pie", "--no-dynamic-linker"}, pie: true},
		{name: "dynamic pie", typ: "DYN", ld: []string{"-pie", "--dynamic-linker=/lib64/ld-linux-x86-64.so.2"}, pie: true, dynamic: true},
		{name: "shared", typ: "DYN", ld: []string{"-shared"}},
		{name: "stripped", typ: "EXEC", ld: []string{"-s"}, stripped: true},
		{name: "object", typ: "REL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var path string
			if tt.ld == nil {
				path = buildObject(t, elfSrc)
			} else {
				path = buildExe(t, elfSrc, tt.ld...)
			}
			e := readELF(t, path)
			assert.Equal(t, tt.typ, e.Type)
			assert.Equal(t, "EM_X86_64", e.Machine)
			assert.Equal(t, 64, e.Class)
			assert.Equal(t, tt.pie, e.PIE)
			assert.Equal(t, tt.dynamic, e.Dynamic)
			assert.Equal(t, tt.stripped, e.Stripped)
			text := slices.IndexFunc(e.Sections, func(s ELFSection) bool { return s.Name == ".text" })
			if assert.GreaterOrEqual(t, text, 0, "sections = %+v", e.Sections) {
				assert.True(t, e.Sections[text].Exec, "sections = %+v", e.Sections)
				assert.True(t, e.Sections[text].Alloc, "sections = %+v", e.Sections)
				assert.False(t, e.Sections[text].Write, "sections = %+v", e.Sections)
			}
			if tt.stripped {
				assert.Empty(t, e.Symbols)
				return
			}
			start := lookup(t, e, "_start")
			assert.Equal(t, ".text", start.Section, "_start = %+v", start)
			if tt.name == "static" {
				assert.Equal(t, start.Addr, e.Entry, "entry")
			}
			seen := map[ELFSymbol]bool{}
			for _, s := range e.Symbols {
				assert.False(t, seen[s], "duplicate or unnamed symbol %+v", s)
				assert.NotEmpty(t, s.Name, "duplicate or unnamed symbol %+v", s)
				seen[s] = true
			}
			assert.True(t, slices.IsSortedFunc(e.Symbols, compareSymbols), "unsorted: %+v", e.Symbols)
		})
	}
}

func TestReadELFInfoCorrupt(t *testing.T) {
	exe := buildExe(t, elfSrc)
	many := patchELF(t, exe, func(b []byte) { binary.LittleEndian.PutUint16(b[0x3c:], 0xffff) })
	b, err := os.ReadFile(exe)
	require.NoError(t, err)
	cut := filepath.Join(t.TempDir(), "cut")
	require.NoError(t, os.WriteFile(cut, b[:100], 0o644))
	for _, path := range []string{many, cut} {
		e, err := ReadELFInfo(path)
		assert.Error(t, err, "%s: no error, got %+v", path, e)
	}
	text := filepath.Join(t.TempDir(), "text")
	require.NoError(t, os.WriteFile(text, []byte("hello\n"), 0o644))
	_, err = ReadELFInfo(text)
	assert.ErrorIs(t, err, ErrNotELF, "text file: %v, want ErrNotELF", err)
}

func TestELFSymbolBinding(t *testing.T) {
	gas := buildExe(t, ".globl _start, g\n.weak w\n.text\n_start:\n\tnop\ng:\n\tnop\nw:\n\tnop\nf:\nagain:\n\tnop\nf.loop:\n\tret\n")

	dir := t.TempDir()
	src, obj, nasm := filepath.Join(dir, "p.asm"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
	code := "global _start, g\nglobal w:function weak\nsection .text\n_start: nop\ng: nop\nw: nop\nf: nop\nagain: nop\n.loop: ret\n"
	require.NoError(t, os.WriteFile(src, []byte(code), 0o644))
	for _, args := range [][]string{{"nasm", "-f", "elf64", src, "-o", obj}, {"ld", obj, "-o", nasm}} {
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		require.NoError(t, err, "%s: %s", args[0], out)
	}

	for path, loop := range map[string]string{gas: "f.loop", nasm: "again.loop"} {
		e := readELF(t, path)
		for name, global := range map[string]bool{"_start": true, "g": true, "w": true, "f": false, "again": false, loop: false} {
			assert.Equal(t, global, lookup(t, e, name).Global, "%s: %s Global", path, name)
		}
	}
}

// The loader needs no section headers, and neither does telling a static PIE.
func TestELFInfoStaticPIEWithoutSections(t *testing.T) {
	exe := buildExe(t, elfSrc, "-pie", "--no-dynamic-linker")
	e := readELF(t, patchELF(t, exe, dropSectionHeaders))
	assert.True(t, e.PIE, "pie=%v dynamic=%v sections=%d", e.PIE, e.Dynamic, len(e.Sections))
	assert.False(t, e.Dynamic, "pie=%v dynamic=%v sections=%d", e.PIE, e.Dynamic, len(e.Sections))
	assert.Empty(t, e.Sections, "pie=%v dynamic=%v sections=%d", e.PIE, e.Dynamic, len(e.Sections))
}

func TestELFInfoFuncRanges(t *testing.T) {
	const src = ".globl _start\n.text\n_start:\n\t.cfi_startproc\n\tnop\n\tret\n\t.cfi_endproc\ng:\n\t.cfi_startproc\n\tnop\n\tnop\n\tret\n\t.cfi_endproc\n"
	exe := buildExe(t, src, "-s")
	e := readELF(t, exe)
	at := e.Entry
	want := []ELFRange{{at, at + 2}, {at + 2, at + 5}}
	require.True(t, slices.Equal(e.Funcs, want), "funcs = %+v, want %+v", e.Funcs, want)
	r, ok := e.FuncRange(at+3, 0)
	if assert.True(t, ok, "FuncRange = %+v, %v", r, ok) {
		assert.Equal(t, want[1], r, "FuncRange = %+v, %v", r, ok)
	}
	r, ok = e.FuncRange(at+5, 0)
	assert.False(t, ok, "past the end: %+v", r)

	f, err := elf.Open(exe)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	eh := f.Section(".eh_frame")
	data, err := eh.Data()
	require.NoError(t, err)
	enc := bytes.IndexByte(data, 0x1b)
	require.GreaterOrEqual(t, enc, 0, "no encoding byte in % x", data)
	for name, path := range map[string]string{
		"no .eh_frame": buildExe(t, elfSrc, "-s"),
		"long record":  patchELF(t, exe, func(b []byte) { binary.LittleEndian.PutUint32(b[eh.Offset:], 0x10000) }),
		"indirect":     patchELF(t, exe, func(b []byte) { b[eh.Offset+uint64(enc)] = 0x9b }),
		"relative to":  patchELF(t, exe, func(b []byte) { b[eh.Offset+uint64(enc)] = 0x3b }),
		"LEB128":       patchELF(t, exe, func(b []byte) { b[eh.Offset+uint64(enc)] = 0x11 }),
		"64-bit":       patchELF(t, exe, func(b []byte) { binary.LittleEndian.PutUint32(b[eh.Offset:], 0xffffffff) }),
		"object":       buildObject(t, src),
	} {
		assert.Nil(t, readELF(t, path).Funcs, "%s: funcs", name)
	}

	// Without .eh_frame, a sized function symbol still bounds its function.
	sized := readELF(t, buildExe(t, ".globl _start\n.text\n_start:\n\tnop\n\tret\n.type _start, @function\n.size _start, .-_start\n"))
	start := lookup(t, sized, "_start")
	r, ok = sized.FuncRange(start.Addr+1, 0)
	assert.True(t, ok, "sized symbol: %+v, %v", r, ok)
	assert.Equal(t, ELFRange{start.Addr, start.Addr + 2}, r, "sized symbol: %+v, %v", r, ok)
}

// Each section of an object file starts at address 0, so only the section tells
// two functions apart.
func TestELFInfoFuncRangeObject(t *testing.T) {
	const fn = ".type %[1]s, @function\n%[1]s:\n\t.skip %[2]d, 0x90\n.size %[1]s, .-%[1]s\n"
	e := readELF(t, buildObject(t, ".text\n"+fmt.Sprintf(fn, "f", 2)+".section .text2,\"ax\"\n"+fmt.Sprintf(fn, "g", 5)))
	for section, want := range map[string]ELFRange{".text": {0, 2}, ".text2": {0, 5}} {
		r, ok := e.FuncRange(1, lookup(t, e, map[string]string{".text": "f", ".text2": "g"}[section]).Index)
		assert.True(t, ok, section)
		assert.Equal(t, want, r, section)
	}
	r, ok := e.FuncRange(3, lookup(t, e, "f").Index)
	assert.False(t, ok, "past the end of f: %+v", r)
}

// ehFrameSrc is a program whose .eh_frame has one FDE, for the two bytes of
// _start, with the pointer encoding enc written with directive.
func ehFrameSrc(augmentation, start, directive string) string {
	return ".globl _start\n.text\n_start:\n\tnop\n\tret\n.section .eh_frame,\"a\"\n" +
		"cie:\n.long 2f-1f\n1:\n.long 0\n.byte 1\n" + augmentation + "\n.balign 4, 0\n2:\n" +
		".long 4f-3f\n3:\n.long 3b-cie\n" + directive + " " + start + "\n" + directive + " 2\n.byte 0\n.balign 4, 0\n4:\n.long 0\n"
}

func TestELFInfoFuncRangesEncodings(t *testing.T) {
	zR := func(enc string) string { return ".asciz \"zR\"\n.byte 1, 0x78, 16, 1, " + enc }
	const plain = ".asciz \"\"\n.byte 1, 0x78, 16"
	for name, tt := range map[string]struct{ mode, augmentation, start, directive string }{
		"absptr":        {"64", zR("0x00"), "_start", ".quad"},
		"udata4":        {"64", zR("0x03"), "_start", ".long"},
		"udata8":        {"64", zR("0x04"), "_start", ".quad"},
		"sdata4":        {"64", zR("0x0b"), "_start", ".long"},
		"sdata8":        {"64", zR("0x0c"), "_start", ".quad"},
		"pcrel sdata8":  {"64", zR("0x1c"), "_start-.", ".quad"},
		"pcrel absptr":  {"64", zR("0x10"), "_start-.", ".quad"},
		"none":          {"64", plain, "_start", ".quad"},
		"i386 absptr":   {"32", zR("0x00"), "_start", ".long"},
		"i386 none":     {"32", plain, "_start", ".long"},
		"i386 pcrel":    {"32", zR("0x1b"), "_start-.", ".long"},
		"i386 pcrel ab": {"32", zR("0x10"), "_start-.", ".long"},
	} {
		dir := t.TempDir()
		asm, obj, exe := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
		require.NoError(t, os.WriteFile(asm, []byte(ehFrameSrc(tt.augmentation, tt.start, tt.directive)), 0o600))
		emulation := map[string]string{"64": "elf_x86_64", "32": "elf_i386"}[tt.mode]
		for _, args := range [][]string{{"as", "--" + tt.mode, asm, "-o", obj}, {"ld", "-m", emulation, obj, "-o", exe}} {
			out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
			require.NoError(t, err, "%s: %s: %s", name, args[0], out)
		}
		e := readELF(t, exe)
		assert.Equal(t, []ELFRange{{e.Entry, e.Entry + 2}}, e.Funcs, name)

		// Cut or damaged anywhere, it gives the right function or none.
		f, err := elf.Open(exe)
		require.NoError(t, err)
		eh := f.Section(".eh_frame")
		data, err := eh.Data()
		require.NoError(t, err)
		for n := range data {
			short := *f
			cut := *eh
			cut.Size = uint64(n)
			short.Sections = []*elf.Section{&cut}
			if got := ehFrameFuncs(&short); got != nil {
				assert.Equal(t, e.Funcs, got, "%s: cut at %d", name, n)
			}
		}
		require.NoError(t, f.Close())
	}
}

// A C++ or static glibc CIE carries a personality pointer before the encoding.
func TestELFInfoFuncRangesPersonality(t *testing.T) {
	const src = ".globl _start\n.text\n_start:\n\t.cfi_startproc\n\t.cfi_personality 0x1b, p\n\t.cfi_lsda 0x1b, p\n\tret\n\t.cfi_endproc\np:\n\tret\n"
	e := readELF(t, buildExe(t, src))
	want := []ELFRange{{e.Entry, e.Entry + 1}}
	require.True(t, slices.Equal(e.Funcs, want), "funcs = %+v, want %+v", e.Funcs, want)
}

// importExe is an executable that calls ext through its GOT slot at slot.
func importExe(t *testing.T) (exe string, slot uint64) {
	t.Helper()
	lib := buildExe(t, ".globl ext\n.type ext,@function\n.text\next:\n\tret\n", "-shared")
	exe = buildExe(t, ".intel_syntax noprefix\n.globl _start\n.text\n_start:\n\tcall qword ptr [rip+ext@GOTPCREL]\n\tret\n",
		"-pie", "-s", "--dynamic-linker=/lib64/ld-linux-x86-64.so.2", lib)
	call := firstCall(t, disasm(t, exe, DisasmOptions{}))
	require.True(t, call.HasRef, "call has no slot: %+v", call)
	return exe, call.Ref
}

// setDynamic changes the value of a tag in the dynamic segment of an ELF64 file.
func setDynamic(t *testing.T, path string, tag elf.DynTag, value uint64) string {
	t.Helper()
	f, err := elf.Open(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	i := slices.IndexFunc(f.Progs, func(p *elf.Prog) bool { return p.Type == elf.PT_DYNAMIC })
	require.GreaterOrEqual(t, i, 0, "no dynamic segment")
	found := false
	out := patchELF(t, path, func(b []byte) {
		for d := b[f.Progs[i].Off:][:f.Progs[i].Filesz]; len(d) >= 16; d = d[16:] {
			if elf.DynTag(binary.LittleEndian.Uint64(d)) == tag {
				binary.LittleEndian.PutUint64(d[8:], value)
				found = true
			}
		}
	})
	require.True(t, found, "no %v", tag)
	return out
}

func dropSectionHeaders(b []byte) {
	clear(b[0x28:0x30]) // e_shoff
	clear(b[0x3c:0x40]) // e_shnum, e_shstrndx
}

func TestELFInfoImportAt(t *testing.T) {
	exe, slot := importExe(t)
	for name, path := range map[string]string{"sections": exe, "no sections": patchELF(t, exe, dropSectionHeaders)} {
		e := readELF(t, path)
		got, ok := e.ImportAt(slot)
		assert.True(t, ok, "%s: ImportAt(%#x) = %q", name, slot, got)
		assert.Equal(t, "ext", got, "%s: ImportAt(%#x)", name, slot)
		got, ok = e.ImportAt(slot + 1)
		assert.False(t, ok, "%s: ImportAt off slot = %q", name, got)
	}
}

// i386 relocations have no addend, and their PLT slots are in DT_JMPREL.
func TestELFInfoImportAtI386(t *testing.T) {
	build := func(src string, ld ...string) string {
		dir := t.TempDir()
		asm, obj, out := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
		require.NoError(t, os.WriteFile(asm, []byte(src), 0o600))
		for _, args := range [][]string{{"as", "--32", asm, "-o", obj}, append([]string{"ld", "-m", "elf_i386", obj, "-o", out}, ld...)} {
			msg, err := exec.Command(args[0], args[1:]...).CombinedOutput()
			require.NoError(t, err, "%s: %s", args[0], msg)
		}
		return out
	}
	lib := build(".globl got, plt\n.type got,@function\n.type plt,@function\ngot: ret\nplt: ret\n", "-shared")
	exe := build(".globl _start\n_start:\n\tcall *got@GOT(%ebx)\n\tcall plt@PLT\n", "-pie", "-z", "lazy", lib)
	for name, path := range map[string]string{"sections": exe, "no sections": patchELF(t, exe, func(b []byte) {
		clear(b[0x20:0x24]) // e_shoff
		clear(b[0x30:0x34]) // e_shnum, e_shstrndx
	})} {
		e := readELF(t, path)
		assert.Equal(t, 32, e.Class, name)
		assert.ElementsMatch(t, []string{"got", "plt"}, slices.Collect(maps.Values(e.imports)), name)
	}
}

func TestELFInfoImportAtMalformed(t *testing.T) {
	exe, slot := importExe(t)
	for _, tag := range []elf.DynTag{elf.DT_RELA, elf.DT_RELASZ, elf.DT_SYMTAB, elf.DT_STRTAB, elf.DT_STRSZ} { //nolint:misspell // ELF name
		for _, value := range []uint64{0, 1, 0x7fffffffffffffff, 0xffffffffffffffff} {
			e := readELF(t, setDynamic(t, exe, tag, value)) // must not panic
			// An oversized length is cut to what the segment holds.
			if value > 1 && (tag == elf.DT_RELASZ || tag == elf.DT_STRSZ) { //nolint:misspell // ELF name
				got, _ := e.ImportAt(slot)
				assert.Equal(t, "ext", got, "%v = %#x", tag, value)
			} else if value != 1 { // address 1 holds bytes, which may read as anything
				assert.Empty(t, e.imports, "%v = %#x", tag, value)
			}
		}
	}
}

// A sparse file can back a segment of any size, so the declared sizes alone do
// not bound what is read.
func TestELFInfoImportAtBounded(t *testing.T) {
	exe, _ := importExe(t)
	exe = setDynamic(t, exe, elf.DT_RELASZ, 1<<40) //nolint:misspell // ELF name
	exe = setDynamic(t, exe, elf.DT_STRSZ, 1<<40)
	big := patchELF(t, exe, func(b []byte) {
		dropSectionHeaders(b)
		// The first program header is grown to cover the file, sparse tail included.
		for h := b[binary.LittleEndian.Uint64(b[0x20:]):]; ; h = h[56:] {
			if elf.ProgType(binary.LittleEndian.Uint32(h)) == elf.PT_LOAD {
				binary.LittleEndian.PutUint64(h[0x20:], 1<<30)
				binary.LittleEndian.PutUint64(h[0x28:], 1<<30)
				break
			}
		}
	})
	require.NoError(t, os.Truncate(big, 1<<30))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	readELF(t, big)
	runtime.ReadMemStats(&after)
	// io.ReadAll grows its buffer, so each 16 MiB read allocates several times that.
	got := (after.TotalAlloc - before.TotalAlloc) >> 20
	assert.LessOrEqual(t, got, uint64(256), "allocated %d MiB", got)
}

// compressSection returns a copy of exe whose section name is marked compressed
// and really expands to size zero bytes.
func compressSection(t *testing.T, exe, name string, size int) string {
	t.Helper()
	f, err := elf.Open(exe)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	i := slices.IndexFunc(f.Sections, func(s *elf.Section) bool { return s.Name == name })
	require.GreaterOrEqual(t, i, 0, "no %s", name)
	var z bytes.Buffer
	require.NoError(t, binary.Write(&z, binary.LittleEndian, elf.Chdr64{Type: uint32(elf.COMPRESS_ZLIB), Size: uint64(size), Addralign: 1}))
	w := zlib.NewWriter(&z)
	_, err = w.Write(make([]byte, size))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	b, err := os.ReadFile(exe)
	require.NoError(t, err)
	header := b[binary.LittleEndian.Uint64(b[0x28:])+uint64(i)*64:]
	binary.LittleEndian.PutUint64(header[0x08:], uint64(f.Sections[i].Flags|elf.SHF_COMPRESSED))
	binary.LittleEndian.PutUint64(header[0x18:], uint64(len(b))) // sh_offset
	binary.LittleEndian.PutUint64(header[0x20:], uint64(z.Len()))
	out := exe + name
	require.NoError(t, os.WriteFile(out, append(b, z.Bytes()...), 0o644))
	return out
}

func TestELFInfoCompressedTables(t *testing.T) {
	exe := buildExe(t, elfSrc)
	lookup(t, readELF(t, exe), "f")
	const size = 24 << 22 // 96 MiB, a whole number of symbols
	for _, name := range []string{".symtab", ".strtab"} {
		path := compressSection(t, exe, name, size)
		for reader, read := range map[string]func(){
			"ReadELFInfo": func() {
				e := readELF(t, path)
				assert.Empty(t, e.Symbols, "%s: %d symbols", name, len(e.Symbols))
			},
			// objdump may reject the file; only our own reading is measured.
			"Disassemble": func() {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				_, err := Disassemble(ctx, path, DisasmOptions{})
				assert.NoError(t, ctx.Err(), "%s: %v", name, err)
			},
		} {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			read()
			runtime.ReadMemStats(&after)
			got := (after.TotalAlloc - before.TotalAlloc) >> 20
			assert.LessOrEqual(t, got, uint64(64), "%s %s: allocated %d MiB", reader, name, got)
		}
	}
}

func TestELFInfoCompressedSectionNames(t *testing.T) {
	exe := buildExe(t, elfSrc)
	path := compressSection(t, exe, ".shstrtab", 96<<20)
	_, infoErr := ReadELFInfo(path)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Disassemble(t.Context(), path, DisasmOptions{})
	_, _ = ReadELFInfo(path)
	runtime.ReadMemStats(&after)
	got := (after.TotalAlloc - before.TotalAlloc) >> 20
	assert.LessOrEqual(t, got, uint64(8), "allocated %d MiB", got)
	for _, err := range []error{infoErr, err} {
		if assert.Error(t, err) {
			assert.Contains(t, err.Error(), "malformed ELF: compressed section name table")
		}
	}
	// It is still an ELF file, so that opening it reports why it cannot be read.
	assert.True(t, IsELF(path), "IsELF = false")
}

func TestHardening(t *testing.T) {
	const ldso = "--dynamic-linker=/lib64/ld-linux-x86-64.so.2"
	tests := []struct {
		name string
		ld   []string
		want Hardening
	}{
		{"execstack", []string{"-z", "execstack"}, Hardening{RELRO: "none"}},
		{"noexecstack", []string{"-z", "noexecstack"}, Hardening{NX: true, RELRO: "none"}},
		{"full", []string{"-pie", ldso, "-z", "noexecstack", "-z", "relro", "-z", "now"}, Hardening{NX: true, RELRO: "full"}},
		{"partial", []string{"-pie", ldso, "-z", "noexecstack", "-z", "relro", "-z", "lazy"}, Hardening{NX: true, RELRO: "partial"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, readELF(t, buildExe(t, elfSrc, tt.ld...)).Hardening, "hardening")
		})
	}
	canary := elfSrc + ".text\n.globl __stack_chk_fail\n__stack_chk_fail: ret\n"
	assert.True(t, readELF(t, buildExe(t, canary)).Hardening.Canary, "defined __stack_chk_fail: no canary")
	assert.True(t, readELF(t, buildObject(t, elfSrc+".text\n\tcall __stack_chk_fail\n")).Hardening.Canary, "undefined __stack_chk_fail in an object: no canary")
}

func TestDynamicMetadata(t *testing.T) {
	const ldso = "/lib64/ld-linux-x86-64.so.2"
	lib := buildExe(t, ".globl puts\n.type puts,@function\nputs: ret\n", "-shared", "-soname", "libfake.so.1")
	exe := buildExe(t, ".globl _start\n_start: call puts@PLT\n",
		"-pie", "--build-id=0x0123abcd", "--dynamic-linker="+ldso, lib)
	e := readELF(t, exe)
	assert.Equal(t, ldso, e.Interp)
	assert.Equal(t, "0123abcd", e.BuildID)
	assert.Equal(t, []string{"libfake.so.1"}, e.Needed)
	assert.Equal(t, []string{"puts"}, e.Imports)
}

// Every field of the two segments is hostile: a wrong one costs the metadata,
// never a panic or an endless loop.
func TestDynamicMetadataMalformed(t *testing.T) {
	lib := buildExe(t, ".globl puts\n.type puts,@function\nputs: ret\n", "-shared", "-soname", "libfake.so.1")
	exe := buildExe(t, ".globl _start\n_start: call puts@PLT\n",
		"-pie", "--build-id=0x0123abcd", "--dynamic-linker=/lib64/ld-linux-x86-64.so.2", lib)
	f, err := elf.Open(exe)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	note := f.Section(".note.gnu.build-id")
	require.NotNil(t, note)
	noteField := func(at int, value uint32) string {
		return patchELF(t, exe, func(b []byte) { binary.LittleEndian.PutUint32(b[note.Offset+uint64(at):], value) })
	}
	for name, path := range map[string]string{
		"name size":     noteField(0, 0xffffffff),
		"no name":       noteField(0, 0),
		"data size":     noteField(4, 0xffffffff),
		"data past end": noteField(4, 5),
		"type":          noteField(8, 4),
		"name":          noteField(12, 0),
	} {
		assert.Empty(t, readELF(t, path).BuildID, name)
	}
	for _, tag := range []elf.DynTag{elf.DT_NEEDED, elf.DT_STRTAB, elf.DT_STRSZ} {
		for _, value := range []uint64{0, 1 << 20, 0x7fffffffffffffff, 0xffffffffffffffff} {
			e := readELF(t, setDynamic(t, exe, tag, value))
			want := []string(nil)
			if tag == elf.DT_STRSZ && value > 0 {
				want = []string{"libfake.so.1"} // cut to what the segment holds
			}
			if tag == elf.DT_NEEDED && value == 0 {
				want = []string{""}
			}
			assert.Equal(t, want, e.Needed, "%v = %#x", tag, value)
		}
	}
	// Segments cut to every length, and longer than the file.
	for i, p := range f.Progs {
		if p.Type != elf.PT_NOTE && p.Type != elf.PT_DYNAMIC {
			continue
		}
		for size := range p.Filesz + 2 {
			if size > p.Filesz {
				size = 1 << 40
			}
			e := readELF(t, patchELF(t, exe, func(b []byte) {
				binary.LittleEndian.PutUint64(b[binary.LittleEndian.Uint64(b[0x20:])+uint64(i)*56+0x20:], size)
			}))
			assert.Contains(t, []string{"", "0123abcd"}, e.BuildID, "%v of %d bytes", p.Type, size)
		}
	}
}

func TestStrings(t *testing.T) {
	texts := func(e *ELFInfo, section string) []string {
		var out []string
		for _, s := range e.Strings {
			if s.Section == section {
				out = append(out, s.Text)
			}
		}
		return out
	}

	e := readELF(t, buildExe(t, `.globl _start
.text
_start: .ascii "incode\0"
.section .rodata
a: .ascii "abc\0abcd\0"
b: .ascii "tab\there\1"
   .fill 300, 1, 'x'
   .byte 0
   .ascii "tail"
.bss
	.skip 64
`))
	want := []string{"abcd", "tab·here", strings.Repeat("x", 256), "tail"}
	got := texts(e, ".rodata")
	assert.True(t, slices.Equal(got, want), "strings = %q", got)
	assert.Zero(t, len(texts(e, ".text"))+len(texts(e, ".bss")), "strings from .text/.bss")
	assert.False(t, e.StringsTruncated, "truncated")
	s := e.Strings[0]
	if assert.NotZero(t, s.Addr, "no address: %+v", s) {
		text, ok := e.StringAt(s.Addr)
		assert.True(t, ok, "StringAt = %q", text)
		assert.Equal(t, s.Text, text, "StringAt")
	}

	many := readELF(t, buildExe(t, ".globl _start\n_start: ret\n.section .rodata\n.rept 10001\n.asciz \"abcd\"\n.endr\n"))
	assert.Len(t, many.Strings, 10_000, "count cap: %d strings, truncated=%v", len(many.Strings), many.StringsTruncated)
	assert.True(t, many.StringsTruncated, "count cap: %d strings, truncated=%v", len(many.Strings), many.StringsTruncated)
	big := readELF(t, buildExe(t, ".globl _start\n_start: ret\n.section .rodata\n.fill 16<<20, 1, 0\n.asciz \"beyond\"\n"))
	assert.Empty(t, big.Strings, "read cap: %v, truncated=%v", big.Strings, big.StringsTruncated)
	assert.True(t, big.StringsTruncated, "read cap: %v, truncated=%v", big.Strings, big.StringsTruncated)
}

func TestSameNameSections(t *testing.T) {
	t.Parallel()
	// An empty and a NOBITS section of the name are not listed by objdump.
	obj := buildObject(t, `.section .text.f,"ax",@progbits,unique,1
.type a,@function
a:
	ret
.size a, .-a
.section .text.f,"ax",@progbits,unique,2
.section .text.f,"ax",@progbits,unique,3
.type b,@function
b:
	nop
.size b, 1
.type b2,@function
b2:
	nop
	ret
.size b2, .-b2
.section .text.f,"axG",@progbits,g,comdat,unique,4
c:
	ret
`)
	e := readELF(t, obj)
	a, b2, c := lookup(t, e, "a"), lookup(t, e, "b2"), lookup(t, e, "c")
	assert.NotEqual(t, a.Index, b2.Index, "one name, two sections")
	for _, s := range []ELFSymbol{a, b2} {
		r, ok := e.FuncRange(s.Addr, s.Index)
		require.True(t, ok, s.Name)
		assert.Equal(t, ELFRange{s.Addr, s.Addr + s.Size}, r, s.Name)
	}
	_, ok := e.FuncRange(2, a.Index)
	assert.False(t, ok, "the other section's function")

	d := disasm(t, obj, DisasmOptions{})
	require.Len(t, d.Sections, 3)
	require.Len(t, d.Headers, 3)
	assert.Equal(t, a.Index, d.Headers[0])
	assert.Equal(t, b2.Index, d.Headers[1])
	assert.Equal(t, c.Index, d.Headers[2])
	// objdump skips a section that ends before the start address, and with -j
	// lists NOBITS ones too.
	d = disasm(t, obj, DisasmOptions{Section: ".text.f", Start: 1, HasStart: true})
	require.Len(t, d.Headers, 1)
	assert.Equal(t, b2.Index, d.Headers[0])
}

// Unsized labels in two sections of one name: only .eh_frame bounds them.
const unwindObject = `.section .text.f,"ax",@progbits,unique,1
a:
	.cfi_startproc
	nop
	ret
	.cfi_endproc
a2:
	.cfi_startproc
	nop
	nop
	ret
	.cfi_endproc
.section .text.f,"ax",@progbits,unique,2
.globl b
b:
	.cfi_startproc
	nop
	nop
	nop
	ret
	.cfi_endproc
`

func TestELFInfoObjectFuncRanges(t *testing.T) {
	t.Parallel()
	obj := buildObject(t, unwindObject)
	e := readELF(t, obj)
	a, b := lookup(t, e, "a"), lookup(t, e, "b")
	assert.Nil(t, e.Funcs, "addresses alone do not place an object file's functions")
	for _, want := range []struct {
		addr       uint64
		section    int
		start, end uint64
	}{{1, a.Index, 0, 2}, {2, a.Index, 2, 5}, {2, b.Index, 0, 4}} {
		r, ok := e.FuncRange(want.addr, want.section)
		assert.True(t, ok, "%+v", want)
		assert.Equal(t, ELFRange{want.start, want.end}, r, "%+v", want)
	}
	_, ok := e.FuncRange(5, a.Index)
	assert.False(t, ok, "past the last function")
	_, ok = e.FuncRange(0, 0)
	assert.False(t, ok, "no section")
}

// Anything unexpected in the relocations drops the whole table.
func TestELFInfoObjectFuncRangesDamaged(t *testing.T) {
	t.Parallel()
	obj := buildObject(t, unwindObject)
	f, err := elf.Open(obj)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	relocs, symtab := f.Section(".rela.eh_frame"), f.Section(".symtab")
	require.NotNil(t, relocs)
	require.NotNil(t, symtab)
	data, err := relocs.Data()
	require.NoError(t, err)
	require.Len(t, data, 3*24)
	sym := binary.LittleEndian.Uint32(data[12:]) // the first FDE's symbol
	entry := int(relocs.Offset)
	for name, edit := range map[string]func([]byte){
		"symbol index":  func(b []byte) { binary.LittleEndian.PutUint32(b[entry+12:], 1<<30) },
		"no symbol":     func(b []byte) { binary.LittleEndian.PutUint32(b[entry+12:], 0) },
		"type":          func(b []byte) { binary.LittleEndian.PutUint32(b[entry+8:], uint32(elf.R_X86_64_64)) },
		"addend":        func(b []byte) { binary.LittleEndian.PutUint64(b[entry+16:], 1<<40) },
		"below start":   func(b []byte) { binary.LittleEndian.PutUint64(b[entry+16:], ^uint64(0)) },
		"missing":       func(b []byte) { binary.LittleEndian.PutUint64(b[entry:], 0) },
		"twice":         func(b []byte) { copy(b[entry+24:entry+32], b[entry:entry+8]) },
		"section index": func(b []byte) { binary.LittleEndian.PutUint16(b[int(symtab.Offset)+int(sym)*24+6:], 0xfff0) },
	} {
		e := readELF(t, patchELF(t, obj, edit))
		a := lookup(t, readELF(t, obj), "a")
		_, ok := e.FuncRange(1, a.Index)
		assert.False(t, ok, name)
	}
}

// The graph is what uses these bounds: each function alone, though neither a2
// nor its neighbour has a sized symbol.
func TestControlFlowObjectUnwindBounds(t *testing.T) {
	t.Parallel()
	obj := buildObject(t, unwindObject)
	e, d := readELF(t, obj), disasm(t, obj, DisasmOptions{})
	for _, want := range []struct {
		symbol     string
		addr       uint64
		start, end uint64
	}{{"a", 3, 2, 5}, {"b", 2, 0, 4}} {
		sec := int32(slices.Index(d.Headers, lookup(t, e, want.symbol).Index))
		insn, ok := d.findIn(want.addr, sec)
		require.True(t, ok, want.symbol)
		g := controlFlow(t, d, e, insn)
		var addrs []uint64
		for _, b := range g.Blocks {
			for i := b.First; i <= b.Last; i++ {
				addrs = append(addrs, d.Insns[i].Addr)
				assert.Equal(t, sec, d.Insns[i].Section, want.symbol)
			}
		}
		require.NotEmpty(t, addrs, want.symbol)
		assert.Equal(t, want.start, slices.Min(addrs), want.symbol)
		assert.Equal(t, want.end-1, slices.Max(addrs), want.symbol)
	}
}
