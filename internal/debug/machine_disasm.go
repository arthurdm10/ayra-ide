package debug

import (
	"cmp"
	"context"
	"debug/dwarf"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/arch/x86/x86asm"

	"github.com/arthurdm10/ayra-ide/internal/elfsafe"
)

// lineRow is a row of the line table. file is "" where a sequence ends.
type lineRow struct {
	addr uint64
	file string
	line int
}

// lineTable is the rows of a program in address order. An assembler writes one
// for each instruction or item of data, so each is a safe place to start
// decoding. GDB has the same table but looks addresses up by the offset in the
// instruction pointer, which misses when CS has a base.
type lineTable []lineRow

// loadLineTable reads the line table of the ELF file path, nil if it has none.
func loadLineTable(path string) (table lineTable) {
	defer func() {
		if recover() != nil { // debug/elf panics on some malformed files
			table = nil
		}
	}()
	f, err := elfsafe.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	data, err := f.DWARF()
	if err != nil {
		return nil
	}
	units := data.Reader()
	for {
		unit, err := units.Next()
		if err != nil || unit == nil {
			break
		}
		if unit.Tag != dwarf.TagCompileUnit {
			units.SkipChildren()
			continue
		}
		rows, err := data.LineReader(unit)
		if err != nil || rows == nil {
			continue
		}
		dir, _ := unit.Val(dwarf.AttrCompDir).(string)
		names := map[string]string{}
		var row dwarf.LineEntry
		for err = rows.Next(&row); !errors.Is(err, io.EOF); err = rows.Next(&row) {
			if err != nil {
				break
			}
			out := lineRow{addr: row.Address}
			if !row.EndSequence && row.File != nil {
				name := row.File.Name
				if names[name] == "" {
					names[name] = sourceName(name, dir)
				}
				out.file, out.line = names[name], row.Line
			}
			table = append(table, out)
		}
		units.SkipChildren()
	}
	// At the same address, the row of the next sequence counts, not the end of one.
	slices.SortStableFunc(table, func(a, b lineRow) int {
		if a.addr == b.addr && (a.file == "") != (b.file == "") {
			if a.file == "" {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.addr, b.addr)
	})
	return table
}

// sourceName returns the file that name from a line table stands for. Clang
// writes absolute names, which debug/dwarf puts after the compilation directory
// dir all the same.
func sourceName(name, dir string) string {
	if rest, ok := strings.CutPrefix(name, dir); ok && dir != "" && filepath.IsAbs(rest) {
		if _, err := os.Stat(name); err != nil {
			if _, err := os.Stat(rest); err == nil {
				return filepath.Clean(rest)
			}
		}
	}
	return filepath.Clean(name)
}

// at returns the index of the last row at or before addr, or -1.
func (t lineTable) at(addr uint64) int {
	i, _ := slices.BinarySearchFunc(t, addr, func(r lineRow, addr uint64) int {
		if r.addr <= addr {
			return -1
		}
		return 1
	})
	return i - 1
}

// lookup returns the source line addr belongs to, or "" and 0.
func (t lineTable) lookup(addr uint64) (file string, line int) {
	if i := t.at(addr); i >= 0 {
		return t[i].file, t[i].line
	}
	return "", 0
}

// starts reports whether an instruction or an item of data starts at addr.
func (t lineTable) starts(addr uint64) bool {
	i := t.at(addr)
	return i >= 0 && t[i].addr == addr && t[i].file != ""
}

// decodeWindow decodes mem, which was read at addr, as 16 or 32-bit code, which
// GDB decodes as 64-bit. An instruction starts at each row of table and at pc,
// so one that would reach over such an address is not one. Bytes that are no
// instruction get a "(bad)" line each.
func decodeWindow(mem []byte, addr uint64, bits int, flavor string, table lineTable, pc uint64, syms *elfSymbols) []DisasmLine {
	var out []DisasmLine
	row := table.at(addr) + 1
	for len(mem) > 0 {
		for row < len(table) && table[row].addr <= addr {
			row++
		}
		room := uint64(len(mem))
		if row < len(table) {
			room = min(room, table[row].addr-addr)
		}
		if addr < pc {
			room = min(room, pc-addr)
		}
		n, text := 1, "(bad)"
		if inst, err := x86asm.Decode(mem[:min(room, maxInsnLen)], bits); err == nil && inst.Op != 0 {
			n, text = inst.Len, machineInsnText(inst, addr, flavor, syms)
		}
		dl := DisasmLine{Address: addr, Bytes: slices.Clone(mem[:n]), Opcodes: fmt.Sprintf("% x", mem[:n]), Text: text}
		dl.Func, dl.Offset = syms.nearest(addr)
		dl.File, dl.Line = table.lookup(addr)
		out = append(out, dl)
		mem, addr = mem[n:], addr+uint64(n)
	}
	return out
}

// machineInsnText prints inst at addr, with the symbol of a branch target as
// GDB does.
func machineInsnText(inst x86asm.Inst, addr uint64, flavor string, syms *elfSymbols) string {
	var text string
	if flavor == "intel" {
		text = x86asm.IntelSyntax(inst, addr, nil)
	} else {
		text = x86asm.GNUSyntax(inst, addr, nil)
		if name, rest, _ := strings.Cut(text, " "); strings.HasPrefix(name, "loop") {
			text = strings.TrimSuffix(name, "w") + " " + rest // as GDB names it
		}
	}
	rel, ok := inst.Args[0].(x86asm.Rel)
	if !ok {
		return text
	}
	name, off := syms.nearest(uint64(uint32(addr + uint64(inst.Len) + uint64(int64(rel)))))
	switch {
	case name == "":
		return text
	case off == 0:
		return text + " <" + name + ">"
	}
	return fmt.Sprintf("%s <%s+%d>", text, name, off)
}

// nearest splits what resolve says about addr into the symbol and the distance
// from it.
func (es *elfSymbols) nearest(addr uint64) (name string, off uint64) {
	name = es.resolve(addr)
	if before, after, ok := strings.CutLast(name, "+0x"); ok {
		if off, ok := parseHexUint64(after); ok {
			return before, off
		}
	}
	return name, 0
}

// machineDisasm is disassembleAround for 16 and 32-bit code. Outside the
// program nothing says where an instruction before pc starts, so the window
// begins at pc.
func (s *gdbSession) machineDisasm(ctx context.Context, pc uint64, bits int) []DisasmLine {
	start := pc
	if _, line := s.lines.lookup(pc); line > 0 {
		from := pc - min(pc, maxDisasmBefore*maxInsnLen)
		if i := s.lines.at(from) + 1; i < len(s.lines) && s.lines[i].addr < pc {
			start = s.lines[i].addr
		}
	}
	mem, err := s.readMemory(ctx, fmt.Sprintf("0x%x", start), int(pc-start)+maxDisasmFrom*maxInsnLen)
	if err != nil {
		return nil
	}
	return mergeDisasmWindows(nil, decodeWindow(mem, start, bits, s.flavor, s.lines, pc, s.syms), pc)
}
