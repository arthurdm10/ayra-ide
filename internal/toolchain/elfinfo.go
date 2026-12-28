package toolchain

import (
	"bufio"
	"bytes"
	"cmp"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
)

// ELFSection is one section header. Its name is safe to display.
type ELFSection struct {
	Name               string
	Index              int // of its section header
	Addr, Size         uint64
	Exec, Write, Alloc bool
}

// ELFSymbol is a named, defined symbol. Its strings are safe to display.
type ELFSymbol struct {
	Name         string
	Addr, Size   uint64
	Section      string // "" for absolute and other section-less symbols
	Index        int    // section header of Section, which names alone may not tell; 0 = none
	Func, Global bool   // Global: GLOBAL or WEAK binding
}

// Hardening lists the exploit mitigations a file was linked with. An object
// file has no segments, so only Canary means something there.
type Hardening struct {
	NX     bool   // PT_GNU_STACK without the execute flag; no such segment is off
	Canary bool   // __stack_chk_fail is imported or defined
	RELRO  string // "none", "partial" (PT_GNU_RELRO) or "full" (also bound at load)
}

// ELFString is a run of printable ASCII in a loaded data section. Its strings
// are safe to display.
type ELFString struct {
	Addr          uint64
	Section, Text string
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
	// Funcs are the functions listed in .eh_frame, sorted by Start; nil when
	// there are none, and for an object file, where an address alone does not
	// place one: see FuncRange.
	Funcs []ELFRange

	Interp    string   // program interpreter, "" for a static file
	BuildID   string   // GNU build ID in hexadecimal
	Needed    []string // DT_NEEDED libraries, in the file's order
	Imports   []string // undefined dynamic symbols (of an object file, undefined symbols), sorted
	Hardening Hardening
	// Loads holds the PT_LOAD program headers, in the file's order: they are
	// kept so that nothing opens the file a second time to place an address.
	Loads   []elf.ProgHeader
	Strings []ELFString // sorted by Addr; see elfStrings for what counts
	// StringsTruncated reports that a cap ended the search before the file did.
	StringsTruncated bool

	imports map[uint64]string // GOT slot address to symbol name
	// objFuncs are an object file's .eh_frame functions by section header
	// index, each list sorted by Start.
	objFuncs map[int][]ELFRange
	// execSegments holds the start of each executable segment of a file without
	// section headers, which is listed by segment.
	execSegments []uint64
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
	f, err := openELF(path)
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
	for i, s := range f.Sections {
		if s.Type == elf.SHT_NULL {
			continue
		}
		e.Sections = append(e.Sections, ELFSection{
			Index: i, Name: sanitize(s.Name), Addr: s.Addr, Size: s.Size,
			Exec: s.Flags&elf.SHF_EXECINSTR != 0, Write: s.Flags&elf.SHF_WRITE != 0, Alloc: s.Flags&elf.SHF_ALLOC != 0,
		})
	}
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD {
			continue
		}
		e.Loads = append(e.Loads, p.ProgHeader)
		if len(f.Sections) == 0 && p.Flags&elf.PF_X != 0 {
			e.execSegments = append(e.execSegments, p.Vaddr)
		}
	}
	e.Symbols = metadataSymbols(f)
	if f.Type == elf.ET_REL {
		e.objFuncs = objectFuncs(f)
	} else {
		e.Funcs = ehFrameFuncs(f)
	}
	dynsyms, _ := f.DynamicSymbols() // damaged or absent: no imports
	dynamic := readDynamic(f)
	e.imports = gotImports(f, dynamic)

	undefined := dynsyms
	if f.Type == elf.ET_REL {
		undefined, _ = f.Symbols()
	}
	for _, s := range undefined {
		if s.Section == elf.SHN_UNDEF && s.Name != "" {
			e.Imports = append(e.Imports, sanitize(s.Name))
		}
	}
	slices.Sort(e.Imports)
	e.Imports = slices.Compact(e.Imports)

	e.Interp = interpreter(f)
	e.BuildID = buildID(f)
	flags, flags1 := dynamic.tags[elf.DT_FLAGS], dynamic.tags[elf.DT_FLAGS_1]
	e.PIE = f.Type == elf.ET_DYN && (e.Dynamic || flags1&uint64(elf.DF_1_PIE) != 0)
	e.Needed = dynamic.neededNames(f)
	e.Hardening = hardening(f, flags, flags1)
	_, defined := e.Lookup("__stack_chk_fail")
	_, imported := slices.BinarySearch(e.Imports, "__stack_chk_fail")
	e.Hardening.Canary = defined || imported
	e.Strings, e.StringsTruncated = elfStrings(f)
	return e, nil
}

// progData reads up to limit bytes of a segment, starting off bytes into it.
// A segment is never decompressed; a short or damaged one gives what is there.
func progData(p *elf.Prog, off, limit uint64) []byte {
	if off >= p.Filesz {
		return nil
	}
	data, _ := io.ReadAll(io.NewSectionReader(p, int64(off), int64(min(limit, p.Filesz-off))))
	return data
}

// cString returns b up to its first NUL, cut at stringMax and safe to display.
func cString(b []byte) string {
	b = b[:min(len(b), stringMax)]
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return sanitize(string(b))
}

func interpreter(f *elf.File) string {
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			return cString(progData(p, 0, stringMax))
		}
	}
	return ""
}

// buildID returns the NT_GNU_BUILD_ID note of the PT_NOTE segments, reading at
// most noteMax bytes of them.
func buildID(f *elf.File) string {
	left := uint64(noteMax)
	for _, p := range f.Progs {
		if p.Type != elf.PT_NOTE || left == 0 {
			continue
		}
		data := progData(p, 0, left)
		left -= uint64(len(data))
		align := uint64(4)
		if p.Align == 8 {
			align = 8
		}
		up := func(n uint64) uint64 { return (n + align - 1) &^ (align - 1) }
		for len(data) >= 12 {
			namesz, descsz := uint64(f.ByteOrder.Uint32(data)), uint64(f.ByteOrder.Uint32(data[4:]))
			desc := up(12 + namesz)
			if desc+descsz > uint64(len(data)) {
				break
			}
			const ntGNUBuildID = 3
			if f.ByteOrder.Uint32(data[8:]) == ntGNUBuildID && string(data[12:12+namesz]) == "GNU\x00" {
				return hex.EncodeToString(data[desc : desc+min(descsz, 64)])
			}
			data = data[min(up(desc+descsz), uint64(len(data))):]
		}
	}
	return ""
}

// fileWord reads an address-sized field of f, which b must hold.
func fileWord(f *elf.File, b []byte) uint64 {
	if f.Class == elf.ELFCLASS64 {
		return f.ByteOrder.Uint64(b)
	}
	return uint64(f.ByteOrder.Uint32(b))
}

func wordSize(f *elf.File) int {
	if f.Class == elf.ELFCLASS64 {
		return 8
	}
	return 4
}

// dynamicInfo is the dynamic segment, read as the loader reads it, so that it
// works without section headers. The zero value is a static file's.
type dynamicInfo struct {
	tags   map[elf.DynTag]uint64 // the last value of each tag
	needed []uint64              // DT_NEEDED string offsets, in the file's order
}

func readDynamic(f *elf.File) dynamicInfo {
	d := dynamicInfo{tags: map[elf.DynTag]uint64{}}
	i := slices.IndexFunc(f.Progs, func(p *elf.Prog) bool { return p.Type == elf.PT_DYNAMIC })
	if i < 0 {
		return d
	}
	word := wordSize(f)
	for data := progData(f.Progs[i], 0, dynamicMax); len(data) >= 2*word; data = data[2*word:] {
		tag, val := elf.DynTag(fileWord(f, data)), fileWord(f, data[word:])
		if tag == elf.DT_NULL {
			break
		}
		d.tags[tag] = val
		if tag == elf.DT_NEEDED && len(d.needed) < neededMax {
			d.needed = append(d.needed, val)
		}
	}
	return d
}

// segmentAt reads the file's bytes from address addr to the end of its
// segment. It is empty when no segment has contents there, and for address 0,
// which stands for a missing dynamic entry: the ELF header is there, no table.
func segmentAt(f *elf.File, addr uint64) *io.SectionReader {
	for _, p := range f.Progs {
		if addr != 0 && p.Type == elf.PT_LOAD && addr >= p.Vaddr && addr-p.Vaddr < p.Filesz {
			off := addr - p.Vaddr
			return io.NewSectionReader(p, int64(off), int64(p.Filesz-off))
		}
	}
	return io.NewSectionReader(bytes.NewReader(nil), 0, 0)
}

// loaded reads up to size bytes at addr; a damaged file gives what is there.
func loaded(f *elf.File, addr, size uint64) []byte {
	data, _ := io.ReadAll(io.LimitReader(segmentAt(f, addr), int64(size)))
	return data
}

// strings is the dynamic string table, cut at stringsMaxRead.
func (d dynamicInfo) strings(f *elf.File) []byte {
	return loaded(f, d.tags[elf.DT_STRTAB], min(d.tags[elf.DT_STRSZ], stringsMaxRead))
}

func (d dynamicInfo) neededNames(f *elf.File) (names []string) {
	if len(d.needed) == 0 {
		return nil
	}
	table := d.strings(f)
	for _, off := range d.needed {
		if off < uint64(len(table)) {
			names = append(names, cString(table[off:]))
		}
	}
	return names
}

// hardening fills everything but Canary, which depends on symbols.
func hardening(f *elf.File, flags, flags1 uint64) Hardening {
	h := Hardening{RELRO: "none"}
	for _, p := range f.Progs {
		switch p.Type {
		case elf.PT_GNU_STACK:
			h.NX = p.Flags&elf.PF_X == 0
		case elf.PT_GNU_RELRO:
			h.RELRO = "partial"
		}
	}
	if h.RELRO == "partial" && (flags&uint64(elf.DF_BIND_NOW) != 0 || flags1&uint64(elf.DF_1_NOW) != 0) {
		h.RELRO = "full"
	}
	return h
}

// elfStrings finds runs of at least stringMin printable ASCII bytes (tab
// included) in the loaded, non-executable sections that have file contents. It
// stops after stringsMax strings or stringsMaxRead bytes, which truncated
// reports, and cuts each string at stringMax bytes.
func elfStrings(f *elf.File) (out []ELFString, truncated bool) {
	left := uint64(stringsMaxRead)
	for _, s := range f.Sections {
		if s.Flags&elf.SHF_ALLOC == 0 || s.Flags&elf.SHF_EXECINSTR != 0 || s.Type == elf.SHT_NOBITS || s.Size == 0 {
			continue
		}
		if left == 0 {
			truncated = true
			break
		}
		// A file cut short keeps what could be read.
		data, _ := io.ReadAll(io.LimitReader(s.Open(), int64(left)))
		truncated = truncated || s.Size > left
		left -= uint64(len(data))
		name, start := sanitize(s.Name), 0
		for i := 0; i <= len(data); i++ {
			if i < len(data) && (data[i] >= ' ' && data[i] <= '~' || data[i] == '\t') {
				continue
			}
			if i-start >= stringMin {
				if len(out) == stringsMax {
					truncated = true
					break
				}
				out = append(out, ELFString{s.Addr + uint64(start), name, sanitize(string(data[start:min(i, start+stringMax)]))})
			}
			start = i + 1
		}
	}
	slices.SortStableFunc(out, func(a, b ELFString) int { return cmp.Compare(a.Addr, b.Addr) })
	return out, truncated
}

// StringAt returns the string that starts at addr. It is always false for an
// object file, where every section starts at address 0.
func (e *ELFInfo) StringAt(addr uint64) (string, bool) {
	if e.Type == "REL" {
		return "", false
	}
	i, ok := slices.BinarySearchFunc(e.Strings, addr, func(s ELFString, a uint64) int { return cmp.Compare(s.Addr, a) })
	if !ok {
		return "", false
	}
	return e.Strings[i].Text, true
}

func compareSymbols(a, b ELFSymbol) int {
	return cmp.Or(cmp.Compare(a.Addr, b.Addr), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Section, b.Section), cmp.Compare(a.Index, b.Index))
}

// metadataSymbols merges .symtab and .dynsym. Thread-local symbols are left out:
// their values are offsets, not addresses.
func metadataSymbols(f *elf.File) []ELFSymbol {
	var out []ELFSymbol
	names := sectionNames(f)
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
		if s.Section != elf.SHN_UNDEF && int(s.Section) < len(names) {
			sym.Section, sym.Index = names[s.Section], int(s.Section)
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

// Lookup finds a symbol by exact name; of several, the lowest address.
func (e *ELFInfo) Lookup(name string) (ELFSymbol, bool) {
	if i := slices.IndexFunc(e.Symbols, func(s ELFSymbol) bool { return s.Name == name }); i >= 0 {
		return e.Symbols[i], true
	}
	return ELFSymbol{}, false
}

// FuncRange returns the function containing addr when its extent is known:
// an .eh_frame entry, else a Func symbol with a size. It is false otherwise;
// labels alone do not show where a function ends. section is the header index of
// addr's section, needed in an object file, where addresses repeat between
// sections; a linked file ignores it.
func (e *ELFInfo) FuncRange(addr uint64, section int) (ELFRange, bool) {
	funcs := e.Funcs
	if e.Type == "REL" {
		funcs = e.objFuncs[section]
	}
	i, found := slices.BinarySearchFunc(funcs, addr, func(r ELFRange, a uint64) int { return cmp.Compare(r.Start, a) })
	if !found {
		i--
	}
	if i >= 0 && addr < funcs[i].End {
		return funcs[i], true
	}
	if e.Type != "REL" {
		sec, ok := e.sectionAt(addr)
		if !ok {
			return ELFRange{}, false
		}
		section = sec.Index
	}
	for _, s := range e.Symbols {
		if s.Func && s.Index == section && addr >= s.Addr && addr-s.Addr < s.Size {
			return ELFRange{s.Addr, s.Addr + s.Size}, true
		}
	}
	return ELFRange{}, false
}

// ImportAt returns the imported symbol bound to a GOT slot, without its version.
// It is false for any other address.
func (e *ELFInfo) ImportAt(slot uint64) (string, bool) {
	name, ok := e.imports[slot]
	return name, ok
}

// gotImports names the GOT slots of the GLOB_DAT and JMP_SLOT relocations the
// loader would apply. It reads at most relocMax bytes of relocations, one at a
// time, and names at most slotsMax slots with importNamesMax bytes of names.
func gotImports(f *elf.File, d dynamicInfo) map[uint64]string {
	// Both types are 6 and 7 on x86-64 and i386.
	if f.Machine != elf.EM_X86_64 && f.Machine != elf.EM_386 {
		return nil
	}
	word, symSize := wordSize(f), int64(elf.Sym32Size)
	if word == 8 {
		symSize = elf.Sym64Size
	}
	imports := map[uint64]string{}
	names := map[uint64]string{} // many slots can name one symbol: read it once
	symbols, table := segmentAt(f, d.tags[elf.DT_SYMTAB]), d.strings(f)
	left, nameLeft := uint64(relocMax), importNamesMax
	for _, t := range []struct {
		addr, size elf.DynTag
		addend     bool
	}{
		{elf.DT_RELA, elf.DT_RELASZ, true}, //nolint:misspell // ELF's "relocation with addend"
		{elf.DT_REL, elf.DT_RELSZ, false},
		{elf.DT_JMPREL, elf.DT_PLTRELSZ, d.tags[elf.DT_PLTREL] == uint64(elf.DT_RELA)}, //nolint:misspell // as above
	} {
		if d.tags[t.size] == 0 {
			continue
		}
		n := min(d.tags[t.size], left)
		left -= n
		r := bufio.NewReaderSize(io.LimitReader(segmentAt(f, d.tags[t.addr]), int64(n)), 64<<10)
		size := 2 * word
		if t.addend {
			size += word
		}
		var record [24]byte
		for len(imports) < slotsMax {
			if _, err := io.ReadFull(r, record[:size]); err != nil {
				break // the end, or a file cut short
			}
			slot, info := fileWord(f, record[:]), fileWord(f, record[word:])
			sym, typ := info>>32, info&0xffffffff
			if word == 4 {
				sym, typ = info>>8, info&0xff
			}
			if typ != uint64(elf.R_X86_64_GLOB_DAT) && typ != uint64(elf.R_X86_64_JMP_SLOT) || sym == 0 {
				continue
			}
			name, ok := names[sym]
			if !ok {
				var b [4]byte // st_name comes first in both classes
				if _, err := symbols.ReadAt(b[:], int64(sym)*symSize); err != nil {
					continue
				}
				off := uint64(f.ByteOrder.Uint32(b[:]))
				if off >= uint64(len(table)) {
					continue
				}
				raw, _, _ := bytes.Cut(table[off:], []byte{0})
				if nameLeft -= len(raw); nameLeft < 0 {
					return imports
				}
				name = sanitize(string(raw))
				names[sym] = name
			}
			if name != "" {
				imports[slot] = name
			}
		}
	}
	return imports
}

const (
	stringMin      = 4
	stringMax      = 256 // bytes of one string read from a file
	stringsMax     = 10_000
	stringsMaxRead = 16 << 20
	dynamicMax     = 64 << 10
	noteMax        = 1 << 20
	neededMax      = 1000

	ehFrameMax     = 16 << 20
	relaMax        = 32 << 20  // the relocations of one section of an object file
	relocMax       = 128 << 20 // all dynamic relocations together, of which most name nothing
	slotsMax       = 1 << 20
	importNamesMax = 16 << 20
)

// ehFrameFuncs returns the address range of every FDE in a linked file's
// .eh_frame, which survives strip. It returns nil if anything is unexpected: a
// partial list would be trusted as complete.
func ehFrameFuncs(f *elf.File) []ELFRange {
	sec := f.Section(".eh_frame")
	if sec == nil {
		return nil
	}
	var funcs []ELFRange
	ok := eachFDE(f, sec, func(field int, enc byte, pointer []byte, size uint64) bool {
		start := ehValue(f.ByteOrder, pointer, enc&0x08 != 0)
		if enc&0x70 == ehPCRel {
			start += sec.Addr + uint64(field)
		}
		if f.Class == elf.ELFCLASS32 {
			start = uint64(uint32(start))
		}
		if start+size < start {
			return false
		}
		funcs = append(funcs, ELFRange{start, start + size})
		return true
	})
	if !ok {
		return nil
	}
	slices.SortFunc(funcs, compareStarts)
	return funcs
}

// objectFuncs is ehFrameFuncs for an x86-64 object file, where each FDE's start
// is left to a relocation that names the function's section.
func objectFuncs(f *elf.File) map[int][]ELFRange {
	i := slices.IndexFunc(f.Sections, func(s *elf.Section) bool { return s.Name == ".eh_frame" })
	symtab := f.SectionByType(elf.SHT_SYMTAB)
	if i < 0 || symtab == nil || f.Machine != elf.EM_X86_64 || f.Class != elf.ELFCLASS64 {
		return nil
	}
	sec := f.Sections[i]
	relocs := sectionRelocations(f, i)
	if relocs == nil {
		return nil
	}
	syms, err := f.Symbols() // without the null symbol at index 0
	if err != nil {
		return nil
	}
	funcs := map[int][]ELFRange{}
	ok := eachFDE(f, sec, func(field int, enc byte, pointer []byte, size uint64) bool {
		r, ok := relocs[uint64(field)]
		// R_X86_64_PC32 fills a 4-byte pc-relative pointer, as GNU as and
		// clang write.
		if !ok || enc&0x70 != ehPCRel || len(pointer) != 4 {
			return false
		}
		n := uint64(elf.R_SYM64(r.Info))
		if elf.R_X86_64(elf.R_TYPE64(r.Info)) != elf.R_X86_64_PC32 || n == 0 || n > uint64(len(syms)) {
			return false
		}
		idx := int(syms[n-1].Section)
		if idx >= len(f.Sections) || f.Sections[idx].Flags&elf.SHF_EXECINSTR == 0 {
			return false
		}
		// The field is pc-relative, so the place cancels out: the start is the
		// symbol plus the addend. A negative one wraps and fails the bound.
		start, end := syms[n-1].Value+uint64(r.Addend), f.Sections[idx].Size
		if start > end || size > end-start {
			return false
		}
		funcs[idx] = append(funcs[idx], ELFRange{start, start + size})
		return true
	})
	if !ok {
		return nil
	}
	for _, list := range funcs {
		slices.SortFunc(list, compareStarts)
	}
	return funcs
}

// sectionRelocations returns the relocations that patch section i of a 64-bit
// object file, by the offset they apply to. It is nil when there are none, when
// they are too large to read or use another symbol table than .symtab, and when
// two apply to the same offset.
func sectionRelocations(f *elf.File, i int) map[uint64]elf.Rela64 {
	symtab := f.SectionByType(elf.SHT_SYMTAB)
	patchesIt := func(s *elf.Section) bool {
		return s.Type == elf.SHT_RELA && int(s.Info) == i //nolint:misspell // ELF's "relocation with addend"
	}
	j := slices.IndexFunc(f.Sections, patchesIt)
	if j < 0 || symtab == nil || slices.ContainsFunc(f.Sections[j+1:], patchesIt) || f.Sections[j].Size > relaMax ||
		int(f.Sections[j].Link) >= len(f.Sections) || f.Sections[f.Sections[j].Link] != symtab {
		return nil
	}
	data, err := f.Sections[j].Data()
	if err != nil {
		return nil
	}
	const entry = 24 // offset, info, addend
	relocs := make(map[uint64]elf.Rela64, len(data)/entry)
	for ; len(data) >= entry; data = data[entry:] {
		at := f.ByteOrder.Uint64(data)
		if _, twice := relocs[at]; twice {
			return nil
		}
		relocs[at] = elf.Rela64{Off: at, Info: f.ByteOrder.Uint64(data[8:]), Addend: int64(f.ByteOrder.Uint64(data[16:]))}
	}
	return relocs
}

func compareStarts(a, b ELFRange) int { return cmp.Compare(a.Start, b.Start) }

// eachFDE calls fde for every FDE of sec, with the offset of its start field,
// the pointer encoding of its CIE, that field's bytes and the size, when the FDE
// covers any code. It is false if the section or an entry is not as expected, or
// if fde returns false.
func eachFDE(f *elf.File, sec *elf.Section, fde func(field int, enc byte, pointer []byte, size uint64) bool) bool {
	if sec.Size > ehFrameMax {
		return false
	}
	data, err := sec.Data()
	if err != nil {
		return false
	}
	cies := map[int]byte{} // the pointer encoding of each CIE, by offset
	for off := 0; off+4 <= len(data); {
		length := int(f.ByteOrder.Uint32(data[off:]))
		if length == 0 {
			break // terminator
		}
		if length < 4 || length > len(data)-off-4 {
			return false
		}
		body := data[off+4 : off+4+length]
		if id := int(f.ByteOrder.Uint32(body)); id == 0 {
			enc, ok := ehCIE(body[4:], f.Class)
			if !ok {
				return false
			}
			cies[off] = enc
		} else {
			// id is the distance back from this field to the FDE's CIE.
			enc, ok := cies[off+4-id]
			width := ehWidth(enc, f.Class)
			if !ok || length < 4+2*width {
				return false
			}
			size := ehValue(f.ByteOrder, body[4+width:4+2*width], false)
			if size > 0 && !fde(off+8, enc, body[4:4+width], size) {
				return false
			}
		}
		off += 4 + length
	}
	return true
}

// ehPCRel is DW_EH_PE_pcrel: the pointer is relative to its own address.
const ehPCRel = 0x10

// ehWidth is the size in bytes of a pointer encoded as enc, 0 for a LEB128
// number or an unknown format.
func ehWidth(enc byte, class elf.Class) int {
	switch enc & 0x0f {
	case 0x00:
		if class == elf.ELFCLASS64 {
			return 8
		}
		return 4
	case 0x02, 0x0a:
		return 2
	case 0x03, 0x0b:
		return 4
	case 0x04, 0x0c:
		return 8
	}
	return 0
}

// ehValue reads all of b, whose length ehWidth gave.
func ehValue(order binary.ByteOrder, b []byte, signed bool) uint64 {
	var v uint64
	switch len(b) {
	case 2:
		v = uint64(order.Uint16(b))
	case 4:
		v = uint64(order.Uint32(b))
	case 8:
		v = order.Uint64(b)
	}
	if signed {
		shift := 64 - 8*len(b)
		v = uint64(int64(v<<shift) >> shift)
	}
	return v
}

// ehCIE returns the pointer encoding of the FDEs of the CIE starting at its
// version byte. It is false for one it cannot read: only absolute and PC-relative
// pointers of a fixed size, not indirect ones, are known.
func ehCIE(b []byte, class elf.Class) (enc byte, ok bool) {
	if len(b) < 2 || b[0] != 1 && b[0] != 3 {
		return 0, false
	}
	version := b[0]
	aug, b, ok := bytes.Cut(b[1:], []byte{0})
	if !ok || len(aug) > 0 && aug[0] != 'z' {
		return 0, false
	}
	if len(aug) == 0 { // no augmentation data: plain addresses
		return 0, true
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
	for _, c := range aug[1:] {
		switch c {
		case 'R':
			enc = next()
			if apply := enc & 0xf0; apply != 0 && apply != ehPCRel || ehWidth(enc, class) == 0 {
				return 0, false
			}
		case 'L':
			skip(1)
		case 'P': // personality routine: its encoding, then the pointer
			personality := next()
			if width := ehWidth(personality, class); width > 0 {
				skip(width)
			} else if personality&0x07 == 0x01 {
				leb()
			} else {
				return 0, false
			}
		case 'S', 'B': // flags without data
		default:
			return 0, false
		}
	}
	return enc, ok
}
