package toolchain

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"os"
)

// fixNASMDebugInfo corrects the end address in the debug information of an
// object file written by NASM 2.15, which Ubuntu 22.04 ships. That version
// records the end of the program as equal to its start, and GDB then ignores
// every line number. Files from other versions are left as they are.
//
// The end is the relocation for DW_AT_high_pc, and what it lacks is the size
// of the code. As in newer versions, code in further sections is not covered.
func fixNASMDebugInfo(objPath string) error {
	const lowPC, highPC = 0x0c, 0x14 // where NASM puts them in .debug_info

	data, err := os.ReadFile(objPath)
	if err != nil {
		return fmt.Errorf("read object file: %w", err)
	}
	if !bytes.HasPrefix(data, []byte(elf.ELFMAG)) {
		return nil // another output format, chosen with extra_asm_flags
	}
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("read object file: %w", err)
	}
	if f.Class != elf.ELFCLASS64 {
		return nil
	}
	table := f.Section(".rela.debug_info")
	if table == nil {
		return nil
	}
	raw, err := table.Data()
	if err != nil {
		return fmt.Errorf("read debug relocations: %w", err)
	}
	entries := make([]elf.Rela64, len(raw)/binary.Size(elf.Rela64{}))
	if err := binary.Read(bytes.NewReader(raw), f.ByteOrder, entries); err != nil {
		return fmt.Errorf("read debug relocations: %w", err)
	}

	var low *elf.Rela64
	for i := range entries {
		r := &entries[i]
		switch r.Off {
		case lowPC:
			low = r
		case highPC:
			if low == nil || r.Info != low.Info || r.Addend != low.Addend {
				return nil
			}
			syms, err := f.Symbols()
			if err != nil {
				return fmt.Errorf("read symbols: %w", err)
			}
			sym := int(elf.R_SYM64(r.Info)) - 1 // Symbols leaves out the first, empty one
			if sym < 0 || sym >= len(syms) || int(syms[sym].Section) >= len(f.Sections) {
				return nil
			}
			r.Addend += int64(f.Sections[syms[sym].Section].Size)
			var fixed bytes.Buffer
			if err := binary.Write(&fixed, f.ByteOrder, entries); err != nil {
				return fmt.Errorf("write debug relocations: %w", err)
			}
			copy(data[table.Offset:], fixed.Bytes())
			if err := os.WriteFile(objPath, data, 0o600); err != nil {
				return fmt.Errorf("write object file: %w", err)
			}
			return nil
		}
	}
	return nil
}
