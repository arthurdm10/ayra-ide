package headless

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// DisasmOptions describes one disassembly.
type DisasmOptions struct {
	Path      string // ELF file, or assembly source file to build first
	Assembler string // "gas", "nasm", "clang", or "" to choose by extension; unused for ELF
	Syntax    string // "intel" (default) or "att"
	Symbol    string // only from this symbol up to the next one; "" for everything
	Format    string // "json" (default) or "text"
}

type disasmReport struct {
	Schema    int          `json:"schema"`
	Path      string       `json:"path"`
	Machine   string       `json:"machine"`
	Entry     uint64       `json:"entry"`
	Syntax    string       `json:"syntax"`
	Truncated bool         `json:"truncated"`
	Insns     []disasmInsn `json:"insns"`
}

type disasmInsn struct {
	Addr    uint64  `json:"addr"`
	Section string  `json:"section"`
	Bytes   string  `json:"bytes"`
	Text    string  `json:"text"`
	Label   string  `json:"label,omitempty"`
	Target  *uint64 `json:"target,omitempty"` // pointer: address 0 is real
	Ref     *uint64 `json:"ref,omitempty"`
	Symbol  string  `json:"symbol,omitempty"`
}

// RunDisasm writes the disassembly of Path to stdout without running it, and
// returns the process exit code: 1 when a source file does not build, 2 for bad
// options, an unknown symbol or a file that cannot be disassembled. A listing
// cut at the output cap still exits 0, with a warning on stderr.
func RunDisasm(ctx context.Context, opts DisasmOptions, deps Deps, stdout, stderr io.Writer) int {
	syntax := cmp.Or(opts.Syntax, "intel")
	if syntax != "intel" && syntax != "att" {
		return usage(stderr, "syntax must be intel or att, not %q", opts.Syntax)
	}
	if opts.Format != "" && opts.Format != "json" && opts.Format != "text" {
		return usage(stderr, "format must be json or text, not %q", opts.Format)
	}
	path, err := sourceFile(opts.Path)
	if err != nil {
		return usage(stderr, "%v", err)
	}

	binary := path
	if !toolchain.IsELF(path) {
		kind := kindFor(path, opts.Assembler)
		if !deps.has(kind) {
			return usage(stderr, "assembler %q is not available", kind)
		}
		br, err := build(ctx, deps, kind, toolchain.BuildRequest{SourcePath: path, WorkDir: filepath.Dir(path)})
		if br != nil {
			defer func() { _ = br.Cleanup() }()
		}
		if err != nil {
			log := err.Error()
			if br != nil && br.BuildLog != "" {
				log = br.BuildLog
			}
			_, _ = fmt.Fprintln(stderr, log)
			return exitFailed
		}
		binary = br.BinaryPath
	}

	info, err := toolchain.ReadELFInfo(binary)
	if err != nil {
		return usage(stderr, "%v", err)
	}
	req := toolchain.DisasmOptions{Syntax: syntax}
	var end uint64 // start of the symbol after opts.Symbol, when hasEnd
	var hasEnd bool
	var sym toolchain.ELFSymbol
	if opts.Symbol != "" {
		var ok bool
		sym, ok = info.Lookup(opts.Symbol)
		if !ok {
			return usage(stderr, "no symbol %q in %s", opts.Symbol, opts.Path)
		}
		if !slices.ContainsFunc(info.Sections, func(s toolchain.ELFSection) bool { return s.Exec && s.Index == sym.Index }) {
			return usage(stderr, "symbol %q is not in a code section", opts.Symbol)
		}
		// The section matters in object files, where all of them start at 0.
		req.Section, req.Start, req.HasStart, req.StartAnchored = sym.Section, sym.Addr, true, true
		if i := slices.IndexFunc(info.Symbols, func(s toolchain.ELFSymbol) bool {
			return s.Index == sym.Index && s.Addr > sym.Addr
		}); i >= 0 {
			end, hasEnd = info.Symbols[i].Addr, true
		}
	}
	d, err := toolchain.Disassemble(ctx, binary, req)
	if err != nil {
		return usage(stderr, "%v", err)
	}
	insns, truncated := d.Insns, d.Truncated
	// Several sections may have the symbol's section name, and so be listed.
	if opts.Symbol != "" {
		insns = slices.DeleteFunc(insns, func(in toolchain.Insn) bool {
			h := d.Header(in.Section) // 0: not known, as for a segment
			return h != 0 && h != sym.Index
		})
	}
	if hasEnd {
		if i := slices.IndexFunc(insns, func(in toolchain.Insn) bool { return in.Addr >= end }); i >= 0 {
			insns, truncated = insns[:i], false // the whole symbol was decoded
		}
	}

	if opts.Format == "text" {
		err = writeListing(stdout, d.Sections, insns)
	} else {
		r := disasmReport{
			Schema: 1, Path: opts.Path, Machine: info.Machine, Entry: info.Entry,
			Syntax: d.Syntax, Truncated: truncated, Insns: make([]disasmInsn, len(insns)),
		}
		for i := range insns {
			in := &insns[i]
			out := disasmInsn{
				Addr: in.Addr, Section: d.Sections[in.Section], Bytes: in.Opcodes,
				Text: in.Text, Label: in.Label, Symbol: in.Symbol,
			}
			if in.HasTarget {
				out.Target = &in.Target
			}
			if in.HasRef {
				out.Ref = &in.Ref
			}
			r.Insns[i] = out
		}
		err = writeJSON(stdout, r)
	}
	if err != nil {
		return usage(stderr, "write listing: %v", err)
	}
	if truncated && len(insns) > 0 {
		hint := ""
		if opts.Symbol == "" {
			hint = "; use --symbol"
		}
		_, _ = fmt.Fprintf(stderr, "ayra-ide: listing stops at 0x%x%s\n", insns[len(insns)-1].Addr, hint)
	}
	return exitOK
}

// writeListing prints insns much as objdump does. Its strings are already
// sanitized by the toolchain.
func writeListing(w io.Writer, sections []string, insns []toolchain.Insn) error {
	b := bufio.NewWriter(w) // keeps the first write error for Flush
	section := int32(-1)
	for _, in := range insns {
		if in.Section != section {
			section = in.Section
			_, _ = fmt.Fprintf(b, "section %s:\n", sections[section])
		}
		if in.Label != "" {
			_, _ = fmt.Fprintf(b, "\n%016x <%s>:\n", in.Addr, in.Label)
		}
		_, _ = fmt.Fprintf(b, "%8x:\t%-30s\t%s", in.Addr, in.Opcodes, in.Text)
		// What objdump's comment or relocation said, when the text does not.
		var note []string
		if in.HasRef {
			note = append(note, fmt.Sprintf("%x", in.Ref))
		}
		if symbol := in.SymbolNote(); symbol != "" {
			note = append(note, symbol)
		}
		if note != nil {
			_, _ = fmt.Fprintf(b, "\t# %s", strings.Join(note, " "))
		}
		_ = b.WriteByte('\n')
	}
	return b.Flush()
}
