package toolchain

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Limits on one disassembly: a large binary prints hundreds of megabytes, and a
// hostile one must not hang the IDE or exhaust its memory.
const (
	disasmTimeout   = 20 * time.Second
	disasmMaxOutput = 32 << 20
	disasmMaxLine   = 64 << 10
)

// ErrNotELF reports a file that does not start with the ELF magic, so callers
// can tell "wrong kind of file" from a broken or unreadable binary.
var ErrNotELF = errors.New("not an ELF file")

// elf.Open reads the section name table itself: it would expand it to whatever
// size the file claims and copy every section's name out of it, so a file that
// abuses either is refused before it gets there.
var (
	errCompressedNames = errors.New("malformed ELF: compressed section name table")
	errLongNames       = errors.New("malformed ELF: section names too large")
)

// DisasmOptions selects what to decode. The zero value is the whole file in AT&T syntax.
type DisasmOptions struct {
	Syntax   string // "intel" or "att" ("" = "att"); ignored for non-x86 files
	Section  string // only this section; "" = all executable sections
	Start    uint64 // first address when HasStart
	HasStart bool
	// StartAnchored vouches that Start is an instruction start, for callers that
	// know it from a source Disassemble does not read.
	StartAnchored bool
	MaxOutput     int64 // cap on objdump output in bytes; 0 = 32 MiB
}

// Insn is one decoded instruction. Its strings are safe to display.
type Insn struct {
	Addr      uint64
	Size      uint8
	Section   int32  // index into Disassembly.Sections
	Label     string // ELF symbol at exactly Addr, "" otherwise
	Opcodes   string // "48 31 c0"
	Text      string // instruction without objdump's comment
	Target    uint64 // direct branch or call destination, when HasTarget
	HasTarget bool
	Ref       uint64 // address in objdump's "# addr" comment, when HasRef
	HasRef    bool
	Symbol    string // "<name+off>" operand or relocation symbol, without brackets
}

// Disassembly is a static listing of one file. It is immutable once returned, so
// it can be shared across goroutines without copying.
type Disassembly struct {
	Path, Syntax string
	Sections     []string
	Insns        []Insn // file order; addresses ascend within a section
	Truncated    bool   // the output cap was reached
	// Anchored reports that decoding began at a known instruction start. When
	// false, the first instructions may be misaligned garbage.
	Anchored bool

	xrefs []Xref // sorted by destination, then From
	rel   bool   // object file: the same address repeats between sections
}

// Find returns the instruction containing addr. When sections overlap it tries
// prefer first; pass -1 for no preference.
func (d *Disassembly) Find(addr uint64, prefer int32) (int, bool) {
	if prefer >= 0 {
		if i, ok := d.findIn(addr, prefer); ok {
			return i, true
		}
	}
	for s := range int32(len(d.Sections)) {
		if i, ok := d.findIn(addr, s); ok {
			return i, true
		}
	}
	return 0, false
}

// findIn binary-searches the contiguous run of instructions of one section.
func (d *Disassembly) findIn(addr uint64, section int32) (int, bool) {
	bySection := func(in Insn, s int32) int { return cmp.Compare(in.Section, s) }
	lo, _ := slices.BinarySearchFunc(d.Insns, section, bySection)
	hi, _ := slices.BinarySearchFunc(d.Insns, section+1, bySection)
	i, found := slices.BinarySearchFunc(d.Insns[lo:hi], addr, func(in Insn, a uint64) int { return cmp.Compare(in.Addr, a) })
	if !found {
		i-- // the instruction starting before addr
	}
	if i < 0 || addr-d.Insns[lo+i].Addr >= uint64(d.Insns[lo+i].Size) {
		return 0, false
	}
	return lo + i, true
}

var (
	insnAddrRe    = regexp.MustCompile(`^ *([0-9a-f]+):$`)
	headingRe     = regexp.MustCompile(`^([0-9a-f]+) <(.*)>:$`)
	commentRe     = regexp.MustCompile(`# (?:0x)?([0-9a-f]+)(?: |$)`)
	branchOperand = regexp.MustCompile(`^(?:0x)?([0-9a-f]+)(?: <.*>)?$`)
	addendRe      = regexp.MustCompile(`[+-]0x[0-9a-f]+$`)
)

// parseObjdump reads at most limit bytes of `objdump -d -w` output. isSymbol
// reports whether an ELF symbol called name is at exactly addr; headings it
// rejects are objdump's own inventions and give no label. When the limit is
// reached, truncated is true and the partial last line is dropped. It returns
// only errors from r.
func parseObjdump(r io.Reader, limit int64, isSymbol func(name string, addr uint64) bool) (sections []string, insns []Insn, truncated bool, err error) {
	capped := &io.LimitedReader{R: r, N: limit}
	br := bufio.NewReaderSize(capped, disasmMaxLine)
	var label string
	var labelAddr uint64
	huge := false // discarding the rest of an over-long line
	for {
		line, readErr := br.ReadSlice('\n')
		if errors.Is(readErr, bufio.ErrBufferFull) {
			huge = true
			continue
		}
		if readErr != nil && readErr != io.EOF {
			return sections, insns, false, readErr
		}
		if readErr == io.EOF && capped.N == 0 {
			// The cap is exhausted: anything left in r makes this a cut.
			if n, _ := io.ReadFull(r, make([]byte, 1)); n > 0 {
				return sections, insns, true, nil
			}
		}
		if huge {
			huge = false
		} else if s := string(bytes.TrimSuffix(line, []byte("\n"))); s != "" {
			if name, ok := strings.CutPrefix(s, "Disassembly of section "); ok {
				sections = append(sections, sanitize(strings.TrimSuffix(name, ":")))
				label = ""
			} else if m := headingRe.FindStringSubmatch(s); m != nil {
				label = ""
				if addr, err := strconv.ParseUint(m[1], 16, 64); err == nil && isSymbol(m[2], addr) {
					label, labelAddr = sanitize(m[2]), addr
				}
			} else if in, ok := parseInsn(s); ok && len(sections) > 0 {
				in.Section = int32(len(sections) - 1)
				if in.Addr == labelAddr {
					in.Label = label
				}
				label = ""
				insns = append(insns, in)
			}
		}
		if readErr == io.EOF {
			return sections, insns, false, nil
		}
	}
}

// parseInsn parses "  addr:\topcodes\ttext[\toff: R_TYPE\tsymbol]".
func parseInsn(line string) (Insn, bool) {
	fields := strings.Split(line, "\t")
	if len(fields) < 3 {
		return Insn{}, false
	}
	m := insnAddrRe.FindStringSubmatch(fields[0])
	if m == nil {
		return Insn{}, false
	}
	addr, err := strconv.ParseUint(m[1], 16, 64)
	if err != nil {
		return Insn{}, false
	}
	in := Insn{Addr: addr, Opcodes: strings.TrimSpace(fields[1])}
	// Non-x86 objdump groups bytes into words, so count digits, not fields.
	in.Size = uint8((len(in.Opcodes) - strings.Count(in.Opcodes, " ")) / 2)

	text := fields[2]
	if open, end := strings.IndexByte(text, '<'), strings.LastIndexByte(text, '>'); open >= 0 && end > open {
		in.Symbol = text[open+1 : end]
	}
	// Look for the comment before any symbol, whose name may contain "# 1".
	before, _, _ := strings.Cut(text, "<")
	if all := commentRe.FindAllStringSubmatchIndex(before, -1); all != nil {
		last := all[len(all)-1]
		if ref, err := strconv.ParseUint(before[last[2]:last[3]], 16, 64); err == nil {
			in.Ref, in.HasRef = ref, true
			text = text[:last[0]]
		}
	}
	text = strings.TrimRight(text, " ")
	in.Target, in.HasTarget = branchTarget(text)

	if len(fields) >= 5 { // a relocation: the encoded destination is a placeholder
		in.Target, in.HasTarget, in.Ref, in.HasRef = 0, false, 0, false
		in.Symbol = addendRe.ReplaceAllString(fields[4], "")
	}
	in.Opcodes, in.Text, in.Symbol = sanitize(in.Opcodes), sanitize(text), sanitize(in.Symbol)
	return in, true
}

// prefixes are the words objdump prints before a mnemonic.
var prefixes = []string{"notrack", "bnd", "data16", "rex.W", "addr32", "cs", "ds", "repz"}

// mnemonic splits an instruction into its mnemonic, past any prefixes, and the rest.
func mnemonic(text string) (string, string) {
	m, operand, _ := strings.Cut(text, " ")
	for slices.Contains(prefixes, m) {
		m, operand, _ = strings.Cut(strings.TrimLeft(operand, " "), " ")
	}
	return m, operand
}

// branchTarget returns the destination of a direct jump or call.
func branchTarget(text string) (uint64, bool) {
	op, operand := mnemonic(text)
	if !strings.HasPrefix(op, "j") && !strings.HasPrefix(op, "loop") &&
		op != "call" && op != "callq" && op != "xbegin" {
		return 0, false
	}
	m := branchOperand.FindStringSubmatch(strings.TrimSpace(operand))
	if m == nil {
		return 0, false
	}
	target, err := strconv.ParseUint(m[1], 16, 64)
	return target, err == nil
}

// sanitize keeps control and formatting characters from a binary's names out of
// the UI and the terminal.
func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '·'
		}
		return r
	}, s)
}

// IsELF reports whether path is a regular file starting with the ELF magic, even
// a malformed one. It is false if the file cannot be read. It never opens FIFOs
// or devices, which could block.
func IsELF(path string) bool {
	err := checkELF(path)
	return err == nil || errors.Is(err, errCompressedNames) || errors.Is(err, errLongNames)
}

func checkELF(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: not a regular file", sanitize(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // read-only
	magic := make([]byte, len(elf.ELFMAG))
	if _, err := io.ReadFull(f, magic); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	if string(magic) != elf.ELFMAG {
		return fmt.Errorf("%s: %w", sanitize(path), ErrNotELF)
	}
	if compressedNames(f) {
		return fmt.Errorf("%s: %w", sanitize(path), errCompressedNames)
	}
	if longSectionNames(f) {
		return fmt.Errorf("%s: %w", sanitize(path), errLongNames)
	}
	return nil
}

// namesMax bounds the bytes debug/elf copies out of one string table: every
// section or symbol gets its own copy of its name, however many share it.
const namesMax = 64 << 20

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
	names         int // index of the section name table
}

// readRawSections is false for headers it cannot read or that name no section
// name table: those are left for elf.Open to reject.
func readRawSections(r io.ReaderAt) (t rawSections, ok bool) {
	var h [64]byte
	n, _ := r.ReadAt(h[:], 0) // an ELF32 header is shorter
	t = rawSections{r: r, order: binary.LittleEndian, wide: elf.Class(h[elf.EI_CLASS]) == elf.ELFCLASS64}
	if elf.Data(h[elf.EI_DATA]) == elf.ELFDATA2MSB {
		t.order = binary.BigEndian
	}
	var linkAt, sizeAt int
	if t.wide {
		if n < 64 {
			return t, false
		}
		t.shoff = int64(t.order.Uint64(h[0x28:]))
		t.entsize, t.count, t.names = int(t.order.Uint16(h[0x3a:])), uint64(t.order.Uint16(h[0x3c:])), int(t.order.Uint16(h[0x3e:]))
		t.size, linkAt, sizeAt = 64, 0x28, 0x20
	} else {
		if n < 52 {
			return t, false
		}
		t.shoff = int64(t.order.Uint32(h[0x20:]))
		t.entsize, t.count, t.names = int(t.order.Uint16(h[0x2e:])), uint64(t.order.Uint16(h[0x30:])), int(t.order.Uint16(h[0x32:]))
		t.size, linkAt, sizeAt = 40, 0x18, 0x14
	}
	if t.shoff <= 0 || t.names == int(elf.SHN_UNDEF) {
		return t, false
	}
	if t.count == 0 || t.names == int(elf.SHN_XINDEX) { // the real values are in section 0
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
	}
	return t, t.names != int(elf.SHN_UNDEF)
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
func compressedNames(r io.ReaderAt) bool {
	t, ok := readRawSections(r)
	if !ok {
		return false
	}
	names := t.header(t.names)
	return names != nil && elf.SectionFlag(t.word(names[8:]))&elf.SHF_COMPRESSED != 0
}

// longSectionNames reports whether elf.Open would copy more than namesMax bytes
// of section names. The table must not be compressed.
func longSectionNames(r io.ReaderAt) bool {
	t, ok := readRawSections(r)
	if !ok || t.entsize < t.size { // a smaller entry never ends the loop below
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
	// What the file does not hold, elf.Open rejects.
	table, _ := io.ReadAll(io.NewSectionReader(r, int64(t.word(names[offAt:])), int64(t.word(names[sizeAt:]))))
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

// longSymbolNames reports whether reading the symbol table s would copy more
// than namesMax bytes of names.
func longSymbolNames(f *elf.File, s *elf.Section) bool {
	if int64(s.Link) >= int64(len(f.Sections)) {
		return false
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

// openELF is elf.Open made safe for a file that is not the IDE's own. Sections
// that may expand or whose reading would allocate without bound are made empty,
// so that no later call reads them: by type they are no longer found, and their
// data is an error. A parser panic is returned as an error. It does not cover
// the section names, which elf.Open reads itself: call checkELF first.
func openELF(path string) (f *elf.File, err error) {
	defer func() {
		if p := recover(); p != nil {
			f, err = nil, fmt.Errorf("malformed ELF: %v", p)
		}
	}()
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
			// share one long chain. This package reads no versions.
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

// Disassemble decodes an ELF file with objdump without running it. Files without
// section headers are decoded one executable segment at a time, as sections
// named "segment N". It returns ErrNotELF for other files, ctx's error when
// cancelled, and an error naming the machine for an architecture objdump cannot
// decode. Reaching the output cap is not an error: see Disassembly.Truncated.
func Disassemble(ctx context.Context, path string, opts DisasmOptions) (*Disassembly, error) {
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

	objdump, err := exec.LookPath("objdump")
	if err != nil {
		return nil, errors.New("objdump not found: install binutils")
	}

	d := &Disassembly{Path: path, Syntax: "att"}
	if opts.Syntax == "intel" {
		d.Syntax = "intel"
	}
	syms := elfSymbols(f)
	d.Anchored = !opts.HasStart || opts.StartAnchored || isAnchor(f, syms, opts.Start)

	ctx, cancel := context.WithTimeout(ctx, disasmTimeout)
	defer cancel()
	run := disasmRun{objdump: objdump, path: path, machine: f.Machine, left: cmp.Or(opts.MaxOutput, disasmMaxOutput)}
	if f.Machine == elf.EM_X86_64 || f.Machine == elf.EM_386 {
		run.syntax = []string{"-M", d.Syntax}
	}

	if len(f.Sections) == 0 {
		err = run.segments(ctx, f, opts, d)
	} else {
		err = run.sections(ctx, f, syms, opts, d)
	}
	if err != nil {
		return nil, err
	}
	d.buildXrefs(f.Type == elf.ET_REL)
	return d, nil
}

// sectionNames returns every section's name made safe to show, once: many
// symbols share a section, and each copy of a long name would add up.
func sectionNames(f *elf.File) []string {
	names := make([]string, len(f.Sections))
	for i, s := range f.Sections {
		names[i] = sanitize(s.Name)
	}
	return names
}

// elfSymbols returns the defined symbols of .symtab and .dynsym. Either table
// may be missing or corrupt, which only costs labels.
func elfSymbols(f *elf.File) []elf.Symbol {
	static, _ := f.Symbols()
	dynamic, _ := f.DynamicSymbols()
	return slices.DeleteFunc(append(static, dynamic...), func(s elf.Symbol) bool {
		return s.Section == elf.SHN_UNDEF || s.Name == "" || elf.ST_TYPE(s.Info) == elf.STT_FILE
	})
}

func isAnchor(f *elf.File, syms []elf.Symbol, addr uint64) bool {
	return f.Entry != 0 && addr == f.Entry ||
		slices.ContainsFunc(f.Sections, func(s *elf.Section) bool { return s.Flags&elf.SHF_ALLOC != 0 && s.Addr == addr }) ||
		slices.ContainsFunc(f.Progs, func(p *elf.Prog) bool { return p.Type == elf.PT_LOAD && p.Flags&elf.PF_X != 0 && p.Vaddr == addr }) ||
		slices.ContainsFunc(syms, func(s elf.Symbol) bool { return s.Value == addr })
}

// disasmRun is one Disassemble call's objdump settings and remaining output budget.
type disasmRun struct {
	objdump, path string
	machine       elf.Machine
	syntax        []string
	left          int64
}

// sections disassembles a file through its section headers.
func (r *disasmRun) sections(ctx context.Context, f *elf.File, syms []elf.Symbol, opts DisasmOptions, d *Disassembly) error {
	type symbol struct {
		name string
		addr uint64
	}
	// For object files, where every section starts at 0, inSection also pins
	// each symbol to its section.
	type placed struct {
		symbol
		section string
	}
	known := make(map[symbol]bool, len(syms))
	inSection := make(map[placed]bool)
	names := sectionNames(f)
	for _, s := range syms {
		known[symbol{s.Name, s.Value}] = true
		if f.Type == elf.ET_REL && int(s.Section) < len(names) {
			inSection[placed{symbol{sanitize(s.Name), s.Value}, names[s.Section]}] = true
		}
	}

	args := []string{"-d", "-w", "-z"}
	if f.Type == elf.ET_REL {
		args = append(args, "-r")
	}
	if opts.Section != "" {
		args = append(args, "-j", opts.Section)
	}
	if opts.HasStart {
		args = append(args, fmt.Sprintf("--start-address=0x%x", opts.Start))
	}
	var err error
	d.Sections, d.Insns, d.Truncated, err = r.objdumpRun(ctx, args, func(name string, addr uint64) bool {
		if known[symbol{name, addr}] {
			return true
		}
		// objdump adds the version to dynamic symbols: "f@@V1", "g@@Base".
		base, version, versioned := strings.Cut(name, "@")
		return versioned && version != "plt" && known[symbol{base, addr}]
	})
	if f.Type == elf.ET_REL {
		for i := range d.Insns {
			in := &d.Insns[i]
			if in.Label != "" && !inSection[placed{symbol{in.Label, in.Addr}, d.Sections[in.Section]}] {
				in.Label = ""
			}
		}
	}
	return err
}

// segments disassembles the executable PT_LOAD segments of a file that has no
// section headers, where `objdump -d` prints nothing and still exits 0.
func (r *disasmRun) segments(ctx context.Context, f *elf.File, opts DisasmOptions, d *Disassembly) error {
	var arch string
	switch f.Machine {
	case elf.EM_X86_64:
		arch = "i386:x86-64"
	case elf.EM_386:
		arch = "i386"
	default:
		return fmt.Errorf("cannot disassemble %s without section headers", f.Machine)
	}
	n := -1
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD || p.Flags&elf.PF_X == 0 {
			continue
		}
		n++
		name := fmt.Sprintf("segment %d", n)
		start, stop := p.Vaddr, p.Vaddr+p.Filesz
		if opts.HasStart {
			start = max(start, opts.Start)
		}
		if start >= stop || opts.Section != "" && opts.Section != name {
			continue
		}
		args := []string{
			"-D", "-b", "binary", "-m", arch, "-w", "-z",
			fmt.Sprintf("--adjust-vma=0x%x", p.Vaddr-p.Off),
			fmt.Sprintf("--start-address=0x%x", start),
			fmt.Sprintf("--stop-address=0x%x", stop),
		}
		_, insns, truncated, err := r.objdumpRun(ctx, args, func(string, uint64) bool { return false })
		if err != nil {
			return err
		}
		for i := range insns {
			insns[i].Section = int32(len(d.Sections))
		}
		d.Sections = append(d.Sections, name)
		d.Insns = append(d.Insns, insns...)
		if truncated {
			d.Truncated = true
			break
		}
	}
	return nil
}

// objdumpRun runs objdump once on r.path and parses its output, charging it to
// the remaining budget. Reaching the budget kills objdump and is not an error.
func (r *disasmRun) objdumpRun(ctx context.Context, args []string, isSymbol func(string, uint64) bool) ([]string, []Insn, bool, error) {
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	args = append(append(args, r.syntax...), "--", r.path)
	cmd := exec.CommandContext(runCtx, r.objdump, args...)
	// English headings for the parser; no debuginfod, so opening a file never
	// contacts the network.
	cmd.Env = append(os.Environ(), "LC_ALL=C", "DEBUGINFOD_URLS=")
	cmd.WaitDelay = time.Second
	var stderr headBuffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, false, fmt.Errorf("starting objdump: %w", cmp.Or(ctx.Err(), err))
	}
	out := &countingReader{r: stdout}
	sections, insns, truncated, readErr := parseObjdump(out, r.left, isSymbol)
	r.left = max(r.left-out.n, 0)
	if truncated || readErr != nil {
		stop()
	}
	waitErr := cmd.Wait()
	switch {
	case ctx.Err() != nil:
		return nil, nil, false, fmt.Errorf("objdump: %w", ctx.Err())
	case truncated:
		return sections, insns, true, nil
	case readErr != nil:
		return nil, nil, false, fmt.Errorf("reading objdump output: %w", readErr)
	case waitErr != nil:
		msg, _, _ := strings.Cut(strings.TrimSpace(string(stderr.b)), "\n")
		if r.machine != elf.EM_X86_64 && r.machine != elf.EM_386 {
			msg += " (" + r.machine.String() + ")"
		}
		return nil, nil, false, fmt.Errorf("objdump: %s: %w", sanitize(msg), waitErr)
	}
	return sections, insns, false, nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// headBuffer keeps the start of a stream and discards the rest: only objdump's
// first error line is reported, however many warnings a broken file causes.
type headBuffer struct{ b []byte }

func (h *headBuffer) Write(p []byte) (int, error) {
	h.b = append(h.b, p[:min(len(p), 4096-len(h.b))]...)
	return len(p), nil
}
