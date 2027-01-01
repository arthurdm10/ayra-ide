package debug

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The text screen of a PC: ScreenRows rows of ScreenCols cells at screenAddr.
const (
	ScreenCols = 80
	ScreenRows = 25
	screenAddr = 0xb8000
)

// MachineState is what an emulated CPU adds to the registers of a program.
type MachineState struct {
	Bits      int               // 16, 32 or 64: how the CPU decodes the current instruction
	Protected bool              // CR0.PE
	Segments  []Segment         // CS, SS, DS, ES, FS, GS
	GDT, IDT  Segment           // only Base and Limit
	Control   []ControlRegister // CR0, CR2, CR3, CR4, EFER with named bits
	// Screen holds ScreenRows*ScreenCols cells, the character in the low byte and
	// its colors in the high one. It is nil if unreadable. Treat it as read-only.
	Screen []uint16
}

// Segment is a segment register with the descriptor the CPU loaded for it.
type Segment struct {
	Name     string
	Selector uint16
	Base     uint64
	Limit    uint32
	Flags    uint32 // the second word of the descriptor
}

const (
	descriptorLong = 1 << 21 // L: 64-bit code, in long mode
	descriptorBig  = 1 << 22 // D/B: 32-bit code or stack
	efLMA          = 1 << 10 // long mode is active
)

// Mode names the CPU mode, such as "16-bit real".
func (m *MachineState) Mode() string {
	switch {
	case m.Bits == 64:
		return "64-bit long"
	case m.Protected:
		return fmt.Sprintf("%d-bit protected", m.Bits)
	}
	return fmt.Sprintf("%d-bit real", m.Bits)
}

// only64 says that what is so only in 64-bit code.
func (m *MachineState) only64(what string) string {
	return fmt.Sprintf("%s only in 64-bit code, and this is %d-bit code", what, m.Bits)
}

// codeAddr returns the address of the instruction at offset rip.
func (m *MachineState) codeAddr(rip uint64) uint64 {
	if m.Bits == 64 {
		return rip
	}
	return uint64(uint32(m.Segments[0].Base + rip))
}

// codeOffset returns the offset to put into the instruction pointer for addr.
func (m *MachineState) codeOffset(addr uint64) uint64 {
	if m.Bits == 64 {
		return addr
	}
	return uint64(uint32(addr - m.Segments[0].Base))
}

// stackAddr returns the address of the top of the stack for the register rsp,
// of which a 16-bit stack uses only the low half.
func (m *MachineState) stackAddr(rsp uint64) uint64 {
	if m.Bits == 64 {
		return rsp
	}
	ss := m.Segments[1]
	if ss.Flags&descriptorBig == 0 {
		rsp &= 0xffff
	}
	return uint64(uint32(ss.Base + rsp))
}

var (
	reSegment = regexp.MustCompile(`(?m)^(CS|SS|DS|ES|FS|GS) *=([0-9a-f]{4}) ([0-9a-f]+) ([0-9a-f]{8}) ([0-9a-f]{8})`)
	reTable   = regexp.MustCompile(`(?m)^(GDT|IDT)= +([0-9a-f]+) ([0-9a-f]{8})`)
	reControl = regexp.MustCompile(`\b(CR0|CR2|CR3|CR4|EFER)=([0-9a-f]+)`)
	reWords   = regexp.MustCompile(`(?m)^[0-9a-f]+:((?: 0x[0-9a-f]{8})+)`)
)

// parseInfoRegisters reads the text of QEMU's `info registers`, whose addresses
// are wider in long mode. control holds the control registers by their
// lowercase names.
func parseInfoRegisters(text string) (m MachineState, control map[string]uint64, err error) {
	hex := func(s string) uint64 {
		v, _ := strconv.ParseUint(s, 16, 64) // the patterns match only digits
		return v
	}
	found := map[string]Segment{}
	for _, f := range reSegment.FindAllStringSubmatch(text, -1) {
		found[f[1]] = Segment{f[1], uint16(hex(f[2])), hex(f[3]), uint32(hex(f[4])), uint32(hex(f[5]))}
	}
	for _, name := range []string{"CS", "SS", "DS", "ES", "FS", "GS"} {
		if seg, ok := found[name]; ok {
			m.Segments = append(m.Segments, seg)
		} else if name == "CS" || name == "SS" {
			return MachineState{}, nil, errors.New("QEMU did not report the segment registers")
		}
	}
	for _, f := range reTable.FindAllStringSubmatch(text, -1) {
		table := Segment{Name: f[1], Base: hex(f[2]), Limit: uint32(hex(f[3]))}
		if f[1] == "GDT" {
			m.GDT = table
		} else {
			m.IDT = table
		}
	}
	control = map[string]uint64{}
	for _, f := range reControl.FindAllStringSubmatch(text, -1) {
		control[strings.ToLower(f[1])] = hex(f[2])
	}
	if len(control) != len(machineControl) {
		return MachineState{}, nil, errors.New("QEMU did not report the control registers")
	}
	m.Protected = control["cr0"]&1 != 0
	switch flags := m.Segments[0].Flags; {
	case control["efer"]&efLMA != 0 && flags&descriptorLong != 0:
		m.Bits = 64
	case flags&descriptorBig != 0:
		m.Bits = 32
	default:
		m.Bits = 16
	}
	return m, control, nil
}

var machineControl = []controlLayout{
	{"CR0", []controlBits{
		{"PE", 0, 1, nil}, {"MP", 1, 1, nil}, {"EM", 2, 1, nil}, {"TS", 3, 1, nil}, {"ET", 4, 1, nil}, {"NE", 5, 1, nil},
		{"WP", 16, 1, nil}, {"AM", 18, 1, nil}, {"NW", 29, 1, nil}, {"CD", 30, 1, nil}, {"PG", 31, 1, nil},
	}},
	{"CR2", nil},
	{"CR3", nil},
	{"CR4", []controlBits{
		{"VME", 0, 1, nil}, {"PVI", 1, 1, nil}, {"TSD", 2, 1, nil}, {"DE", 3, 1, nil}, {"PSE", 4, 1, nil}, {"PAE", 5, 1, nil},
		{"MCE", 6, 1, nil}, {"PGE", 7, 1, nil}, {"PCE", 8, 1, nil}, {"OSFXSR", 9, 1, nil}, {"OSXMMEXCPT", 10, 1, nil}, {"UMIP", 11, 1, nil},
		{"LA57", 12, 1, nil}, {"FSGSBASE", 16, 1, nil}, {"PCIDE", 17, 1, nil}, {"OSXSAVE", 18, 1, nil}, {"SMEP", 20, 1, nil}, {"SMAP", 21, 1, nil},
	}},
	{"EFER", []controlBits{
		{"SCE", 0, 1, nil}, {"LME", 8, 1, nil}, {"LMA", 10, 1, nil}, {"NXE", 11, 1, nil},
	}},
}

// decodeMachineControl decodes the control registers among regs, which are by
// lowercase name, as prev is.
func decodeMachineControl(regs, prev map[string]uint64, hasPrev bool) []ControlRegister {
	out := make([]ControlRegister, len(machineControl))
	for i, layout := range machineControl {
		name := strings.ToLower(layout.name)
		out[i] = layout.decode(regs[name], prev[name], hasPrev)
	}
	return out
}

// parseMonitorWords returns the 32-bit words of QEMU's `xp /wx` output as pairs
// of 16-bit cells.
func parseMonitorWords(text string) []uint16 {
	var out []uint16
	for _, line := range reWords.FindAllStringSubmatch(text, -1) {
		for word := range strings.FieldsSeq(line[1]) {
			v, _ := strconv.ParseUint(word, 0, 32) // the pattern matches only hex
			out = append(out, uint16(v), uint16(v>>16))
		}
	}
	return out
}

// readMachine asks QEMU for the state GDB does not know, and adds the control
// registers to raw. It returns nil without an error when this is no machine.
func (s *gdbSession) readMachine(ctx context.Context, raw map[string]uint64) (*MachineState, error) {
	if s.machineDir == "" {
		return nil, nil
	}
	text, err := s.captureConsole(ctx, "monitor info registers")
	if err != nil {
		return nil, fmt.Errorf("read the CPU state: %w", err)
	}
	m, control, err := parseInfoRegisters(text)
	if err != nil {
		return nil, err
	}
	for name, v := range control {
		raw[name] = v
	}
	// From physical memory, so paging does not matter.
	const words = ScreenRows * ScreenCols / 2
	text, err = s.captureConsole(ctx, fmt.Sprintf("monitor xp /%dwx %#x", words, screenAddr))
	if cells := parseMonitorWords(text); err == nil && len(cells) == ScreenRows*ScreenCols {
		m.Screen = cells
	}
	return &m, nil
}
