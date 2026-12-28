package toolchain

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"debug/elf"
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
	"sync"
	"time"
	"unicode"

	"github.com/arthurdm10/ayra-ide/internal/elfsafe"
)

// Limits on one disassembly: a large binary prints hundreds of megabytes, and a
// hostile one must not hang the IDE or exhaust its memory.
const (
	disasmTimeout   = 20 * time.Second * raceSlowdown
	disasmMaxOutput = 32 << 20
	disasmMaxLine   = 64 << 10
)

// ErrNotELF reports a file that does not start with the ELF magic, so callers
// can tell "wrong kind of file" from a broken or unreadable binary.
var ErrNotELF = errors.New("not an ELF file")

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
	Ref       uint64 // address in objdump's comment, as "# addr", when HasRef
	HasRef    bool
	Symbol    string // "<name+off>" operand or relocation symbol, without brackets
	Symbol2   string // symbol of a second relocation, as in "movl $msg, buf(%rip)"
}

// Disassembly is a static listing of one file. It is immutable once returned, so
// it can be shared across goroutines without copying.
type Disassembly struct {
	Path, Syntax string
	Sections     []string
	// Headers holds the section header index of each of Sections, since names
	// may repeat; 0 where there is none or it is not known.
	Headers   []int
	Insns     []Insn // file order; addresses ascend within a section
	Truncated bool   // the output cap was reached
	// Anchored reports that decoding began at a known instruction start. When
	// false, the first instructions may be misaligned garbage.
	Anchored bool

	xrefs []Xref         // sorted by destination, then From
	stubs map[string]int // import to the first branch to its PLT stub
	rel   bool           // object file: the same address repeats between sections

	// immediates is what takenByImmediate found, once for all graphs.
	immediatesOnce sync.Once
	immediates     map[int]bool
}

// Header returns the section header index of Sections[section], 0 if unknown.
func (d *Disassembly) Header(section int32) int {
	if section < 0 || int(section) >= len(d.Headers) {
		return 0
	}
	return d.Headers[section]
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
	notedAddrRe   = regexp.MustCompile(`^ \(?([0-9a-f]+) <`)
	relocRe       = regexp.MustCompile(`^[0-9a-f]+: \S+$`)
	addendRe      = regexp.MustCompile(`[+-]0x[0-9a-f]+$`)
)

// parseObjdump reads at most limit bytes of `objdump -d -w` output for machine. isSymbol
// reports whether an ELF symbol called name is at exactly addr; headings it
// rejects are objdump's own inventions and give no label. When the limit is
// reached, truncated is true and the partial last line is dropped. It returns
// only errors from r.
func parseObjdump(r io.Reader, limit int64, machine elf.Machine, isSymbol func(name string, addr uint64) bool) (sections []string, insns []Insn, truncated bool, err error) {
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
			} else if in, ok := parseInsn(s, machine); ok && len(sections) > 0 {
				in.Section = int32(len(sections) - 1)
				if in.Addr == labelAddr {
					in.Label = label
				}
				label = ""
				insns = append(insns, in)
			} else if len(insns) > 0 {
				addReloc(s, &insns[len(insns)-1], machine)
			}
		}
		if readErr == io.EOF {
			return sections, insns, false, nil
		}
	}
}

// parseInsn parses "  addr:\topcodes\ttext[\toff: R_TYPE\tsymbol]". Outside x86
// the text has tabs of its own, around the operands and the comment.
func parseInsn(line string, machine elf.Machine) (Insn, bool) {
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

	fields = fields[2:]
	reloc := slices.IndexFunc(fields, relocRe.MatchString)
	if reloc < 0 {
		reloc = len(fields)
	}
	text := strings.Join(fields[:reloc], " ")
	if open, end := strings.IndexByte(text, '<'), strings.LastIndexByte(text, '>'); open >= 0 && end > open {
		in.Symbol = text[open+1 : end]
	}
	text, in.Ref, in.HasRef = cutComment(text, machine)
	if isX86(machine) {
		in.Target, in.HasTarget = branchTarget(text)
	}

	if reloc < len(fields) { // the encoded destination is a placeholder
		in.Target, in.HasTarget, in.Ref, in.HasRef = 0, false, 0, false
		in.Symbol = relocSymbol(fields[reloc:], &in, machine)
	}
	in.Opcodes, in.Text, in.Symbol = sanitize(in.Opcodes), sanitize(text), sanitize(in.Symbol)
	return in, true
}

func isX86(machine elf.Machine) bool { return machine == elf.EM_X86_64 || machine == elf.EM_386 }

// cutComment removes objdump's comment from an instruction and returns the
// address it notes, if any. A symbol's name may look like a comment, so none is
// looked for inside the angle brackets.
func cutComment(text string, machine elf.Machine) (insn string, ref uint64, hasRef bool) {
	before, _, _ := strings.Cut(text, "<")
	var marker string
	switch machine {
	case elf.EM_AARCH64:
		marker = "//"
	case elf.EM_ARM:
		marker = "@"
		if !strings.Contains(before, marker) {
			marker = ";" // older binutils
		}
	default:
		if all := commentRe.FindAllStringSubmatchIndex(before, -1); all != nil {
			last := all[len(all)-1]
			if ref, err := strconv.ParseUint(before[last[2]:last[3]], 16, 64); err == nil {
				return strings.TrimRight(text[:last[0]], " "), ref, true
			}
		}
		return strings.TrimRight(text, " "), 0, false
	}
	at := strings.Index(before, marker)
	if at < 0 { // "b.cs 0 <f>  // b.hs"
		end := strings.LastIndexByte(text, '>') + 1
		if at = strings.Index(text[end:], marker); at < 0 {
			return strings.TrimRight(text, " "), 0, false
		}
		at += end
	}
	// A number alone, as in "// #9029" or "@ 0xfa0", is an operand's value.
	if m := notedAddrRe.FindStringSubmatch(text[at+len(marker):]); m != nil {
		var err error
		ref, err = strconv.ParseUint(m[1], 16, 64)
		hasRef = err == nil
	}
	return strings.TrimRight(text[:at], " "), ref, hasRef
}

// relocSymbol is what the relocation in fields ("off: R_TYPE", "symbol+addend")
// makes in refer to. On x86-64 that is "symbol+offset", without a zero offset:
// the addend of a PC-relative field also holds the distance from the field to
// the next instruction. Elsewhere it is the symbol alone.
func relocSymbol(fields []string, in *Insn, machine elf.Machine) string {
	if len(fields) < 2 {
		return ""
	}
	at := addendRe.FindStringIndex(fields[1])
	name, addend := fields[1], int64(0)
	if at != nil {
		var err error
		if addend, err = strconv.ParseInt(name[at[0]:], 0, 64); err != nil {
			addend = 0
		}
		name = name[:at[0]]
	}
	if machine != elf.EM_X86_64 {
		return name
	}
	off, typ, _ := strings.Cut(fields[0], ": ")
	if slices.ContainsFunc(pcRelative, func(s string) bool { return strings.Contains(typ, s) }) {
		field, err := strconv.ParseUint(off, 16, 64)
		if err != nil {
			return name
		}
		addend += int64(in.Addr + uint64(in.Size) - field)
	}
	if addend == 0 {
		return name
	}
	return fmt.Sprintf("%s%+#x", name, addend)
}

// pcRelative marks the names of the x86-64 relocations relative to their own
// address.
var pcRelative = []string{"PC", "PLT32", "GOTTPOFF", "TLSGD", "TLSLD"}

// addReloc records the second relocation of in, which objdump prints on a line
// of its own: "\toff: R_TYPE\tsymbol".
func addReloc(line string, in *Insn, machine elf.Machine) {
	fields := strings.Split(line, "\t")
	if len(fields) < 3 || fields[0] != "" || !relocRe.MatchString(fields[1]) || in.Symbol2 != "" {
		return
	}
	off, _, _ := strings.Cut(fields[1], ":")
	// The line of its instruction may have been too long to read.
	if at, err := strconv.ParseUint(off, 16, 64); err != nil || at-in.Addr >= uint64(in.Size) {
		return
	}
	// RISC-V marks relaxable instructions with a relocation against nothing.
	if s := sanitize(relocSymbol(fields[1:], in, machine)); s != "*ABS*" {
		in.Symbol2 = s
	}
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
	return err == nil || errors.Is(err, elfsafe.ErrCompressedNames) || errors.Is(err, elfsafe.ErrLongNames) ||
		errors.Is(err, elfsafe.ErrTooManyHeaders)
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
	if err := elfsafe.CheckHeaders(f); err != nil {
		return fmt.Errorf("%s: %w", sanitize(path), err)
	}
	return nil
}

// openELF is elfsafe.Open: every reader of a file that may not be the IDE's
// own opens it through here.
func openELF(path string) (*elf.File, error) { return elfsafe.Open(path) }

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
	d.Anchored = !opts.HasStart || opts.StartAnchored || isAnchor(f, syms, opts.Section, opts.Start)

	ctx, cancel := context.WithTimeout(ctx, disasmTimeout)
	defer cancel()
	run := disasmRun{objdump: objdump, path: path, machine: f.Machine, left: cmp.Or(opts.MaxOutput, disasmMaxOutput)}
	if isX86(f.Machine) {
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

// isAnchor reports whether an instruction is known to start at addr. section is
// its section's displayed name, which only an object file needs: its addresses
// repeat between sections.
func isAnchor(f *elf.File, syms []elf.Symbol, section string, addr uint64) bool {
	placed := func(s elf.Symbol) bool {
		if int(s.Section) >= len(f.Sections) {
			return false // a constant, not an address
		}
		return f.Type != elf.ET_REL || sanitize(f.Sections[s.Section].Name) == section
	}
	return f.Entry != 0 && addr == f.Entry ||
		slices.ContainsFunc(f.Sections, func(s *elf.Section) bool { return s.Flags&elf.SHF_ALLOC != 0 && s.Addr == addr }) ||
		slices.ContainsFunc(f.Progs, func(p *elf.Prog) bool { return p.Type == elf.PT_LOAD && p.Flags&elf.PF_X != 0 && p.Vaddr == addr }) ||
		slices.ContainsFunc(syms, func(s elf.Symbol) bool { return s.Value == addr && placed(s) })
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
		section int
	}
	known := make(map[symbol]bool, len(syms))
	inSection := make(map[placed]bool)
	names := sectionNames(f)
	for _, s := range syms {
		known[symbol{s.Name, s.Value}] = true
		if f.Type == elf.ET_REL {
			inSection[placed{symbol{sanitize(s.Name), s.Value}, int(s.Section)}] = true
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
	d.Headers = sectionHeaders(f, names, opts, d.Sections)
	if f.Type == elf.ET_REL {
		for i := range d.Insns {
			in := &d.Insns[i]
			if in.Label != "" && !inSection[placed{symbol{in.Label, in.Addr}, d.Headers[in.Section]}] {
				in.Label = ""
			}
		}
	}
	return err
}

// sectionHeaders finds the header of each section objdump listed. It prints only
// names, but keeps header order, so the nth heading of a name is the nth header
// of that name among those it lists: with -j any that has a size, else code with
// file contents, and in both cases one that does not end before the start.
func sectionHeaders(f *elf.File, names []string, opts DisasmOptions, printed []string) []int {
	listed := map[string][]int{}
	for i, s := range f.Sections {
		if s.Size == 0 ||
			opts.Section == "" && (s.Flags&elf.SHF_EXECINSTR == 0 || s.Type == elf.SHT_NOBITS) ||
			opts.HasStart && opts.Start >= s.Addr && opts.Start-s.Addr >= s.Size {
			continue
		}
		listed[names[i]] = append(listed[names[i]], i)
	}
	headers := make([]int, len(printed))
	for i, name := range printed {
		if q := listed[name]; len(q) > 0 {
			headers[i], listed[name] = q[0], q[1:]
		}
	}
	return headers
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
		d.Headers = append(d.Headers, 0)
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
	sections, insns, truncated, readErr := parseObjdump(out, r.left, r.machine, isSymbol)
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
		if !isX86(r.machine) {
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
