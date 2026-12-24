package lang

import (
	"strings"
	"unicode/utf8"
)

// SymbolKind classifies an outline or indexed assembly declaration.
type SymbolKind uint8

const (
	// SymbolSection identifies a section or segment declaration.
	SymbolSection SymbolKind = iota + 1
	// SymbolLabel identifies a global label definition.
	SymbolLabel
	// SymbolLocalLabel identifies a local label scoped to the preceding global label.
	SymbolLocalLabel
	// SymbolMacro identifies a macro or preprocessor define declaration.
	SymbolMacro
	// SymbolEqu identifies a constant definition (.equ, .set, equ, or =).
	SymbolEqu
)

// String returns the short human-readable kind name for k.
func (k SymbolKind) String() string {
	switch k {
	case SymbolSection:
		return "section"
	case SymbolLabel:
		return "label"
	case SymbolLocalLabel:
		return "local"
	case SymbolMacro:
		return "macro"
	case SymbolEqu:
		return "equ"
	default:
		return ""
	}
}

// Symbol represents one section, label, macro, or constant declaration.
type Symbol struct {
	DocID    string
	Name     string // without trailing ':'
	Parent   string // enclosing global label for SymbolLocalLabel
	Kind     SymbolKind
	Section  string // active section name (e.g. ".text", ".data", ".bss")
	Line     int    // 1-based
	Col      int    // 1-based
	Start    int    // 0-based rune start
	End      int    // 0-based rune end
	Comment  string // attached trailing or immediately preceding comment
	LineText string // trimmed source line
}

// IncludeRef records one GAS `.include "..."` or NASM `%include "..."` directive.
type IncludeRef struct {
	DocID  string
	Target string // raw quoted path inside the directive
	Line   int    // 1-based
	Col    int    // 1-based
	Start  int    // 0-based rune start of the quoted path interior
	End    int    // 0-based rune end of the quoted path interior
}

// ExtractOutline scans src for sections, global/local labels, macros, and
// numeric/constant definitions in both Intel/NASM and AT&T/GAS dialects.
func ExtractOutline(docID, src string) []Symbol {
	if src == "" {
		return nil
	}
	nasm := IsNASMSource(docID)

	var (
		symbols       []Symbol
		activeSection string
		lastGlobal    string
		prevComment   string
		lineStartRune int
		lineNum       int
	)

	for rawLine := range strings.SplitSeq(src, "\n") {
		lineNum++
		lineRunes := utf8.RuneCountInString(rawLine)
		trimmed := strings.TrimSpace(rawLine)

		// Track comment-only lines so the next declaration can attach them.
		if isCommentOnly(trimmed) {
			prevComment = cleanCommentText(trimmed)
			lineStartRune += lineRunes + 1
			continue
		}

		code, inlineComment := splitCodeAndComment(rawLine, nasm)
		codeTrim := strings.TrimSpace(code)
		if codeTrim == "" {
			prevComment = ""
			lineStartRune += lineRunes + 1
			continue
		}

		attachedComment := inlineComment
		if attachedComment == "" {
			attachedComment = prevComment
		}
		prevComment = ""

		// 1. Section directive: `section .text`, `.section .rodata`, `.text`, `.data`, `.bss`, `.rodata`
		if secName, colOff, ok := parseSectionDirective(rawLine, code); ok {
			activeSection = secName
			start := lineStartRune + colOff
			symbols = append(symbols, Symbol{
				DocID:    docID,
				Name:     secName,
				Kind:     SymbolSection,
				Section:  secName,
				Line:     lineNum,
				Col:      colOff + 1,
				Start:    start,
				End:      start + utf8.RuneCountInString(secName),
				Comment:  attachedComment,
				LineText: trimmed,
			})
			lineStartRune += lineRunes + 1
			continue
		}

		// 2. Macros: GAS `.macro NAME`, NASM `%macro NAME`, `%define NAME`
		if name, colOff, ok := parseMacroDirective(rawLine, code); ok {
			start := lineStartRune + colOff
			symbols = append(symbols, Symbol{
				DocID:    docID,
				Name:     name,
				Kind:     SymbolMacro,
				Section:  activeSection,
				Line:     lineNum,
				Col:      colOff + 1,
				Start:    start,
				End:      start + utf8.RuneCountInString(name),
				Comment:  attachedComment,
				LineText: trimmed,
			})
			lineStartRune += lineRunes + 1
			continue
		}

		// 3. Constants: GAS `.equ NAME, expr`, `.set NAME, expr`, NASM `NAME equ expr` / `NAME = expr`
		if name, colOff, ok := parseEquDirective(rawLine, code); ok {
			start := lineStartRune + colOff
			symbols = append(symbols, Symbol{
				DocID:    docID,
				Name:     name,
				Kind:     SymbolEqu,
				Section:  activeSection,
				Line:     lineNum,
				Col:      colOff + 1,
				Start:    start,
				End:      start + utf8.RuneCountInString(name),
				Comment:  attachedComment,
				LineText: trimmed,
			})
			lineStartRune += lineRunes + 1
			continue
		}

		// 4. Label definition: `name:` or `.local:` (outside quotes/comments)
		if name, colOff, ok := parseLabelDef(code); ok {
			kind := SymbolLabel
			parent := ""
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "@@") {
				kind = SymbolLocalLabel
				parent = lastGlobal
			} else {
				lastGlobal = name
			}
			start := lineStartRune + colOff
			symbols = append(symbols, Symbol{
				DocID:    docID,
				Name:     name,
				Parent:   parent,
				Kind:     kind,
				Section:  activeSection,
				Line:     lineNum,
				Col:      colOff + 1,
				Start:    start,
				End:      start + utf8.RuneCountInString(name),
				Comment:  attachedComment,
				LineText: trimmed,
			})
		}

		lineStartRune += lineRunes + 1
	}

	return symbols
}

// ExtractIncludes scans src for GAS `.include "..."` and NASM `%include "..."`
// / `%include '...'` directives, returning exact quote-interior rune offsets.
func ExtractIncludes(docID, src string) []IncludeRef {
	if src == "" {
		return nil
	}
	nasm := IsNASMSource(docID)

	var (
		refs          []IncludeRef
		lineStartRune int
		lineNum       int
	)
	for rawLine := range strings.SplitSeq(src, "\n") {
		lineNum++
		lineRunes := utf8.RuneCountInString(rawLine)
		code, _ := splitCodeAndComment(rawLine, nasm)
		trimmed := strings.TrimLeft(code, " \t")
		leadRunes := utf8.RuneCountInString(code) - utf8.RuneCountInString(trimmed)
		lower := strings.ToLower(trimmed)
		var rest string
		var kwLen int
		switch {
		case strings.HasPrefix(lower, ".include"):
			kwLen = len(".include")
			rest = trimmed[kwLen:]
		case strings.HasPrefix(lower, "%include"):
			kwLen = len("%include")
			rest = trimmed[kwLen:]
		}
		if rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
			afterWS := strings.TrimLeft(rest, " \t")
			wsRunes := utf8.RuneCountInString(rest) - utf8.RuneCountInString(afterWS)
			if len(afterWS) >= 2 && (afterWS[0] == '"' || afterWS[0] == '\'') {
				q := afterWS[0]
				if closeIdx := strings.IndexByte(afterWS[1:], q); closeIdx > 0 {
					target := afterWS[1 : 1+closeIdx]
					colOff := leadRunes + kwLen + wsRunes + 1
					start := lineStartRune + colOff
					refs = append(refs, IncludeRef{
						DocID:  docID,
						Target: target,
						Line:   lineNum,
						Col:    colOff + 1,
						Start:  start,
						End:    start + utf8.RuneCountInString(target),
					})
				}
			}
		}
		lineStartRune += lineRunes + 1
	}
	return refs
}

func isCommentOnly(trimmed string) bool {
	return strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//")
}

func cleanCommentText(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "//")
	s = strings.TrimPrefix(s, ";")
	s = strings.TrimPrefix(s, "#")
	return strings.TrimSpace(s)
}

// quoteScanner tracks string and character literals along one line: "...",
// '...' and NASM's `...`. A backslash escapes the next rune inside a literal,
// so GAS's \" does not end a string. NASM takes escapes only inside backticks,
// so with nasm set "C:\" is closed by its last quote. The zero value assumes
// escapes everywhere: for a NASM source that only treats more text as quoted,
// while the opposite guess would end a GAS string early.
type quoteScanner struct {
	quote rune
	esc   bool
	nasm  bool
}

// quoted consumes r and reports whether it belongs to a literal, delimiters
// included.
func (q *quoteScanner) quoted(r rune) bool {
	switch {
	case q.quote == 0:
		if r == '"' || r == '\'' || r == '`' {
			q.quote = r
			return true
		}
		return false
	case q.esc:
		q.esc = false
	case r == '\\' && (!q.nasm || q.quote == '`'):
		q.esc = true
	case r == q.quote:
		q.quote = 0
	}
	return true
}

// splitCodeAndComment splits line at its first comment marker (';', '#' or
// "//") outside a literal. nasm selects NASM's escape rules, see quoteScanner.
func splitCodeAndComment(line string, nasm bool) (code, comment string) {
	q := quoteScanner{nasm: nasm}
	for i, r := range line {
		if q.quoted(r) {
			continue
		}
		if r == ';' || r == '#' {
			return line[:i], cleanCommentText(line[i:])
		}
		if r == '/' && i+1 < len(line) && line[i+1] == '/' {
			return line[:i], cleanCommentText(line[i:])
		}
	}
	return line, ""
}

// SplitClangStatements splits a line of GAS source as Clang reads it: into
// trimmed, non-empty statements separated by ';', without '#', "//" and
// "/* */" comments. inBlock says the line starts inside a block comment, and
// open that it ends inside one.
func SplitClangStatements(line string, inBlock bool) (stmts []string, open bool) {
	var q quoteScanner
	var code strings.Builder
	flush := func() {
		if s := strings.TrimSpace(code.String()); s != "" {
			stmts = append(stmts, s)
		}
		code.Reset()
	}
	skip := 0 // end of the comment being skipped
	if inBlock {
		end := strings.Index(line, "*/")
		if end < 0 {
			return nil, true
		}
		skip = end + 2
	}
	for i, r := range line {
		if i < skip {
			continue
		}
		rest := line[i:]
		switch {
		case q.quoted(r):
			code.WriteRune(r)
		case r == ';':
			flush()
		case r == '#' || strings.HasPrefix(rest, "//"):
			flush()
			return stmts, false
		case strings.HasPrefix(rest, "/*"):
			end := strings.Index(rest[2:], "*/")
			if end < 0 {
				flush()
				return stmts, true
			}
			skip = i + 2 + end + 2
			code.WriteByte(' ')
		default:
			code.WriteRune(r)
		}
	}
	flush()
	return stmts, false
}

func parseSectionDirective(_, code string) (name string, colOff int, ok bool) {
	trimmed := strings.TrimLeft(code, " \t")
	lead := utf8.RuneCountInString(code) - utf8.RuneCountInString(trimmed)
	op, rest := splitFirstWord(trimmed)
	lower := strings.ToLower(op)
	switch lower {
	case ".text", ".data", ".bss", ".rodata":
		return lower, lead, true
	case "section", ".section", "segment":
		if rest == "" {
			return "", 0, false
		}
		sec, _ := splitFirstWord(rest)
		sec = strings.TrimSuffix(sec, ",")
		if sec == "" {
			return "", 0, false
		}
		idx := strings.Index(trimmed[len(op):], sec)
		col := lead + len(op)
		if idx >= 0 {
			col += utf8.RuneCountInString(trimmed[len(op) : len(op)+idx])
		}
		return sec, col, true
	}
	return "", 0, false
}

func parseMacroDirective(_, code string) (name string, colOff int, ok bool) {
	trimmed := strings.TrimLeft(code, " \t")
	lead := utf8.RuneCountInString(code) - utf8.RuneCountInString(trimmed)
	op, rest := splitFirstWord(trimmed)
	switch strings.ToLower(op) {
	case ".macro", "%macro", "%define", "%xdefine", "%idefine":
		if rest == "" {
			return "", 0, false
		}
		rawName, _ := splitFirstWord(rest)
		rawName = strings.TrimSuffix(rawName, ",")
		if i := strings.IndexByte(rawName, '('); i > 0 {
			rawName = rawName[:i]
		}
		if rawName == "" {
			return "", 0, false
		}
		idx := strings.Index(trimmed[len(op):], rawName)
		col := lead + len(op)
		if idx >= 0 {
			col += utf8.RuneCountInString(trimmed[len(op) : len(op)+idx])
		}
		return rawName, col, true
	}
	return "", 0, false
}

func parseEquDirective(_, code string) (name string, colOff int, ok bool) {
	trimmed := strings.TrimLeft(code, " \t")
	lead := utf8.RuneCountInString(code) - utf8.RuneCountInString(trimmed)
	fields := strings.Fields(trimmed)
	if len(fields) < 3 {
		return "", 0, false
	}
	opLower := strings.ToLower(fields[0])
	if opLower == ".equ" || opLower == ".set" {
		rawName := strings.TrimSuffix(fields[1], ",")
		if rawName == "" {
			return "", 0, false
		}
		idx := strings.Index(trimmed[len(fields[0]):], rawName)
		col := lead + len(fields[0])
		if idx >= 0 {
			col += utf8.RuneCountInString(trimmed[len(fields[0]) : len(fields[0])+idx])
		}
		return rawName, col, true
	}
	if strings.EqualFold(fields[1], "equ") || fields[1] == "=" {
		return fields[0], lead, true
	}
	return "", 0, false
}

func parseLabelDef(code string) (name string, colOff int, ok bool) {
	trimmed := strings.TrimLeft(code, " \t")
	lead := utf8.RuneCountInString(code) - utf8.RuneCountInString(trimmed)
	colon := findLabelColon(trimmed)
	if colon <= 0 {
		return "", 0, false
	}
	name = trimmed[:colon]
	if strings.HasPrefix(name, "%") || name == "." || strings.ContainsAny(name, "\"'") {
		return "", 0, false
	}
	return name, lead, true
}
