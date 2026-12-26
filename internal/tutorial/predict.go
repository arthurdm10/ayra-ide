package tutorial

import (
	"errors"
	"fmt"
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
// canonical string form (unsigned decimal for "value", or "taken"/"not taken"
// for "branch"). Values are parsed as hexadecimal when prefixed with 0x/0X and
// decimal otherwise, never octal.
func ParseAnswer(c Check, input string) (string, error) {
	s := strings.TrimSpace(input)
	switch c.Answer {
	case "branch":
		if s == "taken" || s == "not taken" {
			return s, nil
		}
		return "", errors.New(`enter "taken" or "not taken"`)
	case "value":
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
	case "value":
		if o.Check.RevealAt != nil && !matchesStop(*o.Check.RevealAt, in) {
			return "", false
		}
		val, exists := in.Values[o.Check.Expr]
		if !exists {
			return "", false
		}
		return strconv.FormatUint(val, 10), true
	default:
		return "", false
	}
}
