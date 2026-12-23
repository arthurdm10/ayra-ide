package toolchain

import (
	"bytes"
	"compress/zlib"
	"context"
	"debug/elf"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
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
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func lookup(t *testing.T, e *ELFInfo, name string) ELFSymbol {
	t.Helper()
	s, ok := e.Lookup(name)
	if !ok {
		t.Fatalf("no symbol %q in %+v", name, e.Symbols)
	}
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
			if e.Type != tt.typ || e.Machine != "EM_X86_64" || e.Class != 64 {
				t.Errorf("type=%q machine=%q class=%d", e.Type, e.Machine, e.Class)
			}
			if e.PIE != tt.pie || e.Dynamic != tt.dynamic || e.Stripped != tt.stripped {
				t.Errorf("pie=%v dynamic=%v stripped=%v", e.PIE, e.Dynamic, e.Stripped)
			}
			text := slices.IndexFunc(e.Sections, func(s ELFSection) bool { return s.Name == ".text" })
			if text < 0 || !e.Sections[text].Exec || !e.Sections[text].Alloc || e.Sections[text].Write {
				t.Errorf("sections = %+v", e.Sections)
			}
			if tt.stripped {
				if len(e.Symbols) != 0 {
					t.Errorf("symbols = %+v", e.Symbols)
				}
				return
			}
			start := lookup(t, e, "_start")
			if start.Section != ".text" {
				t.Errorf("_start = %+v", start)
			}
			if tt.name == "static" && e.Entry != start.Addr {
				t.Errorf("entry %#x, want %#x", e.Entry, start.Addr)
			}
			seen := map[ELFSymbol]bool{}
			for _, s := range e.Symbols {
				if seen[s] || s.Name == "" {
					t.Errorf("duplicate or unnamed symbol %+v", s)
				}
				seen[s] = true
			}
			if !slices.IsSortedFunc(e.Symbols, compareSymbols) {
				t.Errorf("unsorted: %+v", e.Symbols)
			}
		})
	}
}

func TestReadELFInfoCorrupt(t *testing.T) {
	exe := buildExe(t, elfSrc)
	many := patchELF(t, exe, func(b []byte) { binary.LittleEndian.PutUint16(b[0x3c:], 0xffff) })
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	cut := filepath.Join(t.TempDir(), "cut")
	if err := os.WriteFile(cut, b[:100], 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{many, cut} {
		if e, err := ReadELFInfo(path); err == nil {
			t.Errorf("%s: no error, got %+v", path, e)
		}
	}
	text := filepath.Join(t.TempDir(), "text")
	if err := os.WriteFile(text, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadELFInfo(text); !errors.Is(err, ErrNotELF) {
		t.Errorf("text file: %v, want ErrNotELF", err)
	}
}

func TestELFSymbolBinding(t *testing.T) {
	gas := buildExe(t, ".globl _start, g\n.weak w\n.text\n_start:\n\tnop\ng:\n\tnop\nw:\n\tnop\nf:\nagain:\n\tnop\nf.loop:\n\tret\n")

	dir := t.TempDir()
	src, obj, nasm := filepath.Join(dir, "p.asm"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
	code := "global _start, g\nglobal w:function weak\nsection .text\n_start: nop\ng: nop\nw: nop\nf: nop\nagain: nop\n.loop: ret\n"
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"nasm", "-f", "elf64", src, "-o", obj}, {"ld", obj, "-o", nasm}} {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", args[0], err, out)
		}
	}

	for path, loop := range map[string]string{gas: "f.loop", nasm: "again.loop"} {
		e := readELF(t, path)
		for name, global := range map[string]bool{"_start": true, "g": true, "w": true, "f": false, "again": false, loop: false} {
			if s := lookup(t, e, name); s.Global != global {
				t.Errorf("%s: %s Global = %v", path, name, s.Global)
			}
		}
	}
}

// The loader needs no section headers, and neither does telling a static PIE.
func TestELFInfoStaticPIEWithoutSections(t *testing.T) {
	exe := buildExe(t, elfSrc, "-pie", "--no-dynamic-linker")
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	clear(b[0x28:0x30]) // e_shoff
	clear(b[0x3c:0x40]) // e_shnum, e_shstrndx
	if err := os.WriteFile(exe+".bare", b, 0o600); err != nil {
		t.Fatal(err)
	}
	if e := readELF(t, exe+".bare"); !e.PIE || e.Dynamic || len(e.Sections) != 0 {
		t.Errorf("pie=%v dynamic=%v sections=%d", e.PIE, e.Dynamic, len(e.Sections))
	}
}

func TestELFInfoFuncRanges(t *testing.T) {
	const src = ".globl _start\n.text\n_start:\n\t.cfi_startproc\n\tnop\n\tret\n\t.cfi_endproc\ng:\n\t.cfi_startproc\n\tnop\n\tnop\n\tret\n\t.cfi_endproc\n"
	exe := buildExe(t, src, "-s")
	e := readELF(t, exe)
	at := e.Entry
	want := []ELFRange{{at, at + 2}, {at + 2, at + 5}}
	if !slices.Equal(e.Funcs, want) {
		t.Fatalf("funcs = %+v, want %+v", e.Funcs, want)
	}
	if r, ok := e.FuncRange(at + 3); !ok || r != want[1] {
		t.Errorf("FuncRange = %+v, %v", r, ok)
	}
	if r, ok := e.FuncRange(at + 5); ok {
		t.Errorf("past the end: %+v", r)
	}

	f, err := elf.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	eh := f.Section(".eh_frame")
	data, err := eh.Data()
	if err != nil {
		t.Fatal(err)
	}
	enc := bytes.IndexByte(data, 0x1b)
	if enc < 0 {
		t.Fatalf("no encoding byte in % x", data)
	}
	for name, path := range map[string]string{
		"no .eh_frame": buildExe(t, elfSrc, "-s"),
		"long record":  patchELF(t, exe, func(b []byte) { binary.LittleEndian.PutUint32(b[eh.Offset:], 0x10000) }),
		"encoding":     patchELF(t, exe, func(b []byte) { b[eh.Offset+uint64(enc)] = 0x03 }),
		"object":       buildObject(t, src),
	} {
		if e := readELF(t, path); e.Funcs != nil {
			t.Errorf("%s: funcs = %+v", name, e.Funcs)
		}
	}

	// Without .eh_frame, a sized function symbol still bounds its function.
	sized := readELF(t, buildExe(t, ".globl _start\n.text\n_start:\n\tnop\n\tret\n.type _start, @function\n.size _start, .-_start\n"))
	start := lookup(t, sized, "_start")
	if r, ok := sized.FuncRange(start.Addr + 1); !ok || r != (ELFRange{start.Addr, start.Addr + 2}) {
		t.Errorf("sized symbol: %+v, %v", r, ok)
	}
}

// A C++ or static glibc CIE carries a personality pointer before the encoding.
func TestELFInfoFuncRangesPersonality(t *testing.T) {
	const src = ".globl _start\n.text\n_start:\n\t.cfi_startproc\n\t.cfi_personality 0x1b, p\n\t.cfi_lsda 0x1b, p\n\tret\n\t.cfi_endproc\np:\n\tret\n"
	e := readELF(t, buildExe(t, src))
	if want := []ELFRange{{e.Entry, e.Entry + 1}}; !slices.Equal(e.Funcs, want) {
		t.Fatalf("funcs = %+v, want %+v", e.Funcs, want)
	}
}

func TestELFInfoImportAt(t *testing.T) {
	lib := buildExe(t, ".globl ext\n.type ext,@function\n.text\next:\n\tret\n", "-shared")
	exe := buildExe(t, ".intel_syntax noprefix\n.globl _start\n.text\n_start:\n\tcall qword ptr [rip+ext@GOTPCREL]\n\tret\n",
		"-pie", "-s", "--dynamic-linker=/lib64/ld-linux-x86-64.so.2", lib)
	call := firstCall(t, disasm(t, exe, DisasmOptions{}))
	if !call.HasRef {
		t.Fatalf("call has no slot: %+v", call)
	}
	e := readELF(t, exe)
	if name, ok := e.ImportAt(call.Ref); !ok || name != "ext" {
		t.Errorf("ImportAt(%#x) = %q, %v", call.Ref, name, ok)
	}
	if name, ok := e.ImportAt(call.Ref + 1); ok {
		t.Errorf("ImportAt off slot = %q", name)
	}
}

// A relocation section past the read budget is skipped, however valid: thousands
// of headers can point at the same bytes, and compressed ones expand.
func TestELFInfoImportAtBounded(t *testing.T) {
	lib := buildExe(t, ".globl ext\n.type ext,@function\n.text\next:\n\tret\n", "-shared")
	exe := buildExe(t, ".intel_syntax noprefix\n.globl _start\n.text\n_start:\n\tcall qword ptr [rip+ext@GOTPCREL]\n\tret\n",
		"-pie", "-s", "--dynamic-linker=/lib64/ld-linux-x86-64.so.2", lib)
	f, err := elf.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	i := slices.IndexFunc(f.Sections, func(s *elf.Section) bool { return s.Type == elf.SHT_RELA }) //nolint:misspell // ELF name
	if i < 0 {
		t.Fatal("no relocation section")
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	// Grow the section, and the file under it, so that it still reads cleanly.
	header := binary.LittleEndian.Uint64(b[0x28:]) + uint64(i)*64
	binary.LittleEndian.PutUint64(b[header+0x20:], relocMax+f.Sections[i].Size)
	big := exe + ".big"
	if err := os.WriteFile(big, append(b, make([]byte, relocMax+f.Sections[i].Size)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if e := readELF(t, big); len(e.imports) != 0 {
		t.Errorf("imports = %v", e.imports)
	}
}

// debug/elf takes the size of a .zdebug* section from its ZLIB header inside
// Data, after the budget check, so such a relocation section is not read at all.
func TestELFInfoImportAtZdebug(t *testing.T) {
	lib := buildExe(t, ".globl ext\n.type ext,@function\n.text\next:\n\tret\n", "-shared")
	exe := buildExe(t, ".intel_syntax noprefix\n.globl _start\n.text\n_start:\n\tcall qword ptr [rip+ext@GOTPCREL]\n\tret\n",
		"-pie", "-s", "--dynamic-linker=/lib64/ld-linux-x86-64.so.2", lib)
	f, err := elf.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	i := slices.IndexFunc(f.Sections, func(s *elf.Section) bool { return s.Name == ".rela.dyn" })
	if i < 0 {
		t.Fatal("no .rela.dyn")
	}
	data, err := f.Sections[i].Data()
	if err != nil {
		t.Fatal(err)
	}
	// The same relocations, compressed, so that reading them would still work.
	z := bytes.NewBuffer(binary.BigEndian.AppendUint64([]byte("ZLIB"), uint64(len(data))))
	w := zlib.NewWriter(z)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	header := binary.LittleEndian.Uint64(b[0x28:]) + uint64(i)*64
	binary.LittleEndian.PutUint64(b[header+0x18:], uint64(len(b))) // sh_offset
	binary.LittleEndian.PutUint64(b[header+0x20:], uint64(z.Len()))
	b = bytes.Replace(b, []byte(".rela.dyn\x00"), []byte(".zdebug.x\x00"), 1)
	packed := exe + ".zdebug"
	if err := os.WriteFile(packed, append(b, z.Bytes()...), 0o644); err != nil {
		t.Fatal(err)
	}
	if e := readELF(t, packed); len(e.imports) != 0 {
		t.Errorf("imports = %v", e.imports)
	}
}

// compressSection returns a copy of exe whose section name is marked compressed
// and really expands to size zero bytes.
func compressSection(t *testing.T, exe, name string, size int) string {
	t.Helper()
	f, err := elf.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	i := slices.IndexFunc(f.Sections, func(s *elf.Section) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("no %s", name)
	}
	var z bytes.Buffer
	if err := binary.Write(&z, binary.LittleEndian, elf.Chdr64{Type: uint32(elf.COMPRESS_ZLIB), Size: uint64(size), Addralign: 1}); err != nil {
		t.Fatal(err)
	}
	w := zlib.NewWriter(&z)
	if _, err := w.Write(make([]byte, size)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	header := b[binary.LittleEndian.Uint64(b[0x28:])+uint64(i)*64:]
	binary.LittleEndian.PutUint64(header[0x08:], uint64(f.Sections[i].Flags|elf.SHF_COMPRESSED))
	binary.LittleEndian.PutUint64(header[0x18:], uint64(len(b))) // sh_offset
	binary.LittleEndian.PutUint64(header[0x20:], uint64(z.Len()))
	out := exe + name
	if err := os.WriteFile(out, append(b, z.Bytes()...), 0o644); err != nil {
		t.Fatal(err)
	}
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
				if e := readELF(t, path); len(e.Symbols) != 0 {
					t.Errorf("%s: %d symbols", name, len(e.Symbols))
				}
			},
			// objdump may reject the file; only our own reading is measured.
			"Disassemble": func() {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				if _, err := Disassemble(ctx, path, DisasmOptions{}); ctx.Err() != nil {
					t.Errorf("%s: %v", name, err)
				}
			},
		} {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			read()
			runtime.ReadMemStats(&after)
			if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 64 {
				t.Errorf("%s %s: allocated %d MiB", reader, name, got)
			}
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
	if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 8 {
		t.Errorf("allocated %d MiB", got)
	}
	for _, err := range []error{infoErr, err} {
		if err == nil || !strings.Contains(err.Error(), "malformed ELF: compressed section name table") {
			t.Errorf("err = %v", err)
		}
	}
	// It is still an ELF file, so that opening it reports why it cannot be read.
	if !IsELF(path) {
		t.Error("IsELF = false")
	}
}

// The check reads raw headers, so it needs both classes and byte orders.
func TestELFInfoSectionNameCheck(t *testing.T) {
	for _, class := range []elf.Class{elf.ELFCLASS32, elf.ELFCLASS64} {
		for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			// The ELF header, then section 0 and section 1, the name table.
			ehsize, shsize, shoffAt, entAt, linkAt := 52, 40, 0x20, 0x2e, 0x18
			if class == elf.ELFCLASS64 {
				ehsize, shsize, shoffAt, entAt, linkAt = 64, 64, 0x28, 0x3a, 0x28
			}
			file := func(shstrndx uint16, flags elf.SectionFlag) []byte {
				b := make([]byte, ehsize+2*shsize)
				copy(b, elf.ELFMAG)
				b[elf.EI_CLASS], b[elf.EI_DATA] = byte(class), byte(elf.ELFDATA2LSB)
				if order == binary.BigEndian {
					b[elf.EI_DATA] = byte(elf.ELFDATA2MSB)
				}
				names := b[ehsize+shsize:]
				if class == elf.ELFCLASS64 {
					order.PutUint64(b[shoffAt:], uint64(ehsize))
					order.PutUint64(names[8:], uint64(flags))
				} else {
					order.PutUint32(b[shoffAt:], uint32(ehsize))
					order.PutUint32(names[8:], uint32(flags))
				}
				order.PutUint16(b[entAt:], uint16(shsize))
				order.PutUint16(b[entAt+4:], shstrndx)
				order.PutUint32(b[ehsize+linkAt:], 1) // for SHN_XINDEX
				return b
			}
			for name, tt := range map[string]struct {
				b    []byte
				want bool
			}{
				"compressed": {file(1, elf.SHF_COMPRESSED), true},
				"extended":   {file(uint16(elf.SHN_XINDEX), elf.SHF_COMPRESSED), true},
				"plain":      {file(1, elf.SHF_ALLOC), false},
				"undefined":  {file(0, elf.SHF_COMPRESSED), false},
				"outside":    {file(9, elf.SHF_COMPRESSED), false},
				"cut":        {file(1, elf.SHF_COMPRESSED)[:ehsize+shsize], false},
				"header":     {file(1, elf.SHF_COMPRESSED)[:20], false},
			} {
				if got := compressedNames(bytes.NewReader(tt.b)); got != tt.want {
					t.Errorf("%v %v %s: %v", class, order, name, got)
				}
			}
		}
	}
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
			if got := readELF(t, buildExe(t, elfSrc, tt.ld...)).Hardening; got != tt.want {
				t.Errorf("hardening = %+v, want %+v", got, tt.want)
			}
		})
	}
	canary := elfSrc + ".text\n.globl __stack_chk_fail\n__stack_chk_fail: ret\n"
	if !readELF(t, buildExe(t, canary)).Hardening.Canary {
		t.Error("defined __stack_chk_fail: no canary")
	}
	if !readELF(t, buildObject(t, elfSrc+".text\n\tcall __stack_chk_fail\n")).Hardening.Canary {
		t.Error("undefined __stack_chk_fail in an object: no canary")
	}
}

func TestDynamicMetadata(t *testing.T) {
	const ldso = "/lib64/ld-linux-x86-64.so.2"
	lib := buildExe(t, ".globl puts\n.type puts,@function\nputs: ret\n", "-shared", "-soname", "libfake.so.1")
	exe := buildExe(t, ".globl _start\n_start: call puts@PLT\n",
		"-pie", "--build-id=0x0123abcd", "--dynamic-linker="+ldso, lib)
	e := readELF(t, exe)
	if e.Interp != ldso || e.BuildID != "0123abcd" || !slices.Equal(e.Needed, []string{"libfake.so.1"}) || !slices.Equal(e.Imports, []string{"puts"}) {
		t.Errorf("interp=%q buildID=%q needed=%q imports=%q", e.Interp, e.BuildID, e.Needed, e.Imports)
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
	if got := texts(e, ".rodata"); !slices.Equal(got, want) {
		t.Errorf("strings = %q", got)
	}
	if got := len(texts(e, ".text")) + len(texts(e, ".bss")); got != 0 || e.StringsTruncated {
		t.Errorf("%d strings from .text/.bss, truncated=%v", got, e.StringsTruncated)
	}
	if s := e.Strings[0]; s.Addr == 0 {
		t.Errorf("no address: %+v", s)
	} else if text, ok := e.StringAt(s.Addr); !ok || text != s.Text {
		t.Errorf("StringAt = %q, %v", text, ok)
	}

	many := readELF(t, buildExe(t, ".globl _start\n_start: ret\n.section .rodata\n.rept 10001\n.asciz \"abcd\"\n.endr\n"))
	if len(many.Strings) != 10_000 || !many.StringsTruncated {
		t.Errorf("count cap: %d strings, truncated=%v", len(many.Strings), many.StringsTruncated)
	}
	big := readELF(t, buildExe(t, ".globl _start\n_start: ret\n.section .rodata\n.fill 16<<20, 1, 0\n.asciz \"beyond\"\n"))
	if len(big.Strings) != 0 || !big.StringsTruncated {
		t.Errorf("read cap: %v, truncated=%v", big.Strings, big.StringsTruncated)
	}
}
