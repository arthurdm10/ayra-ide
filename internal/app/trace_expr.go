package app

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// TraceColumn is one column of a trace table.
type TraceColumn struct {
	Text string // as the user wrote it
	Expr string // the debugger expression it stands for
	Bits int    // width of the value; 1 for a flag
}

var (
	traceLabel  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	traceNumber = regexp.MustCompile(`^(0[xX][0-9A-Fa-f]+|[0-9]+)$`)
	// An Intel operand is [sum]; an AT&T one is sum(base,index,scale).
	traceMemory = regexp.MustCompile(`^(?i:(byte|word|dword|qword)\s+(?:ptr\s+)?)?(?:\[(.*)\]|([^()\[\]]*)\(([^()]*)\))$`)

	traceFlagBits = map[string]int{"CF": 0, "PF": 2, "AF": 4, "ZF": 6, "SF": 7, "DF": 10, "OF": 11}
	traceSizes    = map[string]struct {
		cType string
		bits  int
	}{
		"byte": {"unsigned char", 8}, "word": {"unsigned short", 16},
		"dword": {"unsigned int", 32}, "qword": {"unsigned long", 64}, "": {"unsigned long", 64},
	}
)

// ParseTraceColumns turns a comma-separated column list such as
// "rcx, [rsi+rcx*8], ZF" into debugger expressions. Registers, status flags,
// Intel and AT&T memory operands and &label are translated; a column that
// contains '$' is a debugger expression already and is only checked for side
// effects. Errors say what to write instead where that is known.
func ParseTraceColumns(s string) ([]TraceColumn, error) {
	if strings.ContainsAny(s, "\x00\r\n") {
		return nil, errors.New("columns must be a single line")
	}
	if strings.TrimSpace(s) == "" {
		return nil, errors.New("write at least one column, such as rcx or [rsi]")
	}
	texts := splitTraceColumns(s)
	if len(texts) > debug.MaxTraceValues {
		return nil, fmt.Errorf("a trace has at most %d columns", debug.MaxTraceValues)
	}
	cols := make([]TraceColumn, 0, len(texts))
	for _, text := range texts {
		col, err := parseTraceColumn(text)
		if err != nil {
			return nil, err
		}
		cols = append(cols, col)
	}
	return cols, nil
}

// splitTraceColumns cuts s at the commas outside brackets.
func splitTraceColumns(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := range len(s) {
		switch s[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth <= 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

func parseTraceColumn(text string) (TraceColumn, error) {
	col := TraceColumn{Text: text, Bits: 64}
	if text == "" {
		return col, errors.New("empty column: remove the extra comma")
	}
	if err := debug.ValidateBreakpoint(debug.Breakpoint{Condition: text}); err != nil {
		return col, fmt.Errorf("column %s: %s", text, strings.TrimPrefix(err.Error(), "condition: "))
	}
	if strings.Contains(text, "$") {
		if strings.ContainsAny(text, "\"'{}") {
			return col, fmt.Errorf("column %s: must not contain quotes or braces", text)
		}
		if why := forbiddenIn(text); why != "" {
			return col, fmt.Errorf("column %s: %s", text, why)
		}
		col.Expr = text
		return col, nil
	}
	if bit, ok := traceFlagBits[strings.ToUpper(text)]; ok {
		col.Expr, col.Bits = fmt.Sprintf("$eflags>>%d&1", bit), 1
		return col, nil
	}
	if reg, ok := lang.LookupRegister(text); ok {
		var err error
		col.Expr, err = traceRegister(reg)
		col.Bits = reg.Bits
		return col, err
	}
	if label, ok := strings.CutPrefix(text, "&"); ok {
		var err error
		col.Expr, err = traceAddress(strings.TrimSpace(label), text)
		return col, err
	}
	if m := traceMemory.FindStringSubmatch(text); m != nil {
		var addr string
		var err error
		if strings.HasSuffix(text, "]") {
			addr, err = traceSum(m[2], text)
		} else {
			addr, err = traceATTAddress(m[3], m[4], text)
		}
		size := traceSizes[strings.ToLower(m[1])]
		col.Expr, col.Bits = "*("+size.cType+"*)("+addr+")", size.bits
		return col, err
	}
	if traceLabel.MatchString(text) {
		return col, fmt.Errorf("%s is not a register or flag: write [%s] for its value or &%s for its address", text, text, text)
	}
	return col, unreadableColumn(text)
}

func unreadableColumn(text string) error {
	return fmt.Errorf("cannot read column %s: use a register, a flag, or memory such as [rsi+rcx*8]", text)
}

// traceRegister reads narrow registers out of their 64-bit parent: GDB
// sign-extends $eax and does not know r8b.
func traceRegister(reg lang.RegisterInfo) (string, error) {
	switch {
	case reg.Parent == "rflags":
		return "$eflags&0xffffffff", nil // GDB cannot cast its flags type
	case reg.Bits > 64 || strings.HasPrefix(reg.Name, "k") || reg.Name == "fs" || reg.Name == "gs":
		return "", fmt.Errorf("%s cannot be traced: use general-purpose registers up to 64 bits", reg.Name)
	case reg.High8:
		// Unsigned: GDB 14 on Alpine shifts a negative value to 0.
		return "(unsigned long)$" + reg.Parent + ">>8&0xff", nil
	case reg.Bits < 64:
		return fmt.Sprintf("(long)$%s&%#x", reg.Parent, uint64(1)<<reg.Bits-1), nil
	}
	return "(long)$" + reg.Parent, nil
}

// traceAddress is the address of a label; GDB reads a bare label as its contents.
func traceAddress(label, column string) (string, error) {
	switch {
	case strings.HasPrefix(label, "."):
		return "", fmt.Errorf("%s is a local label, which the debugger cannot name: load its address into a register", label)
	case !traceLabel.MatchString(label):
		return "", unreadableColumn(column)
	}
	return "(long)&" + label, nil
}

// traceSum compiles the inside of an Intel memory operand, or an AT&T
// displacement: numbers, labels and optionally scaled registers joined by + and -.
func traceSum(s, column string) (string, error) {
	s = strings.TrimSpace(s)
	if rest, ok := cutWordFold(s, "rel"); ok {
		s = rest
	}
	var sum strings.Builder
	ripRelative, hasLabel := false, false
	for first := true; first || s != ""; first = false {
		sign := "+"
		// After the first term, s starts with the sign that ended the last one.
		if !first || strings.HasPrefix(s, "-") {
			sign, s = s[:1], s[1:]
		}
		end := strings.IndexAny(s, "+-")
		if end < 0 {
			end = len(s)
		}
		term := strings.TrimSpace(s[:end])
		s = s[end:]
		if sign == "+" && strings.EqualFold(strings.TrimPrefix(term, "%"), "rip") {
			ripRelative = true
			continue
		}
		expr, isNumber, err := traceTerm(term, column)
		if err != nil {
			return "", err
		}
		if sign == "-" && !isNumber {
			return "", unreadableColumn(column)
		}
		hasLabel = hasLabel || strings.HasPrefix(expr, "(long)&")
		sum.WriteString(sign + expr)
	}
	// The address of [rip+label] is the label's; without one, rip is a register.
	if ripRelative && !hasLabel {
		return "(long)$rip" + sum.String(), nil
	}
	return strings.TrimPrefix(sum.String(), "+"), nil
}

func cutWordFold(s, word string) (rest string, ok bool) {
	if len(s) > len(word) && strings.EqualFold(s[:len(word)], word) && (s[len(word)] == ' ' || s[len(word)] == '\t') {
		return strings.TrimSpace(s[len(word):]), true
	}
	return s, false
}

func traceTerm(term, column string) (expr string, isNumber bool, err error) {
	if left, right, ok := strings.Cut(term, "*"); ok {
		left, right = strings.TrimSpace(left), strings.TrimSpace(right)
		reg, scale := left, right
		if isTraceScale(left) {
			reg, scale = right, left
		}
		if !isTraceScale(scale) {
			return "", false, unreadableColumn(column)
		}
		info, ok := lang.LookupRegister(reg)
		if !ok {
			return "", false, unreadableColumn(column)
		}
		r, err := traceAddressRegister(info)
		if err != nil {
			return "", false, err
		}
		if reg == left {
			return r + "*" + scale, false, nil
		}
		return scale + "*" + r, false, nil
	}
	if traceNumber.MatchString(term) {
		if len(term) > 1 && (term[1] == 'x' || term[1] == 'X') {
			return term, true, nil
		}
		n, err := strconv.ParseUint(term, 10, 64) // GDB would read 010 as octal
		if err != nil {
			return "", false, unreadableColumn(column)
		}
		return strconv.FormatUint(n, 10), true, nil
	}
	if info, ok := lang.LookupRegister(term); ok {
		expr, err = traceAddressRegister(info)
		return expr, false, err
	}
	expr, err = traceAddress(term, column)
	return expr, false, err
}

func traceAddressRegister(info lang.RegisterInfo) (string, error) {
	expr, err := traceRegister(info)
	switch {
	case err != nil:
		return "", err
	case info.Bits < 32 || info.Parent == "rflags":
		return "", fmt.Errorf("%s cannot be used in an address: use a 32 or 64-bit register", info.Name)
	case info.Bits == 32:
		return "(" + expr + ")", nil
	}
	return expr, nil
}

func isTraceScale(s string) bool { return slices.Contains([]string{"1", "2", "4", "8"}, s) }

// traceATTAddress compiles disp(base,index,scale).
func traceATTAddress(disp, inner, column string) (string, error) {
	parts := strings.Split(inner, ",")
	if len(parts) > 3 {
		return "", unreadableColumn(column)
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	sum := strings.TrimSpace(disp)
	add := func(term string) {
		if sum != "" {
			sum += "+"
		}
		sum += term
	}
	if parts[0] != "" {
		add(parts[0])
	}
	if len(parts) > 1 && parts[1] != "" {
		scale := "1"
		if len(parts) == 3 && parts[2] != "" {
			scale = parts[2]
		}
		add(parts[1] + "*" + scale)
	}
	return traceSum(sum, column)
}
