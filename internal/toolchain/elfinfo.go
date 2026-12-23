package toolchain

import (
	"bytes"
	"cmp"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// ELFSection is one section header. Its name is safe to display.
type ELFSection struct {
	Name               string
	Addr, Size         uint64
	Exec, Write, Alloc bool
}

// ELFSymbol is a named, defined symbol. Its strings are safe to display.
type ELFSymbol struct {
	Name         string
	Addr, Size   uint64
	Section      string // "" for absolute and other section-less symbols
	Func, Global bool   // Global: GLOBAL or WEAK binding
}

// ELFRange is a half-open address range; End is exclusive.
type ELFRange struct{ Start, End uint64 }

// ELFInfo is everything about a file that is not an instruction. It is immutable
// once returned, so it can be shared across goroutines without copying.
type ELFInfo struct {
	Type, Machine string // "EXEC", "DYN" or "REL"; "EM_X86_64"
	Class         int    // 32 or 64
	Entry         uint64
	PIE           bool // DYN with an interpreter or DF_1_PIE; a shared library without an interpreter is false
	Dynamic       bool // has an interpreter
	Stripped      bool // no .symtab
	Sections      []ELFSection
	Symbols       []ELFSymbol // named and defined, sorted by address then name
	Funcs         []ELFRange  // functions listed in .eh_frame, sorted by Start; nil when there are none

	imports map[uint64]string // GOT slot address to symbol name
}

// ReadELFInfo reads a file's metadata without running it. It returns ErrNotELF
// for other files and an error for headers that cannot be read. Damaged symbol
// tables, unwind data or relocations only leave the matching fields empty.
func ReadELFInfo(path string) (*ELFInfo, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := checkELF(path); err != nil {
		return nil, err
	}
	f, err := elf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("reading ELF %s: %w", sanitize(path), err)
	}
	defer func() { _ = f.Close() }() // read-only

	e := &ELFInfo{
		Type:     strings.TrimPrefix(f.Type.String(), "ET_"),
		Machine:  f.Machine.String(),
		Class:    32,
		Entry:    f.Entry,
		Stripped: f.SectionByType(elf.SHT_SYMTAB) == nil,
		Dynamic:  slices.ContainsFunc(f.Progs, func(p *elf.Prog) bool { return p.Type == elf.PT_INTERP }),
	}
	if f.Class == elf.ELFCLASS64 {
		e.Class = 64
	}
	if f.Type == elf.ET_DYN {
		flags, _ := f.DynValue(elf.DT_FLAGS_1) // unreadable means not marked
		e.PIE = e.Dynamic || slices.ContainsFunc(flags, func(v uint64) bool { return v&uint64(elf.DF_1_PIE) != 0 })
	}
	for _, s := range f.Sections {
		if s.Type == elf.SHT_NULL {
			continue
		}
		e.Sections = append(e.Sections, ELFSection{
			Name: sanitize(s.Name), Addr: s.Addr, Size: s.Size,
			Exec: s.Flags&elf.SHF_EXECINSTR != 0, Write: s.Flags&elf.SHF_WRITE != 0, Alloc: s.Flags&elf.SHF_ALLOC != 0,
		})
	}
	e.Symbols = metadataSymbols(f)
	// In an object file the unwind addresses are unapplied relocations.
	if f.Type != elf.ET_REL {
		e.Funcs = ehFrameFuncs(f)
	}
	e.imports = gotImports(f)
	return e, nil
}

func compareSymbols(a, b ELFSymbol) int {
	return cmp.Or(cmp.Compare(a.Addr, b.Addr), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Section, b.Section))
}

// metadataSymbols merges .symtab and .dynsym. Thread-local symbols are left out:
// their values are offsets, not addresses.
func metadataSymbols(f *elf.File) []ELFSymbol {
	var out []ELFSymbol
	for _, s := range elfSymbols(f) {
		typ, bind := elf.ST_TYPE(s.Info), elf.ST_BIND(s.Info)
		if typ == elf.STT_SECTION || typ == elf.STT_TLS {
			continue
		}
		sym := ELFSymbol{
			Name: sanitize(s.Name), Addr: s.Value, Size: s.Size,
			Func:   typ == elf.STT_FUNC || typ == elf.STT_GNU_IFUNC,
			Global: bind == elf.STB_GLOBAL || bind == elf.STB_WEAK,
		}
		if int(s.Section) < len(f.Sections) {
			sym.Section = sanitize(f.Sections[s.Section].Name)
		}
		out = append(out, sym)
	}
	slices.SortStableFunc(out, compareSymbols) // .symtab wins a duplicate
	return slices.CompactFunc(out, func(a, b ELFSymbol) bool { return compareSymbols(a, b) == 0 })
}

// sectionAt returns the loaded section containing addr. Code wins where ranges
// overlap (object files); otherwise the later one does, because .tbss shares its
// addresses with the section after it.
func (e *ELFInfo) sectionAt(addr uint64) (ELFSection, bool) {
	contains := func(s ELFSection) bool { return s.Alloc && addr >= s.Addr && addr-s.Addr < s.Size }
	if i := slices.IndexFunc(e.Sections, func(s ELFSection) bool { return s.Exec && contains(s) }); i >= 0 {
		return e.Sections[i], true
	}
	for _, s := range slices.Backward(e.Sections) {
		if contains(s) {
			return s, true
		}
	}
	return ELFSection{}, false
}

// SymbolAt returns the last symbol at or before addr in the same section. It is
// false when addr is in no loaded section or no symbol precedes it there.
func (e *ELFInfo) SymbolAt(addr uint64) (ELFSymbol, bool) {
	sec, ok := e.sectionAt(addr)
	if !ok {
		return ELFSymbol{}, false
	}
	end, _ := slices.BinarySearchFunc(e.Symbols, addr, func(s ELFSymbol, a uint64) int {
		if s.Addr <= a {
			return -1
		}
		return 1
	})
	for _, s := range slices.Backward(e.Symbols[:end]) {
		if s.Addr < sec.Addr {
			break
		}
		if s.Section == sec.Name {
			return s, true
		}
	}
	return ELFSymbol{}, false
}

// Lookup finds a symbol by exact name; of several, the lowest address.
func (e *ELFInfo) Lookup(name string) (ELFSymbol, bool) {
	if i := slices.IndexFunc(e.Symbols, func(s ELFSymbol) bool { return s.Name == name }); i >= 0 {
		return e.Symbols[i], true
	}
	return ELFSymbol{}, false
}

// FuncRange returns the function containing addr when its extent is known:
// an .eh_frame entry, else a Func symbol with a size. It is false otherwise;
// labels alone do not show where a function ends.
func (e *ELFInfo) FuncRange(addr uint64) (ELFRange, bool) {
	i, found := slices.BinarySearchFunc(e.Funcs, addr, func(r ELFRange, a uint64) int { return cmp.Compare(r.Start, a) })
	if !found {
		i--
	}
	if i >= 0 && addr < e.Funcs[i].End {
		return e.Funcs[i], true
	}
	sec, ok := e.sectionAt(addr)
	if !ok {
		return ELFRange{}, false
	}
	for _, s := range e.Symbols {
		if s.Func && s.Section == sec.Name && addr >= s.Addr && addr-s.Addr < s.Size {
			return ELFRange{s.Addr, s.Addr + s.Size}, true
		}
	}
	return ELFRange{}, false
}

// ImportAt returns the imported symbol bound to a GOT slot, without its version.
// It is false for any other address and for files without section headers.
func (e *ELFInfo) ImportAt(slot uint64) (string, bool) {
	name, ok := e.imports[slot]
	return name, ok
}

// gotImports reads the GLOB_DAT and JMP_SLOT relocations against .dynsym, up to
// relocMax bytes of them: a hostile file can declare thousands of sections over
// the same data, or compressed ones that expand without limit.
func gotImports(f *elf.File) map[uint64]string {
	// Both types are 6 and 7 on x86-64 and i386.
	if f.Machine != elf.EM_X86_64 && f.Machine != elf.EM_386 {
		return nil
	}
	syms, err := f.DynamicSymbols()
	if err != nil {
		return nil
	}
	imports := map[uint64]string{}
	left := uint64(relocMax)
	for _, s := range f.Sections {
		if s.Type != elf.SHT_RELA && s.Type != elf.SHT_REL || //nolint:misspell // ELF's "relocation with addend"
			int(s.Link) >= len(f.Sections) || f.Sections[s.Link].Type != elf.SHT_DYNSYM {
			continue
		}
		// Size is the decompressed size, except for .zdebug* names, where Data
		// takes it from the section's own header. No relocation section is so named.
		if s.Size > left || strings.HasPrefix(s.Name, ".zdebug") {
			continue
		}
		left -= s.Size
		data, err := s.Data()
		if err != nil {
			continue
		}
		word := 4
		if f.Class == elf.ELFCLASS64 {
			word = 8
		}
		size := 2 * word
		if s.Type == elf.SHT_RELA { //nolint:misspell // as above
			size += word
		}
		for ; len(data) >= size; data = data[size:] {
			var slot, sym, typ uint64
			if word == 8 {
				info := f.ByteOrder.Uint64(data[8:])
				slot, sym, typ = f.ByteOrder.Uint64(data), info>>32, info&0xffffffff
			} else {
				info := f.ByteOrder.Uint32(data[4:])
				slot, sym, typ = uint64(f.ByteOrder.Uint32(data)), uint64(info>>8), uint64(info&0xff)
			}
			// DynamicSymbols omits the null symbol at index 0.
			if (typ == uint64(elf.R_X86_64_GLOB_DAT) || typ == uint64(elf.R_X86_64_JMP_SLOT)) &&
				sym > 0 && sym <= uint64(len(syms)) {
				imports[slot] = sanitize(syms[sym-1].Name)
			}
		}
	}
	return imports
}

const (
	ehFrameMax = 16 << 20
	relocMax   = 16 << 20 // all relocation sections together
	// ehPCRel32 is DW_EH_PE_pcrel|DW_EH_PE_sdata4, what GNU as and gcc write.
	ehPCRel32 = 0x1b
)

// ehFrameFuncs returns the address range of every FDE in .eh_frame, which
// survives strip. It returns nil if anything is unexpected: a partial list would
// be trusted as complete.
func ehFrameFuncs(f *elf.File) []ELFRange {
	sec := f.Section(".eh_frame")
	if sec == nil || sec.Size > ehFrameMax {
		return nil
	}
	data, err := sec.Data()
	if err != nil {
		return nil
	}
	var funcs []ELFRange
	cies := map[int]bool{} // offsets of the accepted CIEs
	for off := 0; off+4 <= len(data); {
		length := int(f.ByteOrder.Uint32(data[off:]))
		if length == 0 {
			break // terminator
		}
		if length < 4 || length > len(data)-off-4 {
			return nil
		}
		body := data[off+4 : off+4+length]
		if id := int(f.ByteOrder.Uint32(body)); id == 0 {
			if !ehCIE(body[4:], f.Class) {
				return nil
			}
			cies[off] = true
		} else {
			// id is the distance back from this field to the FDE's CIE.
			if !cies[off+4-id] || length < 12 {
				return nil
			}
			start := sec.Addr + uint64(off+8) + uint64(int64(int32(f.ByteOrder.Uint32(body[4:]))))
			if f.Class == elf.ELFCLASS32 {
				start = uint64(uint32(start))
			}
			if size := uint64(f.ByteOrder.Uint32(body[8:])); size > 0 {
				funcs = append(funcs, ELFRange{start, start + size})
			}
		}
		off += 4 + length
	}
	slices.SortFunc(funcs, func(a, b ELFRange) int { return cmp.Compare(a.Start, b.Start) })
	return funcs
}

// ehCIE reports whether the CIE starting at its version byte says its FDEs use
// ehPCRel32.
func ehCIE(b []byte, class elf.Class) bool {
	if len(b) < 2 || b[0] != 1 && b[0] != 3 {
		return false
	}
	version := b[0]
	aug, b, ok := bytes.Cut(b[1:], []byte{0})
	if !ok || len(aug) == 0 || aug[0] != 'z' {
		return false
	}
	// skip drops n bytes; leb one LEB128 number, signed or not.
	skip := func(n int) {
		if n < 0 || n > len(b) {
			ok, n = false, len(b)
		}
		b = b[n:]
	}
	leb := func() {
		_, n := binary.Uvarint(b)
		if n <= 0 {
			n = -1
		}
		skip(n)
	}
	next := func() byte {
		if len(b) == 0 {
			ok = false
			return 0
		}
		c := b[0]
		b = b[1:]
		return c
	}
	leb() // code alignment
	leb() // data alignment
	if version == 1 {
		skip(1) // return address register
	} else {
		leb()
	}
	leb() // augmentation data length
	encoded := false
	for _, c := range aug[1:] {
		switch c {
		case 'R':
			if next() != ehPCRel32 {
				return false
			}
			encoded = true
		case 'L':
			skip(1)
		case 'P': // personality routine: its encoding, then the pointer
			switch next() & 0x0f {
			case 0x00:
				if class == elf.ELFCLASS64 {
					skip(8)
				} else {
					skip(4)
				}
			case 0x02, 0x0a:
				skip(2)
			case 0x03, 0x0b:
				skip(4)
			case 0x04, 0x0c:
				skip(8)
			case 0x01, 0x09:
				leb()
			default:
				return false
			}
		case 'S', 'B': // flags without data
		default:
			return false
		}
	}
	return ok && encoded
}
