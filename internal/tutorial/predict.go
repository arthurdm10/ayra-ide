package tutorial

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Ask returns the first unpassed predict objective in step whose ask_at line
// holds the current live stop.
func Ask(step Step, in Inputs, passed map[string]bool) (Objective, bool) {
	if !in.Stopped {
		return Objective{}, false
	}
	for _, o := range step.Objectives {
		if passed[o.ID] || o.Check.Kind != "predict" || o.Check.AskAt == nil {
			continue
		}
		if matchesStop(*o.Check.AskAt, in) {
			return o, true
		}
	}
	return Objective{}, false
}

// ParseAnswer validates a learner's prediction input for c and returns its
// canonical string form: unsigned decimal for "value" and "uint", formatFloat's
// for "float", or "taken"/"not taken" for "branch". Integers are parsed as
// hexadecimal when prefixed with 0x/0X and decimal otherwise, never octal.
func ParseAnswer(c Check, input string) (string, error) {
	s := strings.TrimSpace(input)
	switch c.Answer {
	case "branch":
		if s == "taken" || s == "not taken" {
			return s, nil
		}
		return "", errors.New(`enter "taken" or "not taken"`)
	case "float":
		return parseFloat(s)
	case "value", "uint":
		if s == "" {
			return "", errors.New("enter a number (decimal or 0x hex)")
		}
		if strings.ContainsRune(s, '_') {
			return "", errors.New("underscores are not allowed")
		}
		if hex, ok := strings.CutPrefix(s, "0x"); ok {
			return parseHexUint64(hex)
		}
		if hex, ok := strings.CutPrefix(s, "0X"); ok {
			return parseHexUint64(hex)
		}
		if strings.HasPrefix(s, "-") {
			v, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return "", fmt.Errorf("invalid 64-bit signed integer: %q", s)
			}
			return strconv.FormatUint(uint64(v), 10), nil
		}
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return "", fmt.Errorf("invalid 64-bit integer: %q", s)
		}
		return strconv.FormatUint(v, 10), nil
	default:
		return "", fmt.Errorf("unknown prediction answer type %q", c.Answer)
	}
}

func parseHexUint64(hex string) (string, error) {
	if hex == "" {
		return "", errors.New("enter hex digits after 0x")
	}
	v, err := strconv.ParseUint(hex, 16, 64)
	if err != nil {
		return "", fmt.Errorf("invalid 64-bit hex value: \"0x%s\"", hex)
	}
	return strconv.FormatUint(v, 10), nil
}

// parseFloat reads a decimal number, "inf" or "nan". Hex is refused because it
// could mean either the value or its bits, and a comma because it could be a
// decimal point or a thousands separator.
func parseFloat(s string) (string, error) {
	if strings.Contains(s, ",") {
		return "", errors.New("use a point for decimals, as in 0.5, and no commas")
	}
	v, err := strconv.ParseFloat(s, 64)
	if errors.Is(err, strconv.ErrRange) {
		return "", fmt.Errorf("%s is too large for a double", s)
	}
	if err != nil || strings.ContainsAny(s, "xX_") {
		return "", errors.New("enter a decimal number, such as 0.1, -2 or 1e3")
	}
	if v == 0 {
		v = math.Abs(v) // -0 equals 0, so both are one answer
	}
	return formatFloat(v), nil
}

// formatFloat returns the shortest text that reads back as v. A whole number
// keeps ".0", which tells it apart from a stored integer answer.
func formatFloat(v float64) string {
	if a := math.Abs(v); math.IsNaN(v) || math.IsInf(v, 0) || a >= 1e16 || a != 0 && a < 1e-6 {
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// AnswerRight reports whether a learner's answer to c matches the actual one,
// both in the form ParseAnswer returns. Floats compare by value within
// c.Tolerance, so -0 equals 0, and NaN matches NaN.
func AnswerRight(c Check, answer, actual string) bool {
	if c.Answer != "float" {
		return answer == actual
	}
	a, errA := strconv.ParseFloat(answer, 64)
	b, errB := strconv.ParseFloat(actual, 64)
	if errA != nil || errB != nil {
		return false
	}
	return a == b || math.IsNaN(a) && math.IsNaN(b) || math.Abs(a-b) <= c.Tolerance
}

// ExplainPrediction returns the text to show for a revealed prediction: the
// one c has for this wrong answer, else c.Explain. answer is in the form
// ParseAnswer returns.
func ExplainPrediction(c Check, answer string, right bool) string {
	if text := c.WrongExplain[answer]; !right && text != "" {
		return text
	}
	return c.Explain
}

// Reveal returns the actual canonical answer for predict objective o when the
// current live stop shows it.
func Reveal(o Objective, in Inputs) (actual string, ok bool) {
	if !in.Stopped || o.Check.Kind != "predict" {
		return "", false
	}
	switch o.Check.Answer {
	case "branch":
		if in.Branch == nil {
			return "", false
		}
		if *in.Branch {
			return "taken", true
		}
		return "not taken", true
	case "value", "uint", "float":
		if o.Check.RevealAt != nil && !matchesStop(*o.Check.RevealAt, in) {
			return "", false
		}
		val, exists := in.Values[o.Check.Expr]
		if !exists {
			return "", false
		}
		if o.Check.Answer == "float" {
			return formatFloat(math.Float64frombits(val)), true
		}
		return strconv.FormatUint(val, 10), true
	default:
		return "", false
	}
}
