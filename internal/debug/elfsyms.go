package debug

import (
	"cmp"
	"debug/elf"
	"fmt"
	"slices"
	"sort"
	"sync"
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
// binaries relocated at runtime.
type elfSymbols struct {
	isPIE     bool
	hasInterp bool
	entry     uint64
	segs      []elfSeg
	syms      []elfSym
	byName    map[string]uint64

	mu      sync.RWMutex
	bias    uint64
	hasBias bool
}

func loadELFSymbols(binPath string) *elfSymbols {
	if binPath == "" {
		return nil
	}
	ef, err := elf.Open(binPath)
	if err != nil {
		return nil
	}
	defer func() { _ = ef.Close() }()

	es := &elfSymbols{
		isPIE:  ef.Type == elf.ET_DYN,
		entry:  ef.Entry,
		byName: make(map[string]uint64),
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
	if len(es.syms) == 0 {
		return nil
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

func (es *elfSymbols) biasApplied() bool {
	if es == nil {
		return false
	}
	es.mu.RLock()
	ok := !es.isPIE || es.hasBias
	es.mu.RUnlock()
	return ok
}

func (es *elfSymbols) resolve(addr uint64) string {
	if es == nil || addr == 0 {
		return ""
	}
	es.mu.RLock()
	bias, ready := es.bias, !es.isPIE || es.hasBias
	es.mu.RUnlock()
	if !ready {
		return ""
	}

	if addr < bias {
		return ""
	}
	vaddr := addr - bias

	inSeg := false
	for _, seg := range es.segs {
		if vaddr >= seg.vaddr && vaddr < seg.vaddr+seg.memsz {
			inSeg = true
			break
		}
	}
	if !inSeg {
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
		return 0, false
	}
	es.mu.RLock()
	bias, ready := es.bias, !es.isPIE || es.hasBias
	es.mu.RUnlock()
	if !ready {
		return 0, false
	}
	return v + bias, true
}
