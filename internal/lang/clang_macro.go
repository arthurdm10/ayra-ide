package lang

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// maxMacroStatements bounds the statements read from macros in one scan: macros
// that each use two others multiply.
const maxMacroStatements = 50_000

// maxMacroArgBytes bounds the argument text filled into macro bodies in one
// scan: an argument handed on twice doubles with each macro it goes through,
// in one statement or, around a ';', in two.
const maxMacroArgBytes = 4 << 20

var (
	clangMacroNameRe  = regexp.MustCompile(`^\s*([\w.$@]+)`)
	clangMacroParamRe = regexp.MustCompile(`^([\w.$@]+)(?::(\w+))?(?:\s*=\s*(.*))?`)
	// clangMacroUseRe matches what a macro body replaces: \name, \@ and \().
	clangMacroUseRe = regexp.MustCompile(`\\(\(\)|@|[A-Za-z_.$][\w.$]*)`)
	clangNamedArgRe = regexp.MustCompile(`^([\w.$@]+)\s*=\s*(.*)$`)
)

type clangMacro struct {
	name   string
	params []clangMacroParam
	body   []*clangStmt
	active bool // it is being read
}

type clangMacroParam struct {
	name, value string // value is the default
	vararg      bool   // it takes every argument that is left
}

// newClangMacro reads the operands of a .macro directive.
func newClangMacro(header string) *clangMacro {
	name := clangMacroNameRe.FindString(header)
	m := &clangMacro{name: strings.TrimSpace(name)}
	for _, param := range splitMacroArgs(header[len(name):]) {
		if p := clangMacroParamRe.FindStringSubmatch(param); p != nil {
			m.params = append(m.params, clangMacroParam{name: p[1], value: unquoteArg(p[3]), vararg: strings.EqualFold(p[2], "vararg")})
		}
	}
	return m
}

// macroBody adds at to the open macro, or closes it.
func (s *clangConstantScan) macroBody(directive, stmt string, at *clangStmt) {
	switch directive {
	case ".macro":
		s.depth++
	case ".endm", ".endmacro":
		if s.depth == 0 {
			if s.open.name != "" { // a label alone on a line would call it
				s.macros[s.open.name] = s.open
			}
			s.open = nil
			return
		}
		s.depth--
	}
	body := *at
	body.text = stmt
	s.open.body = append(s.open.body, &body)
}

// call reads the body of m as used by at with the arguments args. A macro that
// uses itself is read once, since .if conditions are not evaluated.
func (s *clangConstantScan) call(m *clangMacro, args string, at *clangStmt) {
	if m.active {
		return
	}
	m.active = true
	defer func() { m.active = false }()

	bound := m.bind(splitMacroArgs(args))
	for _, stmt := range m.body {
		text := clangMacroUseRe.ReplaceAllStringFunc(stmt.text, func(use string) string {
			switch use {
			case `\()`:
				return ""
			case `\@`:
				return "0"
			}
			arg, ok := bound[use[1:]]
			if !ok {
				return use
			}
			if s.argBytes += len(arg.value); s.argBytes > maxMacroArgBytes {
				return "" // the scan stops below
			}
			return arg.value
		})
		used := *stmt
		used.caller, used.args = at, bound
		// An argument can hold a separator.
		stmts, _ := SplitClangStatements(text, ClangNothing)
		for _, text := range stmts {
			if s.inMacros++; s.inMacros > maxMacroStatements || s.argBytes > maxMacroArgBytes {
				// The rest of the source must not become the body of a macro that
				// this one had begun to define.
				s.open, s.depth = nil, 0
				return
			}
			s.read(text, &used)
		}
	}
}

// clangArg is the value of a parameter in one use of a macro, and the arguments
// it came from: those from index first up to end of the count given, or none
// for a default.
type clangArg struct {
	value      string
	first, end int
	count      int
}

// bind returns the value of each parameter for the arguments args.
func (m *clangMacro) bind(args []string) map[string]clangArg {
	values := make(map[string]clangArg, len(m.params))
	for _, p := range m.params {
		values[p.name] = clangArg{value: p.value}
	}
	next := 0
	for i, arg := range args {
		if named := clangNamedArgRe.FindStringSubmatch(arg); named != nil {
			if _, ok := values[named[1]]; ok {
				values[named[1]] = clangArg{unquoteArg(named[2]), i, i + 1, len(args)}
				continue
			}
		}
		if next == len(m.params) {
			break
		}
		p := m.params[next]
		next++
		if p.vararg {
			values[p.name] = clangArg{strings.Join(args[i:], ", "), i, len(args), len(args)}
			break
		}
		if arg != "" {
			values[p.name] = clangArg{unquoteArg(arg), i, i + 1, len(args)}
		}
	}
	return values
}

// passed returns the part of the macro call that gave at the constant name used
// in part of at, and the number of characters before it. It is the whole call
// when no argument did, or when a parameter of the calling macro stands for
// several arguments of the call.
func (at *clangStmt) passed(part, name string) (string, int) {
	call := at.caller.code
	stmt, _ := stripLeadingLabels(call)
	stmt = stmt[len(firstWord(stmt)):]
	args := splitMacroArgs(stmt)
	for _, use := range clangMacroUseRe.FindAllStringSubmatch(part, -1) {
		arg := at.args[use[1]]
		if arg.end == 0 || arg.count != len(args) || symbolCol(arg.value, name) == 0 {
			continue
		}
		start, end := 0, len(call)-len(stmt)
		for i, written := range args[:arg.end] {
			end += strings.Index(call[end:], written)
			if i == arg.first {
				start = end
			}
			end += len(written)
		}
		return call[start:end], utf8.RuneCountInString(call[:start])
	}
	return call, 0
}

// splitMacroArgs splits macro arguments or parameters at commas, and at spaces
// that do not stand beside an operator: `1 len + 2` is `1` and `len + 2`.
func splitMacroArgs(s string) []string {
	const operators = "+-*/%&|^<>=~!"
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var (
		args  []string
		q     = quoteScanner{rules: dialectGAS}
		depth int
		start int
	)
	for i, r := range s {
		if i < start || q.quoted(r) {
			continue
		}
		switch r {
		case '(', '[':
			depth++
		case ')', ']':
			depth = max(depth-1, 0)
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		case ' ', '\t':
			before := strings.TrimSpace(s[start:i])
			after := strings.TrimLeft(s[i:], " \t")
			if depth > 0 || before == "" || after == "" || after[0] == ',' ||
				strings.ContainsRune(operators, rune(after[0])) || strings.ContainsRune(operators, rune(before[len(before)-1])) {
				continue
			}
			args = append(args, before)
			start = len(s) - len(after)
		}
	}
	return append(args, strings.TrimSpace(s[start:]))
}

// unquoteArg removes the quotes around a macro argument, as the assemblers do.
func unquoteArg(arg string) string {
	if len(arg) >= 2 && arg[0] == '"' && arg[len(arg)-1] == '"' {
		return arg[1 : len(arg)-1]
	}
	return arg
}
