package debug

import (
	"bytes"
	"cmp"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"sort"
	"sync"

	"github.com/arthurdm10/ayra-ide/internal/elfsafe"
)

type elfSym struct {
	name  string
	value uint64
	size  uint64

	code   bool // defined in an executable section, not a constant or data
	global bool
}

type elfSeg struct {
	vaddr uint64
	memsz uint64
	exec  bool
}

// elfSymbols holds sorted symbols and loadable segment ranges from an ELF
// binary so stack qwords can be annotated with symbolic labels even for PIE
// binaries relocated at runtime. A stripped binary has segments and an entry
// point but no symbols.
type elfSymbols struct {
	path      string
	isPIE     bool
	hasInterp bool
	entry     uint64
	segs      []elfSeg
	syms      []elfSym
	byName    map[string]uint64
	absolute  map[string]uint64 // constants (equ, .set), which are not addresses

	mu      sync.RWMutex
	bias    uint64
	hasBias bool
	taken   map[uint64]bool // addressTaken's answers, by file address
}

// loadELFSymbols returns nil when the file cannot be read or elfsafe refuses it.
// The session goes on without what comes from the file: symbol names, symbol
// lookup and the load bias, and so whatever needs a file address.
func loadELFSymbols(binPath string) (es *elfSymbols) {
	if binPath == "" {
		return nil
	}
	defer func() {
		if recover() != nil { // debug/elf panics on some malformed headers
			es = nil
		}
	}()
	ef, err := elfsafe.Open(binPath)
	if err != nil {
		return nil
	}
	defer func() { _ = ef.Close() }()

	es = &elfSymbols{
		path:     binPath,
		isPIE:    ef.Type == elf.ET_DYN,
		entry:    ef.Entry,
		byName:   make(map[string]uint64),
		absolute: make(map[string]uint64),
		taken:    make(map[uint64]bool),
	}
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP {
			es.hasInterp = true
		}
		if p.Type == elf.PT_LOAD && p.Memsz > 0 {
			es.segs = append(es.segs, elfSeg{vaddr: p.Vaddr, memsz: p.Memsz, exec: p.Flags&elf.PF_X != 0})
		}
	}

	collect := func(list []elf.Symbol) {
		for _, sym := range list {
			if sym.Name == "" || sym.Section == elf.SHN_UNDEF || elf.ST_TYPE(sym.Info) == elf.STT_FILE {
				continue
			}
			if sym.Section == elf.SHN_ABS {
				es.absolute[sym.Name] = sym.Value
				continue
			}
			es.syms = append(es.syms, elfSym{
				name:  sym.Name,
				value: sym.Value,
				size:  sym.Size,

				code: int(sym.Section) < len(ef.Sections) && ef.Sections[sym.Section].Flags&elf.SHF_EXECINSTR != 0,
				// A local label may share the address of a function.
				global: elf.ST_BIND(sym.Info) != elf.STB_LOCAL,
			})
			if _, exists := es.byName[sym.Name]; !exists {
				es.byName[sym.Name] = sym.Value
			}
		}
	}
	if syms, err := ef.Symbols(); err == nil {
		collect(syms)
	}
	if dsyms, err := ef.DynamicSymbols(); err == nil {
		collect(dsyms)
	}
	slices.SortFunc(es.syms, func(a, b elfSym) int {
		if c := cmp.Compare(a.value, b.value); c != 0 {
			return c
		}
		return cmp.Compare(a.name, b.name)
	})
	return es
}

func (es *elfSymbols) applyBias(runtimeEntry uint64) {
	if es == nil || !es.isPIE || runtimeEntry == 0 || runtimeEntry < es.entry {
		return
	}
	es.mu.Lock()
	if !es.hasBias {
		es.bias = runtimeEntry - es.entry
		es.hasBias = true
	}
	es.mu.Unlock()
}

// loadBias returns the runtime address minus the file address, and false while
// a PIE binary has not been located or there is no binary.
func (es *elfSymbols) loadBias() (uint64, bool) {
	if es == nil {
		return 0, false
	}
	es.mu.RLock()
	defer es.mu.RUnlock()
	return es.bias, !es.isPIE || es.hasBias
}

// inSegment reports whether the file address vaddr lies in a loadable segment.
func (es *elfSymbols) inSegment(vaddr uint64) bool {
	return slices.ContainsFunc(es.segs, func(seg elfSeg) bool {
		return vaddr >= seg.vaddr && vaddr-seg.vaddr < seg.memsz
	})
}

func (es *elfSymbols) resolve(addr uint64) string {
	if es == nil || addr == 0 {
		return ""
	}
	bias, ready := es.loadBias()
	if !ready || addr < bias {
		return ""
	}
	vaddr := addr - bias

	if !es.inSegment(vaddr) {
		return ""
	}

	idx := sort.Search(len(es.syms), func(i int) bool {
		return es.syms[i].value > vaddr
	}) - 1
	if idx < 0 {
		return ""
	}
	sym := es.syms[idx]
	off := vaddr - sym.value
	if off == 0 {
		return sym.name
	}
	maxOff := sym.size
	if maxOff == 0 {
		maxOff = 4096
	}
	if off < maxOff {
		return fmt.Sprintf("%s+0x%x", sym.name, off)
	}
	return ""
}

func (es *elfSymbols) lookup(name string) (uint64, bool) {
	if es == nil || name == "" {
		return 0, false
	}
	v, ok := es.byName[name]
	if !ok {
		v, ok = es.absolute[name]
		return v, ok
	}
	bias, ready := es.loadBias()
	if !ready {
		return 0, false
	}
	return v + bias, true
}

// codeSegment returns the executable segment that holds the runtime address
// addr, moved to where it is loaded.
func (es *elfSymbols) codeSegment(addr uint64) (elfSeg, bool) {
	bias, ready := es.loadBias()
	if !ready {
		return elfSeg{}, false
	}
	i := slices.IndexFunc(es.segs, func(seg elfSeg) bool { return seg.exec && addr-bias-seg.vaddr < seg.memsz })
	if i < 0 {
		return elfSeg{}, false
	}
	seg := es.segs[i]
	seg.vaddr += bias
	return seg, true
}

// below returns up to n code symbols at or before addr, nearest first and one
// for each address, all as runtime addresses. It returns none when addr is
// outside the program's own code.
func (es *elfSymbols) below(addr uint64, n int) []frameSym {
	seg, ok := es.codeSegment(addr)
	if !ok {
		return nil
	}
	bias, _ := es.loadBias()
	end := sort.Search(len(es.syms), func(i int) bool { return es.syms[i].value > addr-bias })
	var out []frameSym
	global := false
	for _, sym := range slices.Backward(es.syms[:end]) {
		at := sym.value + bias
		if at < seg.vaddr {
			break
		}
		switch last := len(out) - 1; {
		case !sym.code:
		case last >= 0 && out[last].Addr == at:
			if sym.global || !global {
				out[last].Name, global = sym.name, sym.global
			}
		case len(out) == n:
			return out
		default:
			out, global = append(out, frameSym{Name: sym.name, Addr: at}), sym.global
		}
	}
	return out
}

const (
	maxTakenSection = 16 << 20 // the largest section that addressTaken searches

	relocations       = elf.SHT_RELA //nolint:misspell // the name of a section type
	packedRelocations = elf.SectionType(19)
)

// addressTaken reports whether the program stores the runtime address addr in
// its data or loads it in its code, other than to call or jump to it. That is
// what tells a function called through a pointer from a label inside it. The
// answer is false when the file cannot be read again.
func (es *elfSymbols) addressTaken(addr uint64) (taken bool) {
	bias, ready := es.loadBias()
	if !ready {
		return false
	}
	vaddr := addr - bias
	es.mu.Lock()
	defer es.mu.Unlock()
	if taken, seen := es.taken[vaddr]; seen {
		return taken
	}
	defer func() {
		if recover() != nil { // as in loadELFSymbols
			taken = false
		}
		es.taken[vaddr] = taken
	}()
	ef, err := elfsafe.Open(es.path)
	if err != nil {
		return false
	}
	defer func() { _ = ef.Close() }()
	packed := slices.ContainsFunc(ef.Sections, func(s *elf.Section) bool { return s.Type == packedRelocations })
	return slices.ContainsFunc(ef.Sections, func(s *elf.Section) bool { return holdsAddress(s, vaddr, es.isPIE, packed) })
}

// holdsAddress reports whether section s has the file address vaddr as a value.
// packed says that the file has packed relocations.
func holdsAddress(s *elf.Section, vaddr uint64, pie, packed bool) bool {
	if s.Flags&elf.SHF_ALLOC == 0 || s.Flags&elf.SHF_COMPRESSED != 0 || s.Size > maxTakenSection {
		return false
	}
	switch s.Type {
	case elf.SHT_PROGBITS, elf.SHT_INIT_ARRAY, elf.SHT_FINI_ARRAY, elf.SHT_PREINIT_ARRAY, relocations:
	default: // a symbol table lists every label
		return false
	}
	data, err := s.Data()
	if err != nil {
		return false
	}
	word := binary.LittleEndian.AppendUint64(nil, vaddr)
	switch {
	case s.Type == relocations:
		const size, addend = 24, 16
		for e := range slices.Chunk(data, size) {
			if len(e) == size && bytes.Equal(e[addend:], word) {
				return true
			}
		}
		return false
	case s.Flags&elf.SHF_EXECINSTR != 0:
		if vaddr <= math.MaxUint32 {
			word = word[:4] // also finds a 64-bit one
		}
		return !pie && bytes.Contains(data, word) || leaLoads(data, s.Addr, vaddr)
	case pie:
		// Addresses are low there and equal to ordinary numbers. The linker leaves
		// one here only for a packed relocation, which is aligned.
		if !packed {
			return false
		}
		for e := range slices.Chunk(data, 8) {
			if bytes.Equal(e, word) {
				return true
			}
		}
		return false
	}
	return bytes.Contains(data, word)
}

// leaLoads reports whether code, which starts at the file address at, has a
// rip-relative lea of vaddr.
func leaLoads(code []byte, at, vaddr uint64) bool {
	for i := 0; i+6 <= len(code); i++ {
		if code[i] == 0x8d && code[i+1]&0xc7 == 0x05 &&
			at+uint64(i)+6+uint64(int64(int32(binary.LittleEndian.Uint32(code[i+2:])))) == vaddr {
			return true
		}
	}
	return false
}
