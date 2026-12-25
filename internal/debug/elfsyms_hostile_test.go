package debug

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadCrafted(t *testing.T, b []byte) (es *elfSymbols, mib uint64) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "crafted")
	require.NoError(t, os.WriteFile(path, b, 0o600))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	es = loadELFSymbols(path)
	runtime.ReadMemStats(&after)
	return es, (after.TotalAlloc - before.TotalAlloc) >> 20
}

func elfBytes(t *testing.T, parts ...any) []byte {
	t.Helper()
	var out bytes.Buffer
	for _, p := range parts {
		require.NoError(t, binary.Write(&out, binary.LittleEndian, p))
	}
	return out.Bytes()
}

func elfHeader(shoff uint64, shnum, shstrndx uint16) elf.Header64 {
	h := elf.Header64{Type: uint16(elf.ET_EXEC), Version: uint32(elf.EV_CURRENT), Shoff: shoff, Ehsize: 64, Shentsize: 64, Shnum: shnum, Shstrndx: shstrndx}
	copy(h.Ident[:], elf.ELFMAG)
	h.Ident[elf.EI_CLASS], h.Ident[elf.EI_DATA], h.Ident[elf.EI_VERSION] = byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)
	return h
}

// debug/elf panics on an extended section count with an index past it.
func TestLoadELFSymbolsPanic(t *testing.T) {
	sections := make([]elf.Section64, 0xff00)
	sections[0].Size = uint64(len(sections))
	if es, _ := loadCrafted(t, elfBytes(t, elfHeader(64, 0, 0xfffe), sections)); es != nil {
		t.Fatalf("symbols = %+v", es.syms)
	}
}

// Every symbol gets its own copy of its name, and version tables can share one
// long chain.
func TestLoadELFSymbolsBounded(t *testing.T) {
	names := append(append([]byte{0}, bytes.Repeat([]byte{'a'}, 256<<10)...), 0)
	syms := make([]elf.Sym64, 2001)
	for i := range syms[1:] {
		syms[i+1] = elf.Sym64{Name: 1, Shndx: 1}
	}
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

	// build lays the data of the sections out after the header.
	type section struct {
		typ  elf.SectionType
		link uint32
		data []byte
	}
	build := func(sections ...section) []byte {
		headers := make([]elf.Section64, 1)
		var data []byte
		for _, s := range sections {
			headers = append(headers, elf.Section64{Type: uint32(s.typ), Link: s.link, Off: 64 + uint64(len(data)), Size: uint64(len(s.data))})
			data = append(data, s.data...)
		}
		return elfBytes(t, elfHeader(64+uint64(len(data)), uint16(len(headers)), 0), data, headers)
	}

	for name, tt := range map[string]struct {
		b    []byte
		want int
	}{
		"long names": {build(section{typ: elf.SHT_STRTAB, data: names}, section{elf.SHT_SYMTAB, 1, elfBytes(t, syms)}), 0},
		"versions": {build(
			section{typ: elf.SHT_STRTAB, data: []byte{0, 'f', 0}},
			section{elf.SHT_DYNSYM, 1, elfBytes(t, []elf.Sym64{{}, {Name: 1, Shndx: 1}})},
			section{elf.SHT_GNU_VERSYM, 2, make([]byte, 4)},
			section{elf.SHT_GNU_VERNEED, 1, need},
		), 1},
	} {
		es, mib := loadCrafted(t, tt.b)
		if assert.NotNil(t, es, "%s: loaded %v, allocated", name, es != nil) {
			assert.Len(t, es.syms, tt.want, "%s: loaded %v, allocated", name, es != nil)
			assert.LessOrEqual(t, mib, uint64(64), "%s: loaded %v, allocated", name, es != nil)
		}
	}
}
