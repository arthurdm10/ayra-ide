package app

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// The types of a watched value, as the folder's state file spells them.
const (
	ValueSigned   = "signed"
	ValueUnsigned = "unsigned"
	ValueHex      = "hex"
	ValueString   = "string"
	ValueArray    = "array"
)

const (
	// MaxValues is the most entries of the list of watched values.
	MaxValues = 32
	// MaxValueElements is the most elements of a watched array.
	MaxValueElements = 64

	maxValueExpr   = 256 // bytes
	maxValueString = 256 // bytes shown of a string
)

// ValueEntry is one watched value and what the last stop showed for it. Text and
// Err are both empty until it has been read.
type ValueEntry struct {
	workspace.SavedValue
	Kind    string // Type for display, with the shape of an array
	Text    string // the whole value; says so itself where a string was cut
	Err     string // why there is no value
	Changed bool   // Text differs from that of the stop before
}

func newValueEntry(v workspace.SavedValue) ValueEntry {
	kind := v.Type
	if v.Type == ValueArray {
		kind = fmt.Sprintf("%d × %dB", v.Count, v.Size)
	}
	return ValueEntry{SavedValue: v, Kind: kind}
}

// valueQuery is what the debugger is asked for a watched value: the value
// itself, or for a string or an array the address where it starts.
type valueQuery struct {
	expr string
	bits int
	// raw means that the user wrote the debugger expression, which could call a
	// function. The compiled ones cannot, and CheckExpr would refuse their
	// parentheses with a GDB that lacks may-call-functions.
	raw bool
}

// compileValue checks v, which can come from a file, and compiles it. The
// expression is one column of a trace, except that a bare label is the address
// of a string or an array, and that a memory operand stands for its address there.
func compileValue(v workspace.SavedValue) (valueQuery, error) {
	inMemory := v.Type == ValueString || v.Type == ValueArray
	switch {
	case !inMemory && v.Type != ValueSigned && v.Type != ValueUnsigned && v.Type != ValueHex:
		return valueQuery{}, errors.New("unknown type of value")
	case v.Type == ValueArray && (v.Count < 1 || v.Count > MaxValueElements):
		return valueQuery{}, fmt.Errorf("an array has 1 to %d elements", MaxValueElements)
	case v.Type == ValueArray && !slices.Contains([]int{1, 2, 4, 8}, v.Size):
		return valueQuery{}, errors.New("an element has 1, 2, 4 or 8 bytes")
	case v.Type != ValueArray && (v.Count != 0 || v.Size != 0):
		return valueQuery{}, errors.New("only an array has elements")
	case strings.TrimSpace(v.Expr) == "":
		return valueQuery{}, errors.New("write a register, a flag or memory, such as rsi or [msg]")
	case len(v.Expr) > maxValueExpr:
		return valueQuery{}, fmt.Errorf("the expression is longer than %d bytes", maxValueExpr)
	case len(splitTraceColumns(v.Expr)) > 1:
		return valueQuery{}, errors.New("write one expression at a time")
	}

	text := v.Expr
	_, isReg := lang.LookupRegister(text)
	_, isFlag := traceFlagBits[strings.ToUpper(text)]
	if inMemory && !isReg && !isFlag && traceLabel.MatchString(text) {
		text = "&" + text
	}
	cols, err := ParseTraceColumns(text)
	if err != nil {
		return valueQuery{}, err
	}
	q := valueQuery{expr: cols[0].Expr, bits: cols[0].Bits, raw: strings.Contains(text, "$")}
	if !inMemory || q.raw {
		return q, nil
	}
	if cast, addr, ok := strings.Cut(q.expr, "*)"); ok && strings.HasPrefix(cast, "*(") {
		q.expr = addr
	} else if q.bits < 32 {
		return valueQuery{}, fmt.Errorf("%s holds no address: use a 64-bit register, memory or a label", text)
	}
	return q, nil
}

// SetValue adds v to the watched values, or puts it in the place of old, which
// is the zero value otherwise. It returns why v cannot be watched.
func (c *Controller) SetValue(old, v workspace.SavedValue) error {
	v.Expr = strings.TrimSpace(v.Expr)
	if v.Type != ValueArray {
		v.Count, v.Size = 0, 0
	}
	if _, err := compileValue(v); err != nil {
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	at, same := indexValue(c.values, old), indexValue(c.values, v)
	switch {
	case same >= 0 && same != at:
		c.mu.Unlock()
		return fmt.Errorf("%s is already in the list with this type", v.Expr)
	case at < 0 && len(c.values) >= MaxValues:
		c.mu.Unlock()
		return fmt.Errorf("there can be %d values at most: remove one first", MaxValues)
	}
	c.values = slices.Clone(c.values)
	if at < 0 {
		c.values = append(c.values, newValueEntry(v))
	} else {
		c.values[at] = newValueEntry(v)
	}
	c.saveBreakpointsSoonLocked()
	c.refreshValuesLocked()
	c.mu.Unlock()
	c.notify()
	return nil
}

// RemoveValue stops watching v.
func (c *Controller) RemoveValue(v workspace.SavedValue) {
	c.mu.Lock()
	at := indexValue(c.values, v)
	if c.closed || at < 0 {
		c.mu.Unlock()
		return
	}
	c.values = slices.Delete(slices.Clone(c.values), at, at+1)
	c.saveBreakpointsSoonLocked()
	c.refreshValuesLocked()
	c.mu.Unlock()
	c.notify()
}

func indexValue(values []ValueEntry, v workspace.SavedValue) int {
	return slices.IndexFunc(values, func(e ValueEntry) bool { return e.SavedValue == v })
}

// loadValues returns the entries to watch of those a file has, and how many were
// left out because they are not valid, are there twice, or are too many.
func loadValues(saved []workspace.SavedValue) (values []ValueEntry, dropped int) {
	for i, v := range saved {
		if len(values) == MaxValues {
			return values, dropped + len(saved) - i
		}
		if _, err := compileValue(v); err != nil || indexValue(values, v) >= 0 {
			dropped++
			continue
		}
		values = append(values, newValueEntry(v))
	}
	return values, dropped
}

// savedValuesLocked is the list as the state file has it, nil when empty.
func (c *Controller) savedValuesLocked() []workspace.SavedValue {
	var out []workspace.SavedValue
	for _, e := range c.values {
		out = append(out, e.SavedValue)
	}
	return out
}

// clearValuesLocked forgets what the entries were, but not the entries, when a
// session ends.
func (c *Controller) clearValuesLocked() {
	c.valueSeq++
	c.valueSeen, c.valuePrev = nil, nil
	values := make([]ValueEntry, len(c.values))
	for i, e := range c.values {
		values[i] = newValueEntry(e.SavedValue)
	}
	c.values = values
}

// refreshValuesLocked reads the watched values again in the background if the
// program is stopped. An answer to an earlier call is dropped. Call it after a
// resume that failed too: no stop follows, and it cut short what was being read.
func (c *Controller) refreshValuesLocked() {
	c.valueSeq++
	if c.closed || c.dbg == nil || c.debugState != DebugStopped || len(c.values) == 0 {
		return
	}
	gen, seq, dbg, values := c.debugGen, c.valueSeq, c.dbg, c.values
	c.wg.Go(func() { c.readValues(gen, seq, dbg, values) })
}

// valuesStaleLocked reports that the answer seq of session gen is of no use: the
// program has moved on, or something newer is being read.
func (c *Controller) valuesStaleLocked(gen, seq uint64) bool {
	return c.closed || c.debugGen != gen || c.valueSeq != seq || c.debugState != DebugStopped
}

func (c *Controller) readValues(gen, seq uint64, dbg debug.Engine, values []ValueEntry) {
	stale := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.valuesStaleLocked(gen, seq)
	}
	out := slices.Clone(values)
	for i := range out {
		if stale() { // while a step key is held, the step should not wait for the rest
			return
		}
		e := &out[i]
		e.Text, e.Err, e.Changed = "", "", false
		q, err := compileValue(e.SavedValue)
		if err == nil && q.raw {
			err = dbg.CheckExpr(q.expr)
			if stale() { // what was checked is not what would be evaluated
				return
			}
		}
		var v uint64
		if err == nil {
			v, err = dbg.EvalAddress(q.expr)
		}
		if err == nil {
			e.Text, err = formatValue(dbg, e.SavedValue, q.bits, v)
		}
		if errors.Is(err, debug.ErrRunning) || errors.Is(err, debug.ErrNotActive) {
			return // the entry is fine; the next stop reads it
		}
		if err != nil {
			e.Err = err.Error()
		}
	}

	c.mu.Lock()
	if c.valuesStaleLocked(gen, seq) {
		c.mu.Unlock()
		return
	}
	c.valueSeen = make(map[workspace.SavedValue]string, len(out))
	for i := range out {
		e := &out[i]
		if e.Err != "" {
			continue
		}
		before, ok := c.valuePrev[e.SavedValue]
		e.Changed = ok && before != e.Text
		c.valueSeen[e.SavedValue] = e.Text
	}
	c.values, c.valueDone = out, seq
	c.mu.Unlock()
	c.notify()
}

// formatValue writes v, which is bits wide, or what is stored there when saved is
// a string or an array.
func formatValue(dbg debug.Engine, saved workspace.SavedValue, bits int, v uint64) (string, error) {
	switch saved.Type {
	case ValueSigned:
		return FormatTraceValue(v, bits, RegFmtDec), nil
	case ValueUnsigned:
		return FormatTraceValue(v, bits, RegFmtUint), nil
	case ValueString:
		return stringAt(dbg, v)
	case ValueArray:
		return arrayAt(dbg, v, saved.Count, saved.Size)
	}
	return FormatTraceValue(v, bits, RegFmtHex), nil
}

// stringAt quotes the C string at addr, and says so where it does not show all.
func stringAt(dbg debug.Engine, addr uint64) (string, error) {
	mem, err := dbg.ReadMemoryRange(addr, maxValueString+1)
	if err != nil {
		return "", err
	}
	for i, b := range mem.Data {
		switch {
		case !mem.Valid[i] && i == 0:
			return "", unreadableAt(addr)
		case !mem.Valid[i]:
			return fmt.Sprintf("%q… (unreadable from 0x%x)", mem.Data[:i], addr+uint64(i)), nil
		case b == 0:
			return strconv.Quote(string(mem.Data[:i])), nil
		}
	}
	return fmt.Sprintf("%q… (first %d bytes)", mem.Data[:min(len(mem.Data), maxValueString)], maxValueString), nil
}

// arrayAt writes the count elements at addr as signed decimals, with ?? for one
// that cannot be read.
func arrayAt(dbg debug.Engine, addr uint64, count, size int) (string, error) {
	mem, err := dbg.ReadMemoryRange(addr, count*size)
	if err != nil {
		return "", err
	}
	if !slices.Contains(mem.Valid, true) {
		return "", unreadableAt(addr)
	}
	var b strings.Builder
	b.WriteByte('[')
	for i := range len(mem.Data) / size {
		if i > 0 {
			b.WriteString(", ")
		}
		at := i * size
		if slices.Contains(mem.Valid[at:at+size], false) {
			b.WriteString("??")
			continue
		}
		var raw [8]byte
		copy(raw[:], mem.Data[at:at+size])
		b.WriteString(FormatTraceValue(binary.LittleEndian.Uint64(raw[:]), size*8, RegFmtDec))
	}
	b.WriteByte(']')
	return b.String(), nil
}

func unreadableAt(addr uint64) error {
	return fmt.Errorf("cannot read memory at 0x%x", addr)
}
