package debug

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
)

const (
	maxDisasmBefore = 16
	maxDisasmFrom   = 48
	maxDisasmLines  = maxDisasmBefore + maxDisasmFrom
)

// extractMITuples splits top-level `{...}` tuple objects from an MI list body,
// respecting nested braces and backslash-escaped quoted strings.
func extractMITuples(s string) []string {
	var out []string
	depth := 0
	start := -1
	inQuote := false
	escaped := false

	for i := range len(s) {
		c := s[i]
		if inQuote {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inQuote = false
			}
			continue
		}
		switch c {
		case '"':
			inQuote = true
		case '{':
			if depth == 0 {
				start = i + 1
			}
			depth++
		case '}':
			if depth > 0 {
				depth--
				if depth == 0 && start >= 0 {
					out = append(out, s[start:i])
					start = -1
				}
			}
		}
	}
	return out
}

// extractMIList returns the inner text of the `[...]` value assigned to key,
// respecting nested brackets and quoted strings.
func extractMIList(s, key string) (string, bool) {
	needle := key + "=["
	searchFrom := 0
	for {
		before, after, ok := strings.Cut(s[searchFrom:], needle)
		if !ok {
			return "", false
		}
		matchStart := searchFrom + len(before)
		if matchStart > 0 && isIdentChar(s[matchStart-1]) {
			searchFrom = matchStart + len(needle)
			continue
		}
		depth := 1
		inQuote := false
		escaped := false
		for i := range len(after) {
			c := after[i]
			if inQuote {
				if escaped {
					escaped = false
					continue
				}
				if c == '\\' {
					escaped = true
					continue
				}
				if c == '"' {
					inQuote = false
				}
				continue
			}
			switch c {
			case '"':
				inQuote = true
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 {
					return after[:i], true
				}
			}
		}
		return "", false
	}
}

// parseDisasm parses GDB/MI3 `-data-disassemble` output for both mode 2
// (flat `asm_insns=[{...}]`) and mode 5 (`src_and_asm_line={...,line_asm_insn=[{...}]}`).
func parseDisasm(line string) []DisasmLine {
	body, ok := extractMIList(line, "asm_insns")
	if !ok || strings.TrimSpace(body) == "" {
		return nil
	}
	var out []DisasmLine
	for _, tuple := range extractMITuples(body) {
		if insnBody, hasSrc := extractMIList(tuple, "line_asm_insn"); hasSrc {
			file := extractField(tuple, "fullname")
			if file == "" {
				file = extractField(tuple, "file")
			}
			srcLine, _ := strconv.Atoi(extractField(tuple, "line"))
			for _, insnTuple := range extractMITuples(insnBody) {
				dl := parseDisasmInsnTuple(insnTuple)
				if dl.Address == 0 {
					continue
				}
				dl.File = file
				dl.Line = srcLine
				out = append(out, dl)
			}
			continue
		}
		dl := parseDisasmInsnTuple(tuple)
		if dl.Address != 0 {
			out = append(out, dl)
		}
	}
	return out
}

func parseDisasmInsnTuple(tuple string) DisasmLine {
	addr, ok := parseHexUint64(extractField(tuple, "address"))
	if !ok {
		return DisasmLine{}
	}
	opcodes := strings.TrimSpace(extractField(tuple, "opcodes"))
	rawBytes := decodeOpcodes(opcodes)
	off, _ := strconv.ParseUint(extractField(tuple, "offset"), 0, 64)
	return DisasmLine{
		Address: addr,
		Bytes:   rawBytes,
		Opcodes: opcodes,
		Func:    extractField(tuple, "func-name"),
		Offset:  off,
		Text:    extractField(tuple, "inst"),
	}
}

func decodeOpcodes(opcodes string) []byte {
	compact := strings.ReplaceAll(opcodes, " ", "")
	if compact == "" {
		return nil
	}
	b, err := hex.DecodeString(compact)
	if err != nil {
		return nil
	}
	return b
}

func parseHexUint64(s string) (uint64, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// mergeDisasmWindows merges pre-PC and from-PC disassembly slices into a
// sorted, deduplicated window around pc capped at maxDisasmLines. Entries from
// fromPC win on duplicate addresses so mode-5 source info is preserved.
func mergeDisasmWindows(pre, from []DisasmLine, pc uint64) []DisasmLine {
	byAddr := make(map[uint64]DisasmLine, len(pre)+len(from))
	for _, dl := range pre {
		byAddr[dl.Address] = dl
	}
	for _, dl := range from {
		byAddr[dl.Address] = dl
	}
	if len(byAddr) == 0 {
		return nil
	}
	all := make([]DisasmLine, 0, len(byAddr))
	for _, dl := range byAddr {
		all = append(all, dl)
	}
	slices.SortFunc(all, func(a, b DisasmLine) int {
		switch {
		case a.Address < b.Address:
			return -1
		case a.Address > b.Address:
			return 1
		default:
			return 0
		}
	})

	split := len(all)
	for i, dl := range all {
		if dl.Address >= pc {
			split = i
			break
		}
	}
	start := max(0, split-maxDisasmBefore)
	end := min(len(all), split+maxDisasmFrom)
	if end-start > maxDisasmLines {
		end = start + maxDisasmLines
	}
	return slices.Clone(all[start:end])
}

// isAddrInDisasmStart reports whether addr matches the exact start of any
// disassembled instruction in lines.
func isAddrInDisasmStart(lines []DisasmLine, addr uint64) bool {
	for _, dl := range lines {
		if dl.Address == addr {
			return true
		}
	}
	return false
}

// disassembleAround fetches an aligned instruction window around pc using
// GDB/MI3 `-data-disassemble -- 5` (falling back to `-- 2`). Caller must hold
// s.gatherMu.
func (s *gdbSession) disassembleAround(ctx context.Context, pc uint64) []DisasmLine {
	if pc == 0 {
		return nil
	}
	pre := s.disasmQuery(ctx, "-a", pc, 0)
	var from []DisasmLine
	for _, span := range []uint64{192, 96, 48, 16} {
		from = s.disasmQuery(ctx, "-s", pc, pc+span)
		if len(from) > 0 {
			break
		}
	}
	merged := mergeDisasmWindows(pre, from, pc)
	for _, dl := range merged {
		s.knownInsns[dl.Address] = dl
	}
	return merged
}

func (s *gdbSession) disasmQuery(ctx context.Context, kind string, start, end uint64) []DisasmLine {
	var args string
	if kind == "-a" {
		args = "-a 0x" + strconv.FormatUint(start, 16)
	} else {
		args = "-s 0x" + strconv.FormatUint(start, 16) + " -e 0x" + strconv.FormatUint(end, 16)
	}
	for _, mode := range []string{"5", "2"} {
		if lines := s.disasmMode(ctx, args, mode); len(lines) > 0 {
			return lines
		}
	}
	return nil
}

func (s *gdbSession) disasmMode(ctx context.Context, args, mode string) []DisasmLine {
	rec, err := s.conn.command(ctx, "-data-disassemble "+args+" -- "+mode)
	if err != nil {
		return nil
	}
	return parseDisasm(rec.Line)
}

// isInstructionStart verifies that addr is the exact start of a machine
// instruction according to GDB's disassembler (`-- 2`), refusing mid-instruction
// addresses that would corrupt code if patched with 0xCC. Where GDB cannot
// disassemble at addr (no symbols), insnStartWithoutSymbols decides.
func (s *gdbSession) isInstructionStart(ctx context.Context, addr uint64) (bool, error) {
	if addr == 0 {
		return false, nil
	}
	s.gatherMu.Lock()
	_, known := s.knownInsns[addr]
	s.gatherMu.Unlock()
	if known {
		return true, nil
	}

	cctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	rec, err := s.conn.command(cctx, "-data-disassemble -a 0x"+strconv.FormatUint(addr, 16)+" -- 2")
	if err != nil {
		if _, ok := errors.AsType[*MIError](err); ok {
			return s.insnStartWithoutSymbols(addr), nil
		}
		return false, err
	}
	lines := parseDisasm(rec.Line)
	for _, dl := range lines {
		if dl.Address == addr {
			s.gatherMu.Lock()
			s.knownInsns[dl.Address] = dl
			s.gatherMu.Unlock()
			return true, nil
		}
		if dl.Address < addr && addr < dl.Address+uint64(len(dl.Bytes)) {
			return false, nil
		}
	}
	return false, nil
}

// insnStartWithoutSymbols answers for an address in the debugged binary's own
// segments from the file itself: the ELF entry point, or what the caller's
// InsnStart vouches for. It refuses everything while the load bias is unknown.
func (s *gdbSession) insnStartWithoutSymbols(addr uint64) bool {
	bias, ok := s.syms.loadBias()
	if !ok || addr < bias || !s.syms.inSegment(addr-bias) {
		return false
	}
	file := addr - bias
	return file == s.syms.entry || s.insnStart != nil && s.insnStart(file)
}
