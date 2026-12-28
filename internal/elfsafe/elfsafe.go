// Package elfsafe opens ELF files that may be hostile without letting
// debug/elf allocate far more than the file can justify. It is shared by the
// static readers and the debugger, and imports only the standard library.
package elfsafe

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// elf.Open reads the headers and the section name table itself: it would expand
// that table to whatever size the file claims and copy every section's name out
// of it, so a file that abuses any of them is refused before it gets there.
var (
	// ErrCompressedNames reports a section name table marked as compressed.
	ErrCompressedNames = errors.New("malformed ELF: compressed section name table")
	// ErrLongNames reports section names too large to read.
	ErrLongNames = errors.New("malformed ELF: section names too large")
	// ErrTooManyHeaders reports more section or program headers than any real
	// file has.
	ErrTooManyHeaders = errors.New("malformed ELF: too many headers")
)

// CheckHeaders returns ErrTooManyHeaders, ErrCompressedNames or ErrLongNames for
// a file whose headers or section names elf.Open must not read. Headers it cannot
// read pass: elf.Open rejects those itself.
func CheckHeaders(r io.ReaderAt) error {
	t, ok := readRawSections(r)
	switch {
	case !ok:
		return nil
	case t.count > headersMax || t.segments > headersMax:
		return ErrTooManyHeaders
	case t.names == int(elf.SHN_UNDEF): // no name table to read
		return nil
	case t.compressedNames():
		return ErrCompressedNames
	case t.longNames():
		return ErrLongNames
	}
	return nil
}

func checkFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // read-only
	return CheckHeaders(f)
}

// namesMax bounds the bytes debug/elf copies out of one string table: every
// section or symbol gets its own copy of its name, however many share it.
const namesMax = 64 << 20

// headersMax bounds a count taken from section 0, which holds the real one when
// it does not fit the ELF header: a sparse file can back any number of headers.
const headersMax = 1 << 20

// nameLen is what debug/elf scans, and at most copies, for the name at off.
func nameLen(table []byte, off uint32) int {
	if uint64(off) >= uint64(len(table)) {
		return 0
	}
	if n := bytes.IndexByte(table[off:], 0); n >= 0 {
		return n
	}
	return len(table) - int(off)
}

// rawSections is the section header table read without debug/elf, to judge a
// file before elf.Open parses it.
type rawSections struct {
	r             io.ReaderAt
	order         binary.ByteOrder
	wide          bool
	shoff         int64
	entsize, size int
	count         uint64
	segments      uint64
	names         int // index of the section name table
}

// readRawSections is false for headers it cannot read, which are left for
// elf.Open to reject, and for a file without sections.
func readRawSections(r io.ReaderAt) (t rawSections, ok bool) {
	var h [64]byte
	n, _ := r.ReadAt(h[:], 0) // an ELF32 header is shorter
	t = rawSections{r: r, order: binary.LittleEndian, wide: elf.Class(h[elf.EI_CLASS]) == elf.ELFCLASS64}
	if elf.Data(h[elf.EI_DATA]) == elf.ELFDATA2MSB {
		t.order = binary.BigEndian
	}
	var linkAt, sizeAt, infoAt int
	if t.wide {
		if n < 64 {
			return t, false
		}
		t.shoff = int64(t.order.Uint64(h[0x28:]))
		t.entsize, t.count, t.names = int(t.order.Uint16(h[0x3a:])), uint64(t.order.Uint16(h[0x3c:])), int(t.order.Uint16(h[0x3e:]))
		t.segments = uint64(t.order.Uint16(h[0x38:]))
		t.size, linkAt, sizeAt, infoAt = 64, 0x28, 0x20, 0x2c
	} else {
		if n < 52 {
			return t, false
		}
		t.shoff = int64(t.order.Uint32(h[0x20:]))
		t.entsize, t.count, t.names = int(t.order.Uint16(h[0x2e:])), uint64(t.order.Uint16(h[0x30:])), int(t.order.Uint16(h[0x32:]))
		t.segments = uint64(t.order.Uint16(h[0x2c:]))
		t.size, linkAt, sizeAt, infoAt = 40, 0x18, 0x14, 0x1c
	}
	if t.shoff <= 0 {
		return t, false
	}
	const manySegments = 0xffff                                                       // PN_XNUM
	if t.count == 0 || t.names == int(elf.SHN_XINDEX) || t.segments == manySegments { // the real values are in section 0
		first := t.header(0)
		if first == nil {
			return t, false
		}
		if t.count == 0 {
			t.count = t.word(first[sizeAt:])
		}
		if t.names == int(elf.SHN_XINDEX) {
			t.names = int(t.order.Uint32(first[linkAt:]))
		}
		if t.segments == manySegments {
			t.segments = uint64(t.order.Uint32(first[infoAt:]))
		}
	}
	return t, true
}

func (t rawSections) header(i int) []byte {
	b := make([]byte, t.size)
	if _, err := t.r.ReadAt(b, t.shoff+int64(i)*int64(t.entsize)); err != nil {
		return nil
	}
	return b
}

// word reads an address-sized field.
func (t rawSections) word(b []byte) uint64 {
	if t.wide {
		return t.order.Uint64(b)
	}
	return uint64(t.order.Uint32(b))
}

// compressedNames reports whether the section name table's header has
// SHF_COMPRESSED.
func (t rawSections) compressedNames() bool {
	names := t.header(t.names)
	return names != nil && elf.SectionFlag(t.word(names[8:]))&elf.SHF_COMPRESSED != 0
}

// longNames reports whether elf.Open would read a name table, or copy
// section names, of more than namesMax bytes. The table must not be compressed.
func (t rawSections) longNames() bool {
	if t.entsize < t.size { // a smaller entry never ends the loop below
		return false
	}
	names := t.header(t.names)
	if names == nil {
		return false
	}
	offAt, sizeAt := 0x10, 0x14
	if t.wide {
		offAt, sizeAt = 0x18, 0x20
	}
	off, size := int64(t.word(names[offAt:])), int64(t.word(names[sizeAt:]))
	// A sparse file can really hold a table of any size, and elf.Open would read
	// all of it.
	if size > namesMax {
		if n, _ := t.r.ReadAt(make([]byte, 1), off+namesMax); n == 1 {
			return true
		}
	}
	// What the file does not hold, elf.Open rejects.
	table, _ := io.ReadAll(io.NewSectionReader(t.r, off, size))
	total := 0
	for i := uint64(0); i < t.count && total <= namesMax; i++ {
		h := t.header(int(i))
		if h == nil {
			break
		}
		total += nameLen(table, t.order.Uint32(h))
	}
	return total > namesMax
}

// longSymbolNames reports whether reading the symbol table s would read a table
// of more than namesMax bytes, or copy more than that of names.
func longSymbolNames(f *elf.File, s *elf.Section) bool {
	if int64(s.Link) >= int64(len(f.Sections)) {
		return false
	}
	// Checked before reading: a sparse file can back tables of any size.
	if s.Size > namesMax || f.Sections[s.Link].Size > namesMax {
		return true
	}
	syms, err := s.Data()
	if err != nil {
		return false
	}
	table, err := f.Sections[s.Link].Data()
	if err != nil {
		return false
	}
	size := elf.Sym32Size
	if f.Class == elf.ELFCLASS64 {
		size = elf.Sym64Size
	}
	total := 0
	for ; len(syms) >= size && total <= namesMax; syms = syms[size:] {
		total += nameLen(table, f.ByteOrder.Uint32(syms))
	}
	return total > namesMax
}

// mayExpand reports whether debug/elf would decompress s when reading it, to
// whatever size the file claims. No symbol, string, version, dynamic, relocation
// or unwind section is ever really compressed.
func mayExpand(s *elf.Section) bool {
	return s.Flags&elf.SHF_COMPRESSED != 0 || strings.HasPrefix(s.Name, ".zdebug")
}

// Open is elf.Open made safe for a file that is not the IDE's own. A file that
// CheckHeaders refuses is an error. Sections that may expand or whose reading
// would allocate without bound (compressed sections, the GNU version index and
// symbol tables with more than 64 MiB of symbols or names) are made empty, so that no
// later call reads them: by type they are no longer found, and their data is an
// error. A parser panic is returned as an error, but only during Open: calls on
// the returned file can still panic.
func Open(path string) (f *elf.File, err error) {
	defer func() {
		if p := recover(); p != nil {
			f, err = nil, fmt.Errorf("malformed ELF: %v", p)
		}
	}()
	if err := checkFile(path); err != nil {
		return nil, err
	}
	if f, err = elf.Open(path); err != nil {
		return nil, err
	}
	for _, s := range f.Sections {
		if mayExpand(s) {
			s.Type = elf.SHT_NOBITS
		}
	}
	seen := map[elf.SectionType]bool{}
	for _, s := range f.Sections {
		switch typ := s.Type; typ {
		case elf.SHT_GNU_VERSYM:
			// Without it debug/elf skips the version tables, whose entries can
			// share one long chain. No caller reads versions.
			s.Type = elf.SHT_NOBITS
		case elf.SHT_SYMTAB, elf.SHT_DYNSYM:
			// Only the first of each is ever read, so only it is measured.
			if seen[typ] || longSymbolNames(f, s) {
				s.Type = elf.SHT_NOBITS
			}
			seen[typ] = true
		}
	}
	return f, nil
}
