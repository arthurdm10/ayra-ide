package toolchain

import (
	"debug/elf"

	"golang.org/x/arch/x86/x86asm"
)

// In an x86-64 object file, a switch table's address in the code and its entries
// are left to relocations. A place in one of its sections is then one number, its
// address: the section header index above objectOffsetBits, the offset below.
// Zero in the index is no section, so no plain offset is taken for such a place.
const objectOffsetBits = 40

// objectRelocs keeps what was read of an object file's relocations.
type objectRelocs struct {
	symbols  []elf.Symbol
	sections map[int]map[uint64]elf.Rela64 // by header index of the section they patch
}

// relocationsIn returns the relocations of the section with header index i in an
// x86-64 object file, nil for any other file and for a section with an address,
// where listed addresses would not be the offsets relocations give.
func (b *cfgBuilder) relocationsIn(i int) map[uint64]elf.Rela64 {
	if m, ok := b.obj.sections[i]; ok || b.info.Type != "REL" || i <= 0 {
		return m
	}
	f, ok := b.elfFile()
	if !ok || f.Machine != elf.EM_X86_64 || f.Class != elf.ELFCLASS64 || i >= len(f.Sections) || f.Sections[i].Addr != 0 {
		return nil
	}
	if b.obj.sections == nil {
		b.obj.sections = map[int]map[uint64]elf.Rela64{}
		b.obj.symbols, _ = f.Symbols() // damaged or absent: nothing resolves
	}
	m := sectionRelocations(f, i)
	b.obj.sections[i] = m
	return m
}

// relocationTarget returns the section header index of the symbol r names, and
// the symbol's offset in it plus the addend. A weak symbol may be replaced by
// another definition, so it names nothing.
func (b *cfgBuilder) relocationTarget(r elf.Rela64) (int, uint64, bool) {
	n := elf.R_SYM64(r.Info)
	if n == 0 || uint64(n) > uint64(len(b.obj.symbols)) {
		return 0, 0, false
	}
	s := b.obj.symbols[n-1] // Symbols leaves out the null symbol
	if s.Section == elf.SHN_UNDEF || s.Section >= elf.SHN_LORESERVE || int(s.Section) >= len(b.file.Sections) ||
		elf.ST_BIND(s.Info) == elf.STB_WEAK {
		return 0, 0, false
	}
	return int(s.Section), s.Value + uint64(r.Addend), true
}

// patches returns the relocations inside instruction i of an object file, in
// order. The bytes they fill hold placeholders.
func (b *cfgBuilder) patches(i int) []elf.Rela64 {
	in := &b.d.Insns[i]
	m := b.relocationsIn(b.d.Header(in.Section))
	if len(m) == 0 {
		return nil
	}
	var out []elf.Rela64
	for off := in.Addr; off < in.Addr+uint64(in.Size); off++ {
		if r, ok := m[off]; ok {
			out = append(out, r)
		}
	}
	return out
}

// dataPlace returns the address that relocation r of instruction i makes the
// instruction name.
func (b *cfgBuilder) dataPlace(i int, r elf.Rela64) (uint64, bool) {
	var past uint64 // from the patched bytes to what rip holds
	switch elf.R_X86_64(elf.R_TYPE64(r.Info)) {
	case elf.R_X86_64_PC32:
		past = b.d.Insns[i].Addr + uint64(b.d.Insns[i].Size) - r.Off
	case elf.R_X86_64_32, elf.R_X86_64_32S, elf.R_X86_64_64:
	default:
		return 0, false
	}
	section, off, ok := b.relocationTarget(r)
	off += past
	if !ok || off >= b.file.Sections[section].Size || off >= 1<<objectOffsetBits {
		return 0, false
	}
	return uint64(section)<<objectOffsetBits | off, true
}

// ref is the address instruction i names: the one objdump gives, or in an object
// file the one its relocation does, when it has exactly one.
func (b *cfgBuilder) ref(i int) (uint64, bool) {
	if b.info.Type != "REL" {
		return b.d.Insns[i].Ref, b.d.Insns[i].HasRef
	}
	p := b.patches(i)
	if len(p) != 1 {
		return 0, false
	}
	return b.dataPlace(i, p[0])
}

// relocatedTable reads the n entries of size bytes at table in an object file.
// An entry in the section with header index code is returned as its offset
// there, one in another section as a place (see objectOffsetBits). It is false
// unless every entry is relocated, in the way compilers do it, to a place that
// is in code or inside the other section.
func (b *cfgBuilder) relocatedTable(code int, table uint64, n, size int) ([]uint64, bool) {
	section, off := int(table>>objectOffsetBits), table&(1<<objectOffsetBits-1)
	m := b.relocationsIn(section)
	if m == nil {
		return nil, false
	}
	s := b.file.Sections[section]
	if s.Type != elf.SHT_PROGBITS || s.Flags&(elf.SHF_ALLOC|elf.SHF_WRITE|elf.SHF_EXECINSTR) != elf.SHF_ALLOC ||
		off > s.Size || s.Size-off < uint64(n*size) {
		return nil, false
	}
	want := elf.R_X86_64_64
	if size == 4 {
		want = elf.R_X86_64_PC32
	}
	out := make([]uint64, n)
	for k := range out {
		at := uint64(k * size)
		r, ok := m[off+at]
		if !ok || elf.R_X86_64(elf.R_TYPE64(r.Info)) != want {
			return nil, false
		}
		to, addr, ok := b.relocationTarget(r)
		if !ok {
			return nil, false
		}
		// An entry relative to its table is relocated against its own place.
		if size == 4 {
			addr -= at
		}
		if to != code {
			if addr >= b.file.Sections[to].Size || addr >= 1<<objectOffsetBits {
				return nil, false
			}
			addr |= uint64(to) << objectOffsetBits
		}
		out[k] = addr
	}
	return out, true
}

// objectColdPart returns the name of the .cold part of the function at fn, in the
// section with header index code, when place is inside that part. It is false
// for any other place, and when the object has several functions of that name,
// as a partial link can leave it, so that the part cannot be told.
func (b *cfgBuilder) objectColdPart(code int, fn ELFRange, place uint64) (string, bool) {
	section, off := int(place>>objectOffsetBits), place&(1<<objectOffsetBits-1)
	isFunc := func(s elf.Symbol) bool { return elf.ST_TYPE(s.Info) == elf.STT_FUNC }
	for _, f := range b.obj.symbols {
		if !isFunc(f) || int(f.Section) != code || f.Value != fn.Start || f.Name == "" {
			continue
		}
		name, found, inside := f.Name+".cold", 0, false
		for _, c := range b.obj.symbols {
			if isFunc(c) && c.Name == name {
				found++
				inside = int(c.Section) == section && off >= c.Value && off-c.Value < c.Size
			}
		}
		if found == 1 && inside {
			return sanitize(name), true
		}
	}
	return "", false
}

// dispRelocated reports a memory operand whose displacement is a placeholder.
func (b *cfgBuilder) dispRelocated(i int, m x86asm.Mem) bool {
	return m.Base != x86asm.RIP && len(b.patches(i)) > 0
}
