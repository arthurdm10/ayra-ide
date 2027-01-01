package debug

import (
	"strconv"
	"strings"
)

// ControlField is one named bit field of a floating-point control or status register.
type ControlField struct {
	Name    string // "IM", "RC", "TOP"
	Value   uint64 // the field's bits, right-aligned
	Text    string // the value's meaning ("nearest", "64-bit"), or its decimal form
	Flag    bool   // a single bit, shown by name alone when set
	Changed bool   // differs from the previous stop
}

// Label is how a register lists the field: the name of a set flag, NAME=text
// for a multi-bit field, and "" for a clear flag, which is not listed.
func (f ControlField) Label() string {
	switch {
	case !f.Flag:
		return f.Name + "=" + f.Text
	case f.Value != 0:
		return f.Name
	}
	return ""
}

// ControlRegister is MXCSR, an x87 control/status word or a control register of a
// machine with its fields decoded, lowest bit first.
type ControlRegister struct {
	Name    string // "MXCSR", "FCW", "FSW", or "CR0" to "CR4" and "EFER"
	Value   uint64
	Changed bool
	Fields  []ControlField
}

// Summary lists the set flags by name and every multi-bit field as
// NAME=text, in bit order: "IM DM ZM OM UM PM RC=nearest".
func (r ControlRegister) Summary() string {
	labels := make([]string, 0, len(r.Fields))
	for _, f := range r.Fields {
		if l := f.Label(); l != "" {
			labels = append(labels, l)
		}
	}
	return strings.Join(labels, " ")
}

// controlBits places one field in a register. A width of 1 is a flag; values
// names a wider field's values from 0, and nil means decimal.
type controlBits struct {
	name       string
	bit, width uint
	values     []string
}

// controlLayout names a register and its fields.
type controlLayout struct {
	name   string
	fields []controlBits
}

// decode splits v into the fields of l. prev is its value at the previous stop,
// if hasPrev.
func (l controlLayout) decode(v, prev uint64, hasPrev bool) ControlRegister {
	fields := make([]ControlField, len(l.fields))
	for j, b := range l.fields {
		mask := uint64(1)<<b.width - 1
		fv := v >> b.bit & mask
		text := strconv.FormatUint(fv, 10)
		if b.values != nil {
			text = b.values[fv]
		}
		fields[j] = ControlField{
			Name:    b.name,
			Value:   fv,
			Text:    text,
			Flag:    b.width == 1,
			Changed: hasPrev && fv != prev>>b.bit&mask,
		}
	}
	return ControlRegister{Name: l.name, Value: v, Changed: hasPrev && v != prev, Fields: fields}
}

var (
	roundingModes    = []string{"nearest", "down", "up", "zero"}
	precisionModes   = []string{"24-bit", "reserved", "53-bit", "64-bit"}
	controlRegisters = [3]controlLayout{
		{"MXCSR", []controlBits{
			{"IE", 0, 1, nil}, {"DE", 1, 1, nil}, {"ZE", 2, 1, nil}, {"OE", 3, 1, nil}, {"UE", 4, 1, nil}, {"PE", 5, 1, nil},
			{"DAZ", 6, 1, nil},
			{"IM", 7, 1, nil}, {"DM", 8, 1, nil}, {"ZM", 9, 1, nil}, {"OM", 10, 1, nil}, {"UM", 11, 1, nil}, {"PM", 12, 1, nil},
			{"RC", 13, 2, roundingModes},
			{"FZ", 15, 1, nil},
		}},
		{"FCW", []controlBits{
			{"IM", 0, 1, nil}, {"DM", 1, 1, nil}, {"ZM", 2, 1, nil}, {"OM", 3, 1, nil}, {"UM", 4, 1, nil}, {"PM", 5, 1, nil},
			{"PC", 8, 2, precisionModes},
			{"RC", 10, 2, roundingModes},
		}},
		{"FSW", []controlBits{
			{"IE", 0, 1, nil}, {"DE", 1, 1, nil}, {"ZE", 2, 1, nil}, {"OE", 3, 1, nil}, {"UE", 4, 1, nil}, {"PE", 5, 1, nil},
			{"SF", 6, 1, nil}, {"ES", 7, 1, nil}, {"C0", 8, 1, nil}, {"C1", 9, 1, nil}, {"C2", 10, 1, nil},
			{"TOP", 11, 3, nil},
			{"C3", 14, 1, nil}, {"B", 15, 1, nil},
		}},
	}
)

// DecodeFPControl decodes the three registers from GDB's mxcsr, fctrl and
// fstat values. prev holds the previous stop's values; hasPrev false marks
// nothing as changed.
func DecodeFPControl(mxcsr, fctrl, fstat uint64, prev [3]uint64, hasPrev bool) []ControlRegister {
	values := [3]uint64{mxcsr, fctrl, fstat}
	regs := make([]ControlRegister, len(controlRegisters))
	for i, def := range controlRegisters {
		regs[i] = def.decode(values[i], prev[i], hasPrev)
	}
	return regs
}
