package debug

import (
	"cmp"
	"debug/elf"
	"fmt"
	"slices"
	"sort"
	"sync"

	"github.com/arthurdm10/ayra-ide/internal/elfsafe"
)

type elfSym struct {
	name  string
	value uint64
	size  uint64
}

type elfSeg struct {
	vaddr uint64
	memsz uint64
}

// elfSymbols holds sorted symbols and loadable segment ranges from an ELF
// binary so stack qwords can be annotated with symbolic labels even for PIE
// binaries relocated at runtime. A stripped binary has segments and an entry
// point but no symbols.
type elfSymbols struct {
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
		isPIE:    ef.Type == elf.ET_DYN,
		entry:    ef.Entry,
		byName:   make(map[string]uint64),
		absolute: make(map[string]uint64),
	}
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP {
			es.hasInterp = true
		}
		if p.Type == elf.PT_LOAD && p.Memsz > 0 {
			es.segs = append(es.segs, elfSeg{vaddr: p.Vaddr, memsz: p.Memsz})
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
