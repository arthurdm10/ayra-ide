package toolchain

import (
	"cmp"
	"debug/elf"
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"
)

// SectionSize is one loadable section of a linked binary.
type SectionSize struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // "code", "data", "rodata", "bss"
	Addr uint64 `json:"addr"`
	Size uint64 `json:"size"`
}

// SymbolSize is the space one label occupies in its section.
type SymbolSize struct {
	Name    string `json:"name"`
	Section string `json:"section"`
	Addr    uint64 `json:"addr"`
	Size    uint64 `json:"size"`
}

// SizeReport is the byte budget of a linked binary.
type SizeReport struct {
	Schema   int           `json:"schema"`
	Sections []SectionSize `json:"sections"` // file order
	Symbols  []SymbolSize  `json:"symbols"`  // largest first, then by name
	Total    uint64        `json:"total"`    // sum of Sections
}

// AnalyzeSizes reads the loadable sections and symbols of an ELF64 binary.
//
// A function has the size its source gives it (".size" in GAS, "global f:function
// (f.end-f)" in NASM), which includes any label inside it. Assemblers record 0
// for a plain label, and NASM with debug information records one element for
// data ("msg: db 1, 2, 3" has size 1). The size of those is the distance to the
// next symbol or the end of the section, padding included. A "parent.local" label is part of its
// parent, and the linker's own boundary symbols are left out.
func AnalyzeSizes(binaryPath string) (SizeReport, error) {
	r := SizeReport{Schema: 1, Sections: []SectionSize{}, Symbols: []SymbolSize{}}
	f, err := openELF(binaryPath)
	if err != nil {
		return r, fmt.Errorf("size report: %w", err)
	}
	defer func() { _ = f.Close() }()
	if f.Class != elf.ELFCLASS64 {
		return r, fmt.Errorf("size report: %s is not an ELF64 binary", binaryPath)
	}
	syms, err := f.Symbols()
	if err != nil && !errors.Is(err, elf.ErrNoSymbols) {
		return r, fmt.Errorf("size report: symbols: %w", err)
	}

	for i, sec := range f.Sections {
		if sec.Flags&elf.SHF_ALLOC == 0 || sec.Size == 0 {
			continue
		}
		kind := "rodata"
		switch {
		case sec.Flags&elf.SHF_EXECINSTR != 0:
			kind = "code"
		case sec.Type == elf.SHT_NOBITS:
			kind = "bss"
		case sec.Flags&elf.SHF_WRITE != 0:
			kind = "data"
		}
		r.Sections = append(r.Sections, SectionSize{Name: sec.Name, Kind: kind, Addr: sec.Addr, Size: sec.Size})
		r.Total += sec.Size
		r.Symbols = append(r.Symbols, sectionSymbols(syms, elf.SectionIndex(i), sec)...)
	}
	slices.SortFunc(r.Symbols, func(a, b SymbolSize) int {
		return cmp.Or(cmp.Compare(b.Size, a.Size), cmp.Compare(a.Name, b.Name))
	})
	return r, nil
}

// isLinkerSymbol reports whether s is a section boundary mark ld adds to every
// binary. Those are global; a program's own local label may share the name.
func isLinkerSymbol(s elf.Symbol) bool {
	return elf.ST_BIND(s.Info) == elf.STB_GLOBAL && slices.Contains([]string{"__bss_start", "_edata", "_end"}, s.Name)
}

// sectionSymbols sizes the named symbols of the section at index idx.
func sectionSymbols(syms []elf.Symbol, idx elf.SectionIndex, sec *elf.Section) []SymbolSize {
	var in []elf.Symbol
	names := map[string]bool{}
	for _, s := range syms {
		typ := elf.ST_TYPE(s.Info)
		if s.Name == "" || isLinkerSymbol(s) || s.Section != idx || typ == elf.STT_SECTION || typ == elf.STT_FILE ||
			s.Value < sec.Addr || s.Value >= sec.Addr+sec.Size {
			continue
		}
		in = append(in, s)
		names[s.Name] = true
	}
	in = slices.DeleteFunc(in, func(s elf.Symbol) bool {
		for i := range len(s.Name) {
			if s.Name[i] == '.' && names[s.Name[:i]] {
				return true
			}
		}
		return false
	})
	slices.SortFunc(in, func(a, b elf.Symbol) int { return cmp.Compare(a.Value, b.Value) })

	out := make([]SymbolSize, len(in))
	next := sec.Addr + sec.Size
	for i := len(in) - 1; i >= 0; i-- {
		if i < len(in)-1 && in[i+1].Value != in[i].Value {
			next = in[i+1].Value
		}
		size := next - in[i].Value
		if in[i].Size > 0 && elf.ST_TYPE(in[i].Info) == elf.STT_FUNC {
			size = min(in[i].Size, sec.Addr+sec.Size-in[i].Value) // a damaged size can be anything
		}
		out[i] = SymbolSize{Name: in[i].Name, Section: sec.Name, Addr: in[i].Value, Size: size}
	}
	return out
}

// FormatSizeReport renders r as two aligned tables.
func FormatSizeReport(r SizeReport) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "section\tkind\taddr\tsize")
	for _, s := range r.Sections {
		_, _ = fmt.Fprintf(w, "%s\t%s\t0x%x\t%d\n", s.Name, s.Kind, s.Addr, s.Size)
	}
	_ = w.Flush() // a strings.Builder never fails
	b.WriteByte('\n')
	_, _ = fmt.Fprintln(w, "symbol\tsection\tsize")
	for _, s := range r.Symbols {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%d\n", s.Name, s.Section, s.Size)
	}
	_ = w.Flush()
	fmt.Fprintf(&b, "total %d bytes\n", r.Total)
	return b.String()
}
