package debug

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxDisasmBefore = 16
	maxDisasmFrom   = 48
	maxDisasmLines  = maxDisasmBefore + maxDisasmFrom

	maxInsnLen = 15
	// disasmNear is how many bytes before the program counter are disassembled
	// at every stop.
	disasmNear = 512
	// disasmChunk is how many bytes walkInsns asks for at once: up to as many
	// instructions, of some 110 bytes of text and the function's name each.
	disasmChunk = 2048
	// disasmWalkTime bounds the walk through a large function at a stop, which
	// leaves out the instructions before the program counter when it is over.
	disasmWalkTime = time.Second
)

var errNoFunction = errors.New("no function contains the address")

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
	pre := s.insnsBefore(ctx, pc, pc)
	var from []DisasmLine
	for _, span := range []uint64{192, 96, 48, 16} {
		from = s.disasmQuery(ctx, pc, pc+span)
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

// disasmQuery disassembles from start, which must be an instruction start, to end.
func (s *gdbSession) disasmQuery(ctx context.Context, start, end uint64) []DisasmLine {
	for _, mode := range []string{"5", "2"} {
		args := fmt.Sprintf("-s 0x%x -e 0x%x", start, end)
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

// insnsBefore returns the instructions that lead up to end in the function that
// holds addr, at least maxDisasmBefore of them if there are as many. x86 code
// cannot be read backward, so it goes forward from a place known to start an
// instruction: one seen before, or the start of the function. Caller must hold
// s.gatherMu.
func (s *gdbSession) insnsBefore(ctx context.Context, addr, end uint64) []DisasmLine {
	ctx, cancel := context.WithTimeout(ctx, disasmWalkTime)
	defer cancel()
	start, err := s.funcStart(ctx, addr)
	if err != nil || start >= end {
		return nil
	}
	if end-start <= disasmNear {
		return s.disasmQuery(ctx, start, end)
	}
	for near := end - disasmNear; near <= end-maxDisasmBefore*maxInsnLen; near++ {
		if _, known := s.knownInsns[near]; known {
			return s.disasmQuery(ctx, near, end)
		}
	}
	var last [maxDisasmBefore]uint64
	n := 0
	if err := s.walkInsns(ctx, start, end, func(dl DisasmLine) bool {
		last[n%len(last)] = dl.Address
		n++
		return true
	}); err != nil || n < len(last) {
		return nil
	}
	return s.disasmQuery(ctx, last[n%len(last)], end)
}

// funcStart returns the start of the function that GDB finds addr in.
func (s *gdbSession) funcStart(ctx context.Context, addr uint64) (uint64, error) {
	rec, err := s.conn.command(ctx, fmt.Sprintf("-data-disassemble -s 0x%x -e 0x%x -- 2", addr, addr+1))
	if err != nil {
		return 0, err
	}
	lines := parseDisasm(rec.Line)
	if len(lines) == 0 || lines[0].Func == "" || lines[0].Offset > addr {
		return 0, errNoFunction
	}
	return addr - lines[0].Offset, nil
}

// walkInsns calls visit for the instructions from start, which must be an
// instruction start, to end, until visit returns false. It asks for a piece at a
// time, so that no answer comes near miMaxLine.
func (s *gdbSession) walkInsns(ctx context.Context, start, end uint64, visit func(DisasmLine) bool) error {
	for size := uint64(disasmChunk); start < end; {
		rec, err := s.conn.command(ctx, fmt.Sprintf("-data-disassemble -s 0x%x -e 0x%x -- 2", start, start+min(size, end-start)))
		if err != nil {
			if _, refused := errors.AsType[*MIError](err); refused && size > 1 {
				size /= 2 // the piece may leave the mapping
				continue
			}
			return err
		}
		next := start
		for _, dl := range parseDisasm(rec.Line) {
			if !visit(dl) {
				return nil
			}
			next = dl.Address + uint64(len(dl.Bytes))
		}
		if next <= start {
			return nil
		}
		start = next
	}
	return nil
}

// isInstructionStart verifies that addr is the exact start of a machine
// instruction according to GDB's disassembler (`-- 2`), refusing mid-instruction
// addresses that would corrupt code if patched with 0xCC. Where GDB knows no
// function at addr (no symbols), insnStartWithoutSymbols decides.
func (s *gdbSession) isInstructionStart(ctx context.Context, addr uint64) (bool, error) {
	if addr == 0 {
		return false, nil
	}
	s.gatherMu.Lock()
	_, known := s.knownInsns[addr]
	shown := isAddrInDisasmStart(s.lastDisasm, addr)
	s.gatherMu.Unlock()
	if s.machineDir != "" {
		// Boot code loads other code over its own, so what was known may be gone.
		// GDB cannot tell either. The breakpoint does not change the memory.
		return shown || s.lines.starts(addr), nil
	}
	if known {
		return true, nil
	}

	cctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	start, err := s.funcStart(cctx, addr)
	found := false
	if err == nil {
		err = s.walkInsns(cctx, start, addr+1, func(dl DisasmLine) bool {
			if found = dl.Address == addr; found {
				s.gatherMu.Lock()
				s.knownInsns[addr] = dl
				s.gatherMu.Unlock()
			}
			return dl.Address < addr
		})
	}
	if _, refused := errors.AsType[*MIError](err); refused || errors.Is(err, errNoFunction) {
		return s.insnStartWithoutSymbols(addr), nil
	}
	return found, err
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
