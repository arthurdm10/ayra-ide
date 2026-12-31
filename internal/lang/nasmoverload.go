package lang

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// paramRange is the argument counts one NASM %macro line accepts.
type paramRange struct {
	min, max int // max < 0: no upper limit
	rest     int // the greedy parameter, which holds several arguments, or 0
}

func (r paramRange) accepts(n int) bool { return n >= r.min && (r.max < 0 || n <= r.max) }

// macroHeader reports whether code opens a NASM macro body. named says whether
// the macro is called name, and spec is what follows its name.
func macroHeader(code, name string) (opens, named bool, spec string) {
	word, rest := splitFirstWord(code)
	defined, spec := splitFirstWord(rest)
	switch strings.ToLower(word) {
	case "%macro", "%imacro", "%rmacro", "%irmacro":
		// Even for %imacro the case must match: a rename leaves a definition in
		// another case alone, so it goes on taking the uses it takes now.
		return true, defined == name, spec
	}
	return false, false, ""
}

// parseParamRange reads "N", "N-M", "N-*", "N+" or "N-M+" from the start of
// spec; defaults may follow. A count written any other way is not read.
func parseParamRange(spec string) (paramRange, bool) {
	word, _ := splitFirstWord(spec)
	word, _, _ = strings.Cut(word, ",")
	word, greedy := strings.CutSuffix(strings.TrimSuffix(strings.ToLower(word), ".nolist"), "+")
	low, high, ranged := strings.Cut(word, "-")
	if !ranged {
		high = low
	}
	r := paramRange{max: -1}
	var err error
	if r.min, err = strconv.Atoi(low); err != nil {
		return paramRange{}, false
	}
	if high == "*" {
		return r, true
	}
	last, err := strconv.Atoi(high)
	if err != nil {
		return paramRange{}, false
	}
	if greedy {
		r.rest = last
	} else {
		r.max = last
	}
	return r, true
}

// macroOverloads returns the argument counts of every NASM macro called name,
// from all files, as an overload can be in an included one. It returns nil when
// they cannot tell a call from the instruction: there is none, a count is not a
// plain number, or name is also a %define.
func (idx *WorkspaceIndex) macroOverloads(name string) []paramRange {
	var out []paramRange
	for id, src := range idx.files {
		rules := idx.rulesOf(id)
		if rules == dialectGAS {
			continue
		}
		for _, st := range statements(rules, src) {
			word, rest := splitFirstWord(st.code)
			if defineDirectives[strings.ToLower(word)] {
				defined, _ := splitFirstWord(rest)
				defined, _, _ = strings.Cut(defined, "(")
				if strings.EqualFold(defined, name) {
					return nil
				}
			}
			if _, named, spec := macroHeader(st.code, name); named {
				r, ok := parseParamRange(spec)
				if !ok {
					return nil
				}
				out = append(out, r)
			}
		}
	}
	return out
}

// expandsMacro reports whether NASM expands a macro where its name has before
// and after around it in a statement. enclosing are the macros of the name whose
// bodies the statement is in, and rest is the greedy parameter of the innermost
// body, or 0. known is false when the text does not tell.
func expandsMacro(rules dialect, before, after string, rest int, overloads, enclosing []paramRange) (expands, known bool) {
	if len(overloads) == 0 {
		return false, false
	}
	label := strings.TrimSuffix(strings.TrimSpace(before), ":")
	if words := strings.Fields(label); len(words) > 0 {
		// A preprocessor directive, unlike "%1" or "%%label:", names the macro.
		if w := words[0]; len(w) > 1 && w[0] == '%' && unicode.IsLetter(rune(w[1])) {
			return false, false
		}
		// Only a label may stand before a call: "times 2 push" is not expanded.
		if len(words) > 1 {
			return false, true
		}
	}
	// "%{1:3}" and a greedy parameter stand for several arguments, but not in a
	// string, where NASM replaces nothing.
	code := unquoted(rules, after)
	if strings.Contains(code, "%{") && strings.Contains(code, ":") || rest > 0 && usesParam(code, rest) {
		return false, false
	}
	n := nasmArgCount(rules, after)
	accepted := func(ranges []paramRange) bool {
		return slices.ContainsFunc(ranges, func(r paramRange) bool {
			// NASM drops a trailing empty argument when nothing takes it.
			return r.accepts(n) || n > 1 && strings.HasSuffix(strings.TrimSpace(after), ",") && r.accepts(n-1)
		})
	}
	// NASM does expand another overload inside a macro of the same name.
	return accepted(overloads) && !accepted(enclosing), true
}

// unquoted returns s with a space for each character of its literals.
func unquoted(rules dialect, s string) string {
	q := quoteScanner{rules: rules}
	return strings.Map(func(r rune) rune {
		if q.quoted(r) {
			return ' '
		}
		return r
	}, s)
}

// usesParam reports whether text has the macro parameter n, as "%1" or "%{1}".
func usesParam(text string, n int) bool {
	num := strconv.Itoa(n)
	if strings.Contains(text, "%{"+num+"}") {
		return true
	}
	for _, after := range strings.Split(text, "%"+num)[1:] {
		if after == "" || after[0] < '0' || after[0] > '9' {
			return true
		}
	}
	return false
}

// nasmArgCount counts the arguments of a macro call. Unlike instruction
// operands they split at commas in brackets too, and only braces that open an
// argument group them.
func nasmArgCount(rules dialect, args string) int {
	args = strings.TrimSpace(args)
	if args == "" {
		return 0
	}
	q := quoteScanner{rules: rules}
	n, depth, atStart := 1, 0, true
	for _, r := range args {
		switch {
		case q.quoted(r):
		case r == '{' && (atStart || depth > 0):
			depth++
		case r == '}' && depth > 0:
			depth--
		case r == ',' && depth == 0:
			n++
			atStart = true
			continue
		}
		atStart = atStart && unicode.IsSpace(r)
	}
	return n
}
