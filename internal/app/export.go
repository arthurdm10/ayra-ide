package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// RegisterFormat selects how register and trace values are formatted.
type RegisterFormat uint8

// Register display modes cycled by CycleRegisterFormat.
const (
	RegFmtHex  RegisterFormat = iota // 0x000000000000000F
	RegFmtDec                        // signed int64
	RegFmtUint                       // unsigned uint64
	RegFmtBin                        // 64-bit grouped binary
)

// String returns the short uppercase badge label for f.
func (f RegisterFormat) String() string {
	switch f {
	case RegFmtDec:
		return "DEC"
	case RegFmtUint:
		return "UINT"
	case RegFmtBin:
		return "BIN"
	default:
		return "HEX"
	}
}

// Next returns the next RegisterFormat in the cycle HEX -> DEC -> UINT -> BIN -> HEX.
func (f RegisterFormat) Next() RegisterFormat {
	switch f {
	case RegFmtHex:
		return RegFmtDec
	case RegFmtDec:
		return RegFmtUint
	case RegFmtUint:
		return RegFmtBin
	default:
		return RegFmtHex
	}
}

// FormatRegisterValue formats a 64-bit register value in the selected mode.
func FormatRegisterValue(v uint64, fmtMode RegisterFormat) string {
	switch fmtMode {
	case RegFmtDec:
		return strconv.FormatInt(int64(v), 10)
	case RegFmtUint:
		return strconv.FormatUint(v, 10)
	case RegFmtBin:
		bits := fmt.Sprintf("%064b", v)
		var b strings.Builder
		b.Grow(71)
		for i := 0; i < 64; i += 8 {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(bits[i : i+8])
		}
		return b.String()
	default:
		const digits = "0123456789ABCDEF"
		buf := [18]byte{'0', 'x'}
		for i := len(buf) - 1; i > 1; i-- {
			buf[i] = digits[v&0xF]
			v >>= 4
		}
		return string(buf[:])
	}
}

// FormatTraceValue formats a trace cell bits wide: signed at that width in
// DEC, unpadded in every format. A 1-bit value is a flag and has no sign.
func FormatTraceValue(v uint64, bits int, f RegisterFormat) string {
	switch f {
	case RegFmtDec:
		if bits > 1 {
			shift := 64 - bits
			return strconv.FormatInt(int64(v<<shift)>>shift, 10)
		}
		return strconv.FormatUint(v, 10)
	case RegFmtUint:
		return strconv.FormatUint(v, 10)
	case RegFmtBin:
		return "0b" + strconv.FormatUint(v, 2)
	default:
		return fmt.Sprintf("0x%X", v)
	}
}

// formatRegisterColumns writes v in each of modes, padding all but the last to
// the longest value its mode can produce.
func formatRegisterColumns(v uint64, modes []RegisterFormat) string {
	var b strings.Builder
	for i, m := range modes {
		if i == len(modes)-1 {
			b.WriteString(FormatRegisterValue(v, m))
			break
		}
		width := len("-9223372036854775808")
		switch m {
		case RegFmtHex:
			width = len("0x0000000000000000")
		case RegFmtBin:
			width = 64 + 7 // seven spaces between the bytes
		}
		fmt.Fprintf(&b, "%-*s  ", width, FormatRegisterValue(v, m))
	}
	return b.String()
}

// FormatRegistersText renders RFLAGS, any active Branch Explainer, and all
// registers as deterministic plain text suitable for clipboard export or
// headless snapshots. Each value is written once per mode, in aligned columns.
func FormatRegistersText(snap debug.Snapshot, modes ...RegisterFormat) string {
	var b strings.Builder
	if len(snap.Flags) > 0 {
		b.WriteString("RFLAGS: ")
		for i, f := range snap.Flags {
			if i > 0 {
				b.WriteByte(' ')
			}
			if f.Changed {
				b.WriteByte('*')
			}
			bit := 0
			if f.Set {
				bit = 1
			}
			fmt.Fprintf(&b, "%s=%d", f.Name, bit)
		}
		b.WriteByte('\n')
	}
	if br := snap.Branch; br != nil {
		verdict := "NOT TAKEN"
		if br.Taken {
			verdict = "TAKEN"
		}
		fmt.Fprintf(&b, "BRANCH: %s %s [%s | %s] %s\n", br.Mnemonic, br.Target, br.Condition, br.FlagState, verdict)
	}
	for _, r := range snap.Registers {
		mark := " "
		if r.Changed {
			mark = "*"
		}
		fmt.Fprintf(&b, "%s %-4s %s", mark, r.Name, formatRegisterColumns(r.Value, modes))
		if r.Changed {
			fmt.Fprintf(&b, " <- %s", formatRegisterColumns(r.PrevValue, modes))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// FormatFPControlLine renders one register as
// "* MXCSR 0x00001f80  IM DM ZM OM UM PM RC=nearest" ("*" when it changed, a
// space otherwise; MXCSR as 8 hex digits, FCW and FSW as 4).
func FormatFPControlLine(r debug.ControlRegister) string {
	mark := " "
	if r.Changed {
		mark = "*"
	}
	return fmt.Sprintf("%s %-5s %s  %s", mark, r.Name, FormatFPControlValue(r), r.Summary())
}

// FormatFPControlValue renders the register's hex value at its width.
func FormatFPControlValue(r debug.ControlRegister) string {
	digits := 4
	if r.Name == "MXCSR" {
		digits = 8
	}
	return fmt.Sprintf("0x%0*x", digits, r.Value)
}

// FormatSIMDText renders the floating-point control registers, then the SIMD
// vector registers decoded in format f, with `*` change markers matching
// FormatRegistersText.
func FormatSIMDText(regs []debug.SIMDRegister, fp []debug.ControlRegister, f debug.SIMDFormat) string {
	var b strings.Builder
	for _, r := range fp {
		b.WriteString(FormatFPControlLine(r))
		b.WriteByte('\n')
	}
	if len(fp) > 0 {
		b.WriteByte('\n')
	}
	for _, r := range regs {
		mark := " "
		if r.Changed {
			mark = "*"
		}
		lanes := debug.DecodeSIMDLanes(r.Bytes, f)
		fmt.Fprintf(&b, "%s %-6s [%s] %s\n", mark, r.Name, f.String(), strings.Join(lanes, "  "))
	}
	return b.String()
}

// FormatWatchpointsText renders active hardware watchpoints as plain text.
func FormatWatchpointsText(wps []debug.Watchpoint) string {
	if len(wps) == 0 {
		return ""
	}
	var b strings.Builder
	for _, wp := range wps {
		kind := "W"
		switch wp.Spec.Kind {
		case debug.WatchRead:
			kind = "R"
		case debug.WatchAccess:
			kind = "RW"
		}
		fmt.Fprintf(&b, "#%d [%s %dB] %s\n", wp.ID, kind, wp.Spec.Width, wp.Wrapped)
	}
	return b.String()
}

// FormatValuesText renders the watched values as plain text.
func FormatValuesText(values []ValueEntry) string {
	var b strings.Builder
	for _, e := range values {
		mark := " "
		if e.Changed {
			mark = "*"
		}
		text := e.Text
		if e.Err != "" {
			text = "error: " + e.Err
		}
		fmt.Fprintf(&b, "%s %s [%s] %s\n", mark, e.Expr, e.Kind, text)
	}
	return b.String()
}

// FormatStackText renders the $rsp-anchored stack slots with optional ELF symbols,
// at most debug.StackPreviewSlots of them.
func FormatStackText(snap debug.Snapshot) string {
	var b strings.Builder
	reg, _ := StackPointer(snap.WordSize)
	for _, slot := range snap.Stack[:min(len(snap.Stack), debug.StackPreviewSlots)] {
		fmt.Fprintf(&b, "[%s+0x%02x] 0x%016X  0x%016X", reg, slot.Offset, slot.Address, slot.Value)
		if slot.Symbol != "" {
			fmt.Fprintf(&b, "  <%s>", slot.Symbol)
		}
		b.WriteString(slot.TelescopeText())
		b.WriteByte('\n')
	}
	return b.String()
}

// FormatVMMapText renders /proc/<pid>/maps entries as aligned plain text.
func FormatVMMapText(maps []debug.ProcMap) string {
	var b strings.Builder
	for _, m := range maps {
		path := m.Path
		if path == "" {
			path = "[anonymous]"
		}
		fmt.Fprintf(&b, "0x%016X-0x%016X  %-4s  %s\n", m.Start, m.End, m.Perms, path)
	}
	return b.String()
}

// FormatMemoryText renders mem with the given byte grouping (1, 2, 4, or 8),
// optional ASCII column, and explicit `??` placeholders for unreadable gaps.
func FormatMemoryText(mem debug.MemoryRegion, group int, showASCII bool) string {
	if len(mem.Data) == 0 {
		return ""
	}
	if group != 1 && group != 2 && group != 4 && group != 8 {
		group = 1
	}
	const bytesPerRow = 16
	var b strings.Builder
	for row := 0; row < len(mem.Data); row += bytesPerRow {
		end := min(row+bytesPerRow, len(mem.Data))
		fmt.Fprintf(&b, "0x%016X  ", mem.Address+uint64(row))
		for i := row; i < end; i += group {
			gEnd := min(i+group, end)
			for j := i; j < gEnd; j++ {
				if j < len(mem.Valid) && mem.Valid[j] {
					fmt.Fprintf(&b, "%02X", mem.Data[j])
				} else {
					b.WriteString("??")
				}
			}
			b.WriteByte(' ')
		}
		if showASCII {
			b.WriteByte(' ')
			for i := row; i < end; i++ {
				if i >= len(mem.Valid) || !mem.Valid[i] {
					b.WriteByte('?')
				} else if c := mem.Data[i]; c >= 0x20 && c <= 0x7e {
					b.WriteByte(c)
				} else {
					b.WriteByte('.')
				}
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// FormatDisassemblyText renders disassembled instructions with unified breakpoint
// (`●`) and active instruction pointer (`▶`) markers.
func FormatDisassemblyText(lines []debug.DisasmLine, rip uint64, bpAddrs []uint64) string {
	var b strings.Builder
	for _, dl := range lines {
		bp := " "
		if slices.Contains(bpAddrs, dl.Address) {
			bp = "●"
		}
		pc := " "
		if dl.Address == rip {
			pc = "▶"
		}
		fmt.Fprintf(&b, "%s%s 0x%016X  %-24s  %s\n", bp, pc, dl.Address, dl.Opcodes, dl.Text)
	}
	return b.String()
}

// maxListingCopy bounds a copy of the static listing, which can hold millions
// of instructions.
const maxListingCopy = 10_000

// FormatListingText renders at most 10,000 instructions of a static listing
// around the instruction at index around (the first ones when it is negative).
// label names what was copied and says when that is only part of the listing.
func FormatListingText(d *toolchain.Disassembly, around int) (text, label string) {
	label = "disassembly"
	first, last := 0, len(d.Insns)
	if last > maxListingCopy {
		first = max(0, min(around-maxListingCopy/2, last-maxListingCopy))
		last = first + maxListingCopy
		label = fmt.Sprintf("disassembly (%d of %d instructions around the selection)", maxListingCopy, len(d.Insns))
	}
	var b strings.Builder
	for _, in := range d.Insns[first:last] {
		if in.Label != "" {
			fmt.Fprintf(&b, "%s:\n", in.Label)
		}
		fmt.Fprintf(&b, "0x%016X  %-24s  %s", in.Addr, in.Opcodes, in.Text)
		if note := in.SymbolNote(); note != "" {
			b.WriteString("  " + note)
		}
		b.WriteByte('\n')
	}
	return b.String(), label
}

// formatStepDelta builds a concise single-line `[step]` summary of registers
// and flags that changed on snap. Returns "" if nothing changed.
func formatStepDelta(snap debug.Snapshot) string {
	var parts []string
	for _, r := range snap.Registers {
		if r.Changed && r.Name != "RIP" {
			parts = append(parts, fmt.Sprintf("%s: 0x%x→0x%x", r.Name, r.PrevValue, r.Value))
		}
	}
	for _, f := range snap.Flags {
		if f.Changed {
			bit := 0
			if f.Set {
				bit = 1
			}
			parts = append(parts, fmt.Sprintf("%s: %d→%d", f.Name, 1-bit, bit))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("[step] 0x%x  %s", snap.RIP, strings.Join(parts, "  "))
}

// FormatHistoryText renders recorded stop-history entries as plain text.
func FormatHistoryText(entries []StopHistoryEntry) string {
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "#%d 0x%016X", e.Seq, e.RIP)
		if e.Line > 0 {
			fmt.Fprintf(&b, " (line %d)", e.Line)
		}
		if e.Insn != "" {
			fmt.Fprintf(&b, "  %s", e.Insn)
		}
		if s := e.Summary(); s != "" {
			fmt.Fprintf(&b, "  %s", s)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// FormatTraceText renders the trace table as tab-separated text under a header
// line, for pasting into a spreadsheet; "" when there is no trace.
func FormatTraceText(t TraceState, f RegisterFormat) string {
	if t.ID == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Hit")
	for _, col := range t.Columns {
		b.WriteString("\t" + col.Text)
	}
	b.WriteByte('\n')
	for _, row := range t.Rows {
		b.WriteString(strconv.Itoa(row.Hit))
		for i := range t.Columns {
			b.WriteString("\t" + t.Cell(row, i, f))
		}
		b.WriteByte('\n')
	}
	return b.String()
}
