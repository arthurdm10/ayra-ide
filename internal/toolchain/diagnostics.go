package toolchain

import (
	"regexp"
	"strconv"
	"strings"
)

// Severity classifies a parsed assembler or linker diagnostic message.
type Severity uint8

// Supported diagnostic severities.
const (
	SeverityError Severity = iota + 1
	SeverityWarning
)

// String returns the lowercase label used in console rows and logs.
func (s Severity) String() string {
	switch s {
	case SeverityError:
		return "error"
	case SeverityWarning:
		return "warning"
	default:
		return "unknown"
	}
}

// Diagnostic represents a single structured error or warning parsed from
// assembler (GNU as / NASM -Xgnu) or linker (GNU ld) output.
type Diagnostic struct {
	File     string // as the tool printed it
	Line     int    // 1-based
	Col      int    // 1-based; 0 when the tool gave none
	Severity Severity
	Message  string
}

var (
	asmDiagRe = regexp.MustCompile(`^(.+?):(\d+):(?:(\d+):)? ?(?i:(fatal error|error|warning|fatal|panic)): (.*)$`)
	ldDiagRe  = regexp.MustCompile(`^(.+?):(\d+):\([^)]*\): (.*)$`)
)

// ParseDiagnostic parses one line of GNU as, NASM (-Xgnu), or GNU ld output
// into a Diagnostic. Trailing carriage returns are stripped. Lines without a
// valid positive line number (or with a non-positive column when present) and
// non-diagnostic header/context lines return false.
func ParseDiagnostic(line string) (Diagnostic, bool) {
	line = strings.TrimSuffix(line, "\r")

	if m := asmDiagRe.FindStringSubmatch(line); m != nil {
		lineNum, err := strconv.Atoi(m[2])
		if err != nil || lineNum < 1 {
			return Diagnostic{}, false
		}
		colNum := 0
		if m[3] != "" {
			c, err := strconv.Atoi(m[3])
			if err != nil || c < 1 {
				return Diagnostic{}, false
			}
			colNum = c
		}
		sev := SeverityError
		if strings.EqualFold(m[4], "warning") {
			sev = SeverityWarning
		}
		return Diagnostic{
			File:     m[1],
			Line:     lineNum,
			Col:      colNum,
			Severity: sev,
			Message:  m[5],
		}, true
	}

	if m := ldDiagRe.FindStringSubmatch(line); m != nil {
		lineNum, err := strconv.Atoi(m[2])
		if err != nil || lineNum < 1 {
			return Diagnostic{}, false
		}
		msg := m[3]
		sev := SeverityError
		if rest, ok := strings.CutPrefix(msg, "warning: "); ok {
			sev = SeverityWarning
			msg = rest
		}
		return Diagnostic{
			File:     m[1],
			Line:     lineNum,
			Severity: sev,
			Message:  msg,
		}, true
	}

	return Diagnostic{}, false
}
