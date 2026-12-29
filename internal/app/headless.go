package app

import (
	"cmp"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

// HeadlessSchema versions the JSON form of HeadlessSnapshot. Bump it when a
// field changes or disappears.
const HeadlessSchema = 1

// Hex64 is a 64-bit value written to JSON as "0x" + 16 lowercase hex digits,
// because JSON numbers lose precision above 2^53.
type Hex64 uint64

// MarshalJSON writes the quoted 16-digit form.
func (h Hex64) MarshalJSON() ([]byte, error) {
	return fmt.Appendf(nil, `"0x%016x"`, uint64(h)), nil
}

// UnmarshalJSON accepts only a "0x"-prefixed hex string.
func (h *Hex64) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("hex value: %w", err)
	}
	digits, ok := strings.CutPrefix(s, "0x")
	if !ok {
		return fmt.Errorf("hex value %q: missing 0x prefix", s)
	}
	v, err := strconv.ParseUint(digits, 16, 64)
	if err != nil {
		return fmt.Errorf("hex value %q: %w", s, err)
	}
	*h = Hex64(v)
	return nil
}

// HexBytes is a byte run written to JSON as two hex digits per byte, with
// "??" for a byte that could not be read.
type HexBytes struct {
	Data  []byte
	Valid []bool
}

// MarshalJSON writes the quoted digit string.
func (h HexBytes) MarshalJSON() ([]byte, error) {
	b := []byte{'"'}
	for i, v := range h.Data {
		if i < len(h.Valid) && !h.Valid[i] {
			b = append(b, "??"...)
		} else {
			b = hex.AppendEncode(b, []byte{v})
		}
	}
	return append(b, '"'), nil
}

// UnmarshalJSON rejects an odd-length string or a half-unknown byte.
func (h *HexBytes) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("hex bytes: %w", err)
	}
	if len(s)%2 != 0 {
		return errors.New("hex bytes: odd length")
	}
	h.Data, h.Valid = make([]byte, len(s)/2), make([]bool, len(s)/2)
	for i := range h.Data {
		pair := s[2*i : 2*i+2]
		if pair == "??" {
			continue
		}
		v, err := strconv.ParseUint(pair, 16, 8)
		if err != nil {
			return fmt.Errorf("hex bytes %q: %w", pair, err)
		}
		h.Data[i], h.Valid[i] = byte(v), true
	}
	return nil
}

// HeadlessSnapshot is the serializable debug state of the IDE, the form tools
// outside the window consume.
type HeadlessSnapshot struct {
	Schema      int                  `json:"schema"`
	Assembler   string               `json:"assembler"` // "gas", "nasm" or "clang"
	Syntax      string               `json:"syntax"`    // "intel" or "att"
	State       string               `json:"state"`     // "idle", "starting", "stopped", "running"
	Status      string               `json:"status"`    // status-bar text
	StopReason  string               `json:"stop_reason,omitempty"`
	Signal      string               `json:"signal,omitempty"`
	File        string               `json:"file,omitempty"`        // document of the stop
	Line        int                  `json:"line,omitempty"`        // 1-based
	Instruction string               `json:"instruction,omitempty"` // disassembly at RIP
	Registers   []HeadlessRegister   `json:"registers"`
	Flags       []HeadlessFlag       `json:"flags"`
	Stack       []HeadlessStackSlot  `json:"stack"`
	Memory      *HeadlessMemory      `json:"memory,omitempty"`
	Diagnostics []HeadlessDiagnostic `json:"diagnostics"`
	Console     []string             `json:"console"`
}

// HeadlessRegister is one general-purpose register, named in lower case.
type HeadlessRegister struct {
	Name    string `json:"name"`
	Value   Hex64  `json:"value"`
	Changed bool   `json:"changed,omitempty"`
}

// HeadlessFlag is one RFLAGS status bit.
type HeadlessFlag struct {
	Name string `json:"name"`
	Set  bool   `json:"set"`
}

// HeadlessStackSlot is one 8-byte stack slot above RSP.
type HeadlessStackSlot struct {
	Offset  int    `json:"offset"`
	Address Hex64  `json:"address"`
	Value   Hex64  `json:"value"`
	Symbol  string `json:"symbol,omitempty"`
}

// HeadlessMemory is the inspected memory range.
type HeadlessMemory struct {
	Expr    string   `json:"expr"`
	Address Hex64    `json:"address"`
	Bytes   HexBytes `json:"bytes"`
	Error   string   `json:"error,omitempty"`
}

// HeadlessDiagnostic is one build error or warning.
type HeadlessDiagnostic struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Col      int    `json:"col,omitempty"`
	Severity string `json:"severity"` // "error" or "warning"
	Message  string `json:"message"`
}

// String returns the state's name. The names are the "state" values of
// HeadlessSnapshot, so changing one requires a HeadlessSchema bump.
func (d DebugState) String() string {
	switch d {
	case DebugStarting:
		return "starting"
	case DebugStopped:
		return "stopped"
	case DebugRunning:
		return "running"
	default:
		return "idle"
	}
}

// NewHeadlessSnapshot copies the serializable part of s.
func NewHeadlessSnapshot(s StateSnapshot) HeadlessSnapshot {
	h := HeadlessSnapshot{
		Schema:      HeadlessSchema,
		Assembler:   string(s.Assembler),
		Syntax:      s.DisasmFlavor,
		State:       s.DebugState.String(),
		Status:      s.StatusText,
		StopReason:  s.Debug.StopReason,
		Signal:      s.Debug.Signal,
		Instruction: s.Debug.CurrentInsn,
		Registers:   []HeadlessRegister{},
		Flags:       []HeadlessFlag{},
		Stack:       []HeadlessStackSlot{},
		Diagnostics: []HeadlessDiagnostic{},
		Console:     append([]string{}, s.Logs...),
	}
	if s.ActiveLine > 0 {
		h.File, h.Line = s.ActiveRelPath, s.ActiveLine
	}
	for _, r := range s.Debug.Registers {
		h.Registers = append(h.Registers, HeadlessRegister{Name: strings.ToLower(r.Name), Value: Hex64(r.Value), Changed: r.Changed})
	}
	for _, f := range s.Debug.Flags {
		h.Flags = append(h.Flags, HeadlessFlag{Name: f.Name, Set: f.Set})
	}
	for _, sl := range s.Debug.Stack[:min(len(s.Debug.Stack), debug.StackPreviewSlots)] {
		h.Stack = append(h.Stack, HeadlessStackSlot{Offset: sl.Offset, Address: Hex64(sl.Address), Value: Hex64(sl.Value), Symbol: sl.Symbol})
	}
	if len(s.MemoryRegion.Data) > 0 || s.MemoryError != "" {
		m := s.MemoryRegion
		if s.MemoryError != "" {
			m = debug.MemoryRegion{} // what is left is an earlier read
		}
		// An unreadable byte serializes as "??", so it must be zero here too.
		data, valid := make([]byte, len(m.Data)), slices.Repeat([]bool{true}, len(m.Data))
		copy(valid, m.Valid)
		for i, ok := range valid {
			if ok {
				data[i] = m.Data[i]
			}
		}
		h.Memory = &HeadlessMemory{Expr: s.MemoryExpr, Address: Hex64(m.Address), Bytes: HexBytes{Data: data, Valid: valid}, Error: s.MemoryError}
	}
	for _, d := range s.Diagnostics {
		h.Diagnostics = append(h.Diagnostics, HeadlessDiagnostic{File: cmp.Or(d.DocID, d.File), Line: d.Line, Col: d.Col, Severity: d.Severity.String(), Message: d.Message})
	}
	return h
}

// FormatHeadlessText renders the same content for people.
func FormatHeadlessText(s StateSnapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "assembler: %s\nsyntax: %s\nstate: %s\nstatus: %s\n", s.Assembler, s.DisasmFlavor, s.DebugState, s.StatusText)
	if s.DebugState == DebugStopped {
		if s.ActiveLine > 0 {
			fmt.Fprintf(&b, "stop: %s:%d %s\n", s.ActiveRelPath, s.ActiveLine, s.Debug.StopReason)
		} else {
			fmt.Fprintf(&b, "stop: 0x%x %s\n", s.Debug.RIP, s.Debug.StopReason)
		}
	}
	section := func(title, body string) {
		if body = strings.TrimRight(body, "\n"); body != "" {
			fmt.Fprintf(&b, "== %s ==\n%s\n", title, body)
		}
	}
	if len(s.Debug.Registers) > 0 {
		section("registers", FormatRegistersText(s.Debug, RegFmtHex))
	}
	section("stack", FormatStackText(s.Debug))
	section("memory "+s.MemoryExpr, cmp.Or(s.MemoryError, FormatMemoryText(s.MemoryRegion, max(s.MemoryGroup, 1), s.MemoryASCII)))
	rows := make([]string, len(s.Diagnostics))
	for i, d := range s.Diagnostics {
		rows[i] = d.Row
	}
	section("diagnostics", strings.Join(rows, "\n"))
	section("console", strings.Join(s.Logs, "\n"))
	return b.String()
}
