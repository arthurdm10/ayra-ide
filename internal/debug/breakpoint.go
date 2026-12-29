package debug

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	maxBreakpointText   = 256
	maxBreakpointIgnore = 1_000_000
	maxTraceText        = 1024

	// traceTag starts every line a trace breakpoint makes GDB print.
	traceTag = "@ayra-ide-trace"
)

// ValidateBreakpoint checks what can be checked without a debugger: text
// limits, balanced brackets in the condition, the ignore-count range, a
// compilable log message and the shape of a trace. GDB still validates symbols when the breakpoint is
// inserted.
func ValidateBreakpoint(bp Breakpoint) error {
	if err := validateBreakpointText("condition", bp.Condition); err != nil {
		return err
	}
	if err := validateBreakpointText("log message", bp.LogMessage); err != nil {
		return err
	}
	if err := balancedBrackets(bp.Condition); err != nil {
		return fmt.Errorf("condition: %w", err)
	}
	if bp.IgnoreCount < 0 || bp.IgnoreCount > maxBreakpointIgnore {
		return fmt.Errorf("skip count must be between 0 and %d", maxBreakpointIgnore)
	}
	if bp.LogMessage != "" {
		if _, _, err := CompileLogMessage(bp.LogMessage); err != nil {
			return fmt.Errorf("log message: %w", err)
		}
	}
	return validateTrace(bp)
}

func validateTrace(bp Breakpoint) error {
	switch {
	case bp.TraceID == 0 && bp.TraceExprs == "":
		return nil
	case bp.TraceID == 0:
		return errors.New("trace has no ID")
	case bp.LogMessage != "":
		return errors.New("a breakpoint cannot both trace and log")
	case len(bp.TraceExprs) > maxTraceText:
		return errors.New("the trace columns are too long: use fewer or shorter ones")
	case strings.ContainsAny(bp.TraceExprs, "\x00\r"):
		return errors.New("trace expression contains an unsupported character")
	}
	exprs := strings.Split(bp.TraceExprs, "\n")
	if len(exprs) > MaxTraceValues {
		return fmt.Errorf("a trace has at most %d values", MaxTraceValues)
	}
	for _, e := range exprs {
		if strings.TrimSpace(e) == "" {
			return errors.New("empty trace expression")
		}
		if err := balancedBrackets(e); err != nil {
			return fmt.Errorf("trace expression %s: %w", e, err)
		}
	}
	return nil
}

func validateBreakpointText(what, s string) error {
	if len(s) > maxBreakpointText {
		return fmt.Errorf("%s is longer than %d bytes", what, maxBreakpointText)
	}
	if strings.ContainsAny(s, "\x00\r\n") {
		return fmt.Errorf("%s must be a single line", what)
	}
	return nil
}

// balancedBrackets reports mismatched () and [] outside quoted text.
func balancedBrackets(s string) error {
	var stack []byte
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '(':
			stack = append(stack, ')')
		case '[':
			stack = append(stack, ']')
		case ')', ']':
			if len(stack) == 0 || stack[len(stack)-1] != c {
				return fmt.Errorf("unmatched %q", c)
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) > 0 {
		return fmt.Errorf("missing %q", stack[len(stack)-1])
	}
	return nil
}

// CompileLogMessage turns a "{expr}" template into a GDB dprintf format and
// its argument expressions. Text is literal; {expr} prints expr in hex,
// {expr:d} as a signed decimal and {expr:s} as a C string; {{ and }} are
// literal braces. The format always ends in a newline. A backslash stays as it
// is, because -dprintf-insert escapes the format itself.
func CompileLogMessage(msg string) (format string, args []string, err error) {
	if strings.ContainsAny(msg, "\x00\r\n") {
		return "", nil, errors.New("must be a single line")
	}
	var b strings.Builder
	for i := 0; i < len(msg); i++ {
		switch c := msg[i]; c {
		case '{':
			if i+1 < len(msg) && msg[i+1] == '{' {
				b.WriteByte('{')
				i++
				continue
			}
			end := strings.IndexByte(msg[i+1:], '}')
			if end < 0 {
				return "", nil, errors.New(`unclosed "{"`)
			}
			verb, arg, err := compileLogExpr(msg[i+1 : i+1+end])
			if err != nil {
				return "", nil, err
			}
			b.WriteString(verb)
			args = append(args, arg)
			i += 1 + end
		case '}':
			if i+1 < len(msg) && msg[i+1] == '}' {
				b.WriteByte('}')
				i++
				continue
			}
			return "", nil, errors.New(`stray "}" (write "}}" for a literal brace)`)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('\n')
	return b.String(), args, nil
}

// compileLogExpr compiles the inside of one {…} placeholder.
func compileLogExpr(inner string) (verb, arg string, err error) {
	expr, suffix := inner, ""
	if i := strings.LastIndexByte(inner, ':'); i >= 0 && isLogSuffix(inner[i+1:]) {
		expr, suffix = inner[:i], strings.TrimSpace(inner[i+1:])
	}
	expr = strings.TrimSpace(expr)
	switch {
	case expr == "":
		return "", "", errors.New("empty {} expression")
	case strings.ContainsAny(expr, "\"{"):
		return "", "", fmt.Errorf("expression %q may not contain quotes or braces", expr)
	}
	switch suffix {
	case "":
		return "%#lx", "(unsigned long)(" + expr + ")", nil
	case "d":
		return "%ld", "(long)(" + expr + ")", nil
	case "s":
		return "%s", "(char*)(" + expr + ")", nil
	}
	return "", "", fmt.Errorf("unknown format %q after the colon (use d or s)", suffix)
}

// isLogSuffix reports whether s looks like a format letter rather than the
// rest of an expression such as the else branch of ?:.
func isLogSuffix(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && len(s) <= 2 && strings.IndexFunc(s, func(r rune) bool { return r < 'a' || r > 'z' }) < 0
}

// breakInsertCommand builds the MI command that inserts bp: -break-insert,
// or -dprintf-insert for a logpoint or a trace. Every free-text value is rejected if it
// holds NUL, CR or LF and quoted with miQuote.
func breakInsertCommand(bp Breakpoint) (string, error) {
	if err := ValidateBreakpoint(bp); err != nil {
		return "", err
	}
	var b strings.Builder
	var format string
	var args []string
	switch {
	case bp.LogMessage != "":
		var err error
		if format, args, err = CompileLogMessage(bp.LogMessage); err != nil {
			return "", err
		}
	case bp.TraceID != 0:
		format = fmt.Sprintf("%s %d", traceTag, bp.TraceID)
		for e := range strings.SplitSeq(bp.TraceExprs, "\n") {
			format += " %#lx"
			args = append(args, traceExpr(e))
		}
		format += "\n"
	}
	if format != "" {
		b.WriteString("-dprintf-insert")
	} else {
		b.WriteString("-break-insert")
	}
	if bp.Disabled {
		b.WriteString(" -d")
	}
	if bp.Condition != "" {
		b.WriteString(" -c " + miQuote(bp.Condition))
	}
	if bp.IgnoreCount > 0 {
		b.WriteString(" -i " + strconv.Itoa(bp.IgnoreCount))
	}
	fmt.Fprintf(&b, " --source %s --line %d", miQuote(bp.File), bp.Line)
	if format != "" {
		b.WriteString(" -- " + miQuote(format))
		for _, a := range args {
			b.WriteString(" " + miQuote(a))
		}
	}
	return b.String(), nil
}

// traceExpr is the integer GDB prints for one of Breakpoint.TraceExprs.
func traceExpr(expr string) string { return "(unsigned long)(" + expr + ")" }

// traceReader picks the lines trace breakpoints print out of GDB's console
// stream, joining a row that GDB splits over records.
type traceReader struct{ held string }

// owns reports whether console text belongs to a trace row.
func (r *traceReader) owns(text string) bool {
	return r.held != "" || strings.HasPrefix(text, traceTag+" ")
}

// drop forgets a row GDB abandoned because a value could not be read;
// recoverFailedLogpoint reports that pass.
func (r *traceReader) drop() { r.held = "" }

// take adds text, which r owns, and returns the hit once its line is complete.
func (r *traceReader) take(text string) (TraceHit, bool) {
	r.held += text
	if !strings.HasSuffix(r.held, "\n") {
		return TraceHit{}, false
	}
	fields := strings.Fields(strings.TrimPrefix(r.held, traceTag))
	r.held = ""
	if len(fields) == 0 {
		return TraceHit{}, false
	}
	id, err := strconv.ParseUint(fields[0], 10, 32)
	if err != nil {
		return TraceHit{}, false
	}
	hit := TraceHit{ID: uint32(id)}
	for _, f := range fields[1:] {
		v, err := strconv.ParseUint(f, 0, 64)
		if err != nil {
			return TraceHit{}, false
		}
		hit.Values = append(hit.Values, v)
	}
	return hit, true
}
