package toolchain

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// craftedSection is one section of a craftELF file; name indexes the section
// name table.
type craftedSection struct {
	name, link uint32
	typ        elf.SectionType
	data       []byte
}

// craftELF writes an ELF64 file holding sections after the null one. The section
// name table is last and holds names.
func craftELF(t *testing.T, names []byte, sections ...craftedSection) string {
	t.Helper()
	sections = append(sections, craftedSection{typ: elf.SHT_STRTAB, data: names})
	const ehsize, shsize = 64, 64
	var data bytes.Buffer
	headers := make([]elf.Section64, 1, len(sections)+1)
	offsets := map[*byte]uint64{} // sections may share their bytes
	for _, s := range sections {
		var off uint64
		if len(s.data) > 0 {
			var ok bool
			if off, ok = offsets[&s.data[0]]; !ok {
				off = ehsize + uint64(data.Len())
				offsets[&s.data[0]] = off
				data.Write(s.data)
			}
		}
		headers = append(headers, elf.Section64{Name: s.name, Type: uint32(s.typ), Link: s.link, Off: off, Size: uint64(len(s.data))})
	}
	h := elf.Header64{
		Type: uint16(elf.ET_EXEC), Machine: uint16(elf.EM_X86_64), Version: uint32(elf.EV_CURRENT),
		Shoff: ehsize + uint64(data.Len()), Ehsize: ehsize, Shentsize: shsize,
		Shnum: uint16(len(headers)), Shstrndx: uint16(len(headers) - 1),
	}
	copy(h.Ident[:], elf.ELFMAG)
	h.Ident[elf.EI_CLASS], h.Ident[elf.EI_DATA], h.Ident[elf.EI_VERSION] = byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)
	var out bytes.Buffer
	for _, part := range []any{h, data.Bytes(), headers} {
		if err := binary.Write(&out, binary.LittleEndian, part); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "crafted")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// longName is a string table holding one 256 KiB name at offset 1.
func longName() []byte {
	return append(append([]byte{0}, bytes.Repeat([]byte{'a'}, 256<<10)...), 0)
}

// symbols is a symbol table of n entries after the null one, all with the name
// at offset 1.
func symbols(t *testing.T, n int) []byte {
	t.Helper()
	syms := make([]elf.Sym64, n+1)
	for i := range syms[1:] {
		syms[i+1] = elf.Sym64{Name: 1, Info: elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC), Shndx: 1, Value: uint64(i)}
	}
	var b bytes.Buffer
	if err := binary.Write(&b, binary.LittleEndian, syms); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// readBoth runs both readers of an untrusted file and returns their errors,
// failing if together they allocate more than a small file can justify.
func readBoth(t *testing.T, path string) (info *ELFInfo, infoErr, listErr error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	info, infoErr = ReadELFInfo(path)
	_, listErr = Disassemble(ctx, path, DisasmOptions{}) // objdump may reject the file
	runtime.ReadMemStats(&after)
	if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 64 {
		t.Errorf("allocated %d MiB", got)
	}
	return info, infoErr, listErr
}

// With e_shnum 0, debug/elf checks e_shstrndx against no count and panics.
func TestELFExtendedCountPanic(t *testing.T) {
	const count = 0xff00
	b := make([]byte, 64+count*64)
	copy(b, elf.ELFMAG)
	b[elf.EI_CLASS], b[elf.EI_DATA], b[elf.EI_VERSION] = byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)
	le := binary.LittleEndian
	le.PutUint32(b[0x14:], uint32(elf.EV_CURRENT))
	le.PutUint64(b[0x28:], 64)       // e_shoff
	le.PutUint16(b[0x34:], 64)       // e_ehsize
	le.PutUint16(b[0x3a:], 64)       // e_shentsize
	le.PutUint16(b[0x3e:], 0xfffe)   // e_shstrndx
	le.PutUint64(b[64+0x20:], count) // sh_size of section 0
	path := filepath.Join(t.TempDir(), "panic")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	_, infoErr := ReadELFInfo(path)
	_, listErr := Disassemble(t.Context(), path, DisasmOptions{})
	for _, err := range []error{infoErr, listErr} {
		if err == nil || !strings.Contains(err.Error(), "malformed ELF") {
			t.Errorf("err = %v", err)
		}
	}
}

func TestELFLongSymbolNames(t *testing.T) {
	for _, typ := range []elf.SectionType{elf.SHT_SYMTAB, elf.SHT_DYNSYM} {
		path := craftELF(t, []byte{0},
			craftedSection{typ: elf.SHT_STRTAB, data: longName()},
			craftedSection{typ: typ, link: 1, data: symbols(t, 2000)})
		info, err, _ := readBoth(t, path)
		if err != nil || len(info.Symbols) != 0 {
			t.Fatalf("%v: %v", typ, err)
		}
	}
}

func TestELFLongSectionNames(t *testing.T) {
	sections := make([]craftedSection, 2000)
	for i := range sections {
		sections[i] = craftedSection{name: 1, typ: elf.SHT_PROGBITS}
	}
	path := craftELF(t, longName(), sections...)
	_, infoErr, listErr := readBoth(t, path)
	for _, err := range []error{infoErr, listErr} {
		if err == nil || !strings.Contains(err.Error(), "malformed ELF: section names") {
			t.Errorf("err = %v", err)
		}
	}
	// It is still an ELF file, so that opening it reports why it cannot be read.
	if !IsELF(path) {
		t.Error("IsELF = false")
	}
}

// A section name with a control character is copied when made safe to show,
// which must happen once, not once per symbol in it.
func TestELFSymbolsShareSectionName(t *testing.T) {
	names := longName()
	names[1] = 1
	syms := symbols(t, 2000)
	strtab := []byte{0, 'f', 0}
	path := craftELF(t, names,
		craftedSection{name: 1, typ: elf.SHT_PROGBITS},
		craftedSection{typ: elf.SHT_STRTAB, data: strtab},
		craftedSection{typ: elf.SHT_SYMTAB, link: 2, data: syms})
	info, err, _ := readBoth(t, path)
	if err != nil || len(info.Symbols) != 2000 {
		t.Fatalf("%v", err)
	}
}

// Every version-need entry can point at the same 65535-long chain, which
// debug/elf copies once per entry.
func TestELFSharedVersionChain(t *testing.T) {
	const entries, chain = 100, 0xffff
	le := binary.LittleEndian
	need := make([]byte, 16*(entries+chain))
	for i := range entries {
		b := need[16*i:]
		le.PutUint16(b, 1)
		le.PutUint16(b[2:], chain)
		le.PutUint32(b[8:], uint32(16*(entries-i)))
		if i < entries-1 {
			le.PutUint32(b[12:], 16)
		}
	}
	for i := range chain - 1 {
		le.PutUint32(need[16*(entries+i)+12:], 16)
	}
	path := craftELF(t, []byte{0},
		craftedSection{typ: elf.SHT_STRTAB, data: []byte{0, 'f', 0}},
		craftedSection{typ: elf.SHT_DYNSYM, link: 1, data: symbols(t, 1)},
		craftedSection{typ: elf.SHT_GNU_VERSYM, link: 2, data: make([]byte, 4)},
		craftedSection{typ: elf.SHT_GNU_VERNEED, link: 1, data: need})
	info, err, _ := readBoth(t, path)
	if err != nil || len(info.Symbols) != 1 {
		t.Fatalf("%v", err)
	}
}
