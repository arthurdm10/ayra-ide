package lang

import (
	"cmp"
	"iter"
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
// assembler decides how literals and comments are read; if it is "", docID's
// extension does.
func ExtractOutline(docID, src, assembler string) []Symbol {
	symbols, _ := extractSymbols(docID, src, dialectOf(assembler, docID))
	return symbols
}

// ExtractIncludes scans src for GAS `.include "..."` and NASM `%include "..."`
// / `%include '...'` directives, returning exact quote-interior rune offsets.
// assembler decides how literals and comments are read, as in ExtractOutline.
func ExtractIncludes(docID, src, assembler string) []IncludeRef {
	_, includes := extractSymbols(docID, src, dialectOf(assembler, docID))
	return includes
}

// extractSymbols returns the results of ExtractOutline and ExtractIncludes.
func extractSymbols(docID, src string, rules dialect) ([]Symbol, []IncludeRef) {
	return joinOutline(docID, []outlineFacts{readOutlineFacts(rules, src)}, []blockSize{{}})
}

// outlineFacts is what the outline and the includes need to know of a block of
// source. Places are relative to the block, and what the source above decides,
// such as the section, is left for joinOutline.
type outlineFacts struct {
	*outlineItems        // nil for most lines, which declare nothing
	comment       string // stands on its own at the end, for the declaration below
	goesOn        bool   // so does the comment above the block
}

// outlineItems are the declarations of a block.
type outlineItems struct {
	symbols  []Symbol
	includes []IncludeRef
	// commented is how many of symbols get the comment above the block.
	commented int
}

// readOutlineFacts reads the facts of block.
func readOutlineFacts(rules dialect, block string) outlineFacts {
	facts := outlineFacts{goesOn: true}
	var items outlineItems
	for ln := range codeLines(rules, block) {
		attached := commentText(ln.comment, ln.block)
		if ln.isBlank() {
			// Remember a comment-only line so the next declaration can attach it.
			// The lines of a block comment without text, such as " */", keep it, and
			// so does the rest of a comment that may have begun beside code.
			if !ln.goesOn && (attached != "" || !ln.block) {
				facts.comment, facts.goesOn = attached, false
			}
			continue
		}
		before := len(items.symbols)
		attached = cmp.Or(attached, facts.comment)
		for _, st := range ln.stmts {
			items.addSymbols(&ln, st, attached)
			items.addInclude(&ln, st)
		}
		if facts.goesOn && attached == "" {
			items.commented = len(items.symbols) - before
		}
		facts.comment, facts.goesOn = "", false
	}
	if len(items.symbols) > 0 || len(items.includes) > 0 {
		found := items // so that a line without any costs no allocation
		facts.outlineItems = &found
	}
	return facts
}

// addSymbols adds what st declares. comment is attached to it.
func (o *outlineItems) addSymbols(ln *codeLine, st statement, comment string) {
	// A label is followed by the rest of its statement, which can declare more.
	for code, col, more := st.code, st.col, true; more; {
		sym := Symbol{Comment: comment}
		var (
			colOff int
			ok     bool
		)
		more = false
		// 1. Section directive: `section .text`, `.section .rodata`, `.text`, `.data`, `.bss`, `.rodata`
		// 2. Macros: GAS `.macro NAME`, NASM `%macro NAME`, `%define NAME`
		// 3. Constants: GAS `.equ NAME, expr`, `.set NAME, expr`, NASM `NAME equ expr` / `NAME = expr`
		// 4. Label definition: `name:` or `.local:` (outside quotes/comments)
		if sym.Name, colOff, ok = parseSectionDirective(code); ok {
			sym.Kind = SymbolSection
		} else if sym.Name, colOff, ok = parseMacroDirective(code); ok {
			sym.Kind = SymbolMacro
		} else if sym.Name, colOff, ok = parseEquDirective(code); ok {
			sym.Kind = SymbolEqu
		} else if sym.Name, colOff, ok = parseLabelDef(code); ok {
			more = true
			sym.Kind = SymbolLabel
			if isLocalName(sym.Name) {
				sym.Kind = SymbolLocalLabel
			}
		} else {
			break
		}
		colOff += col
		sym.Line, sym.Col, sym.LineText = ln.at(colOff)
		sym.LineText = strings.TrimSpace(sym.LineText)
		sym.Start = ln.start + colOff
		sym.End = sym.Start + utf8.RuneCountInString(sym.Name)
		o.symbols = append(o.symbols, sym)
		if more {
			_, code, _ = strings.Cut(code, ":")
			col = colOff + utf8.RuneCountInString(sym.Name) + 1
		}
	}
}

// addInclude adds the file that st includes, if it does.
func (o *outlineItems) addInclude(ln *codeLine, st statement) {
	code := st.code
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
				colOff := st.col + leadRunes + kwLen + wsRunes + 1
				start := ln.start + colOff
				line, col, _ := ln.at(colOff)
				o.includes = append(o.includes, IncludeRef{
					Target: target,
					Line:   line,
					Col:    col,
					Start:  start,
					End:    start + utf8.RuneCountInString(target),
				})
			}
		}
	}
}

// joinOutline puts the facts of a source's blocks, whose sizes are given,
// together. The slices it returns are new.
func joinOutline(docID string, blocks []outlineFacts, sizes []blockSize) (symbols []Symbol, includes []IncludeRef) {
	var (
		section, global string // the last ones
		comment         string // the one above the block
		at              blockSize
	)
	for i := range blocks {
		facts := &blocks[i]
		if items := facts.outlineItems; items != nil {
			for j, sym := range items.symbols {
				switch sym.Kind {
				case SymbolSection:
					section = sym.Name
				case SymbolLabel:
					global = sym.Name
				case SymbolLocalLabel:
					sym.Parent = global
				}
				if j < items.commented {
					sym.Comment = comment
				}
				sym.DocID, sym.Section = docID, section
				sym.Line += at.lines
				sym.Start += at.runes
				sym.End += at.runes
				symbols = append(symbols, sym)
			}
			for _, inc := range items.includes {
				inc.DocID = docID
				inc.Line += at.lines
				inc.Start += at.runes
				inc.End += at.runes
				includes = append(includes, inc)
			}
		}
		if !facts.goesOn {
			comment = facts.comment
		}
		at.add(sizes[i])
	}
	return symbols, includes
}

// commentText returns the text of comment, as found in codeLine.comment, without
// its markers.
func commentText(comment string, block bool) string {
	if block {
		return strings.Trim(comment, "/* \t\r")
	}
	s := strings.TrimSpace(comment)
	if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
		return strings.TrimSpace(s[1:])
	}
	s = strings.TrimPrefix(s, "//")
	s = strings.TrimPrefix(s, ";")
	s = strings.TrimPrefix(s, "#")
	return strings.TrimSpace(s)
}

// dialect says how the assembler that builds a source reads its literals,
// comments, statements and local labels, see dialectOf.
type dialect uint8

const (
	dialectNeutral dialect = iota // no assembler given, and the name does not tell
	dialectGAS                    // GAS and Clang
	dialectNASM
)

// quoteScanner tracks string and character literals along one line: "...",
// '...' and NASM's `...`. A backslash escapes the next rune inside a literal,
// so GAS's \" does not end a string. NASM takes escapes only inside backticks,
// so "C:\" is closed by its last quote there. In GAS a ' starts one character
// or one escape, and the closing ' may be missing: 'a and '\n are complete, so
// what follows them is code again. In NASM '...' is a string of
// any length. The zero value is for sources whose dialect neither an assembler
// nor the name tells. It assumes escapes everywhere and '...' of any length:
// that only treats more text as quoted, while the opposite guess would end a
// string early.
type quoteScanner struct {
	rules    dialect
	quote    rune // the open literal's quote, or 0
	esc      bool
	mayClose bool // a GAS character has just ended, so a ' now belongs to it
}

// quoted consumes r and reports whether it belongs to a literal, delimiters
// included.
func (q *quoteScanner) quoted(r rune) bool {
	closing := q.mayClose && r == '\''
	q.mayClose = false
	character := q.rules == dialectGAS && q.quote == '\''
	switch {
	case closing:
	case q.quote == 0:
		if r == '"' || r == '\'' || r == '`' {
			q.quote = r
			return true
		}
		return false
	case r == '\\' && !q.esc && (q.rules != dialectNASM || q.quote == '`'):
		q.esc = true
	case character:
		q.quote, q.esc, q.mayClose = 0, false, true
	case q.esc:
		q.esc = false
	case r == q.quote:
		q.quote = 0
	}
	return true
}

// maskLiterals replaces each character of the literals in s that start with one
// of quotes by a 0. A character literal so becomes a number, as in GAS, whose
// rules it uses.
func maskLiterals(s, quotes string) string {
	q := quoteScanner{rules: dialectGAS}
	return strings.Map(func(r rune) rune {
		quote := cmp.Or(q.quote, r)
		if q.quoted(r) && strings.ContainsRune(quotes, quote) {
			return '0'
		}
		return r
	}, s)
}

// textClass is what a codeScanner takes one character for.
type textClass uint8

const (
	textCode textClass = iota
	textLiteral
	textComment      // from its marker to the end of the line
	textBlockComment // "/*", "*/" and all between, line ends included
	textSeparator    // ends a statement
)

type blockState uint8

const (
	blockNone    blockState = iota
	blockOpening            // the '*' of "/*" comes next
	blockInside
	blockClosing // the '/' of "*/" comes next
)

// codeScanner tells the code, literals, comments and statement separators of a
// source apart. It is the only place that knows the comment and separator
// markers of each dialect:
//   - NASM: ';' starts a comment. '#', "//" and "/*" are code. A '\' that ends
//     a line joins the next one to it, also inside a comment or literal.
//   - GAS and Clang: '#' and "//" start a comment, as does a '/' that a
//     statement would begin with; "/*" and "*/" enclose one; ';' separates
//     statements. The two differ only on text that one of them rejects.
//   - neutral: ';', '#' and "//" start a comment.
//
// Markers inside literals do not count.
type codeScanner struct {
	quoteScanner
	block       blockState
	lineComment bool
	stmt        stmtState
	continued   bool // the next line goes on with this one
	// joinStrings lets a GAS "..." go on over line ends until it is closed, as
	// the assemblers do. Only the formatter and SplitClangStatements ask for it:
	// while a string is being typed, the source below it should not turn into one.
	joinStrings bool
	begins      bool // the last character read was the first of a literal or comment
}

// stmtState is how far a codeScanner has read into a statement. GAS takes a '/'
// for a comment where a statement would begin, which is also after a label.
type stmtState uint8

const (
	stmtStart   stmtState = iota
	stmtWord              // in the first word, which is a label if ':' follows
	stmtWordEnd           // in the space after it
	stmtBody              // a '/' is an operator
)

func newCodeScanner(rules dialect) codeScanner {
	return codeScanner{quoteScanner: quoteScanner{rules: rules}}
}

// startLine forgets what ends with a line, which is all but a block comment,
// unless the line before goes on.
func (s *codeScanner) startLine() {
	if s.joinsString() {
		s.esc = false
		return
	}
	if s.continued {
		s.continued = false
		return
	}
	s.quoteScanner = quoteScanner{rules: s.rules}
	s.lineComment = false
	if s.block == blockNone { // a statement goes on after a comment that spans lines
		s.stmt = stmtStart
	}
}

// joinsString reports whether an open string goes on over the line end.
func (s *codeScanner) joinsString() bool {
	return s.joinStrings && s.rules == dialectGAS && s.quote == '"'
}

// endsLine reports whether next, as passed to step, ends the line.
func endsLine(next rune) bool { return next == 0 || next == '\n' || next == '\r' }

// step consumes r and classifies it. next is the character after it, or 0. A
// caller may skip characters that are letters, digits, '_' or '.' and follow
// another one of code.
func (s *codeScanner) step(r, next rune) textClass {
	s.begins = false
	if r == '\n' {
		s.startLine()
		switch {
		case s.block != blockNone:
			return textBlockComment
		case s.lineComment:
			return textComment
		case s.quote != 0:
			return textLiteral
		}
		return textCode
	}
	if r == '\\' && s.rules == dialectNASM && endsLine(next) {
		s.continued = true
		switch {
		case s.lineComment:
			return textComment
		case s.quote != 0:
			return textLiteral // but no escape: NASM removes this '\'
		}
		return textCode
	}
	switch {
	case s.lineComment:
		return textComment
	case s.block == blockOpening:
		s.block = blockInside
		return textBlockComment
	case s.block == blockClosing:
		s.block = blockNone
		return textBlockComment
	case s.block == blockInside:
		if r == '*' && next == '/' {
			s.block = blockClosing
		}
		return textBlockComment
	}

	inLiteral := s.quote != 0 || s.mayClose && r == '\''
	if s.quoted(r) {
		s.begins, s.stmt = !inLiteral, stmtBody
		return textLiteral
	}
	gas := s.rules == dialectGAS
	switch {
	case gas && r == ';':
		s.stmt = stmtStart
		return textSeparator
	case gas && r == '/' && next == '*':
		s.block, s.begins = blockOpening, true
		return textBlockComment
	case r == ';',
		r == '#' && s.rules != dialectNASM,
		r == '/' && next == '/' && s.rules != dialectNASM,
		r == '/' && gas && s.stmt == stmtStart:
		s.lineComment, s.begins = true, true
		return textComment
	}
	switch {
	case r == ' ' || r == '\t' || r == '\r':
		if s.stmt == stmtWord {
			s.stmt = stmtWordEnd
		}
	case r == ':' && (s.stmt == stmtWord || s.stmt == stmtWordEnd):
		s.stmt = stmtStart
	case isIdentRune(r) && s.stmt <= stmtWord:
		s.stmt = stmtWord
	default:
		s.stmt = stmtBody
	}
	return textCode
}

// mayJoin reports whether line, which starts outside of comments and joined
// lines, could go on in the next one. It spares reading most lines to find out.
func (s *codeScanner) mayJoin(line string) bool {
	switch s.rules {
	case dialectGAS:
		return strings.Contains(line, "/*")
	case dialectNASM:
		return strings.IndexByte(line, '\\') >= 0
	}
	return false
}

// skipComment returns how many bytes of src, which come next, are inside an open
// block comment, not counting its "*/". A caller may skip them: a comment that is
// being typed goes on to the end of the source.
func (s *codeScanner) skipComment(src string) int {
	if s.block != blockInside {
		return 0
	}
	if end := strings.Index(src, "*/"); end >= 0 {
		return end
	}
	return len(src)
}

// inside reports whether the characters read so far end in an open literal or
// a comment.
func (s *codeScanner) inside() bool {
	return s.quote != 0 || s.lineComment || s.block != blockNone
}

// isWordByte reports whether c is a letter, digit, '_' or '.', which step lets a
// caller skip after another one of code.
func isWordByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_' || c == '.'
}

// byteAfter returns the byte after the one at i as a character, or 0. That is
// enough for codeScanner.step, whose markers are ASCII.
func byteAfter(s string, i int) rune {
	if i+1 < len(s) {
		return rune(s[i+1])
	}
	return 0
}

// statement is one statement of a line. code is its text as written, but with a
// space for each character of a comment, so that offsets into it stay valid.
type statement struct {
	code string // as long as the source it is from, also where that spans lines
	text string // code with one space for each whole comment
	col  int    // characters before code in the line
}

// codeLine is one line of a source as codeLines reads it.
type codeLine struct {
	num     int         // 1-based
	start   int         // characters before the line in the source
	raw     string      // the whole line
	stmts   []statement // at least one, but any may be blank; valid until the next line
	source  string      // the source from this line on
	comment string      // its last comment with markers, "" if it has none
	block   bool        // comment is (part of) a block comment
	// goesOn says that comment is the rest of one from the line before, so it has
	// no marker.
	goesOn bool
	// fixed says that a block comment spans line ends or stands before code or
	// another comment, so code and comment do not simply follow each other, or
	// that the line is joined to the one before or after it.
	fixed bool
	// within says that the line starts inside a statement of a line before, and
	// joined that it has code of that one. The code is in that statement, on the
	// line where it starts, so the first of stmts is blank here.
	within, joined bool
	open           bool // the last of stmts goes on in the next line
}

// at returns the place of the character that is off characters after the start
// of the line, and the text of the line it is on. That can be a later line, as a
// statement can go on there. line and col are 1-based.
func (ln *codeLine) at(off int) (line, col int, text string) {
	line, text = ln.num, ln.raw
	if !ln.open {
		return line, off + 1, text
	}
	rest := ln.source
	for {
		n := utf8.RuneCountInString(text)
		if off <= n || len(text) == len(rest) {
			return line, off + 1, text
		}
		off -= n + 1
		line++
		rest = rest[len(text)+1:]
		text, _, _ = strings.Cut(rest, "\n")
	}
}

// isBlank reports whether the line has no code.
func (ln *codeLine) isBlank() bool {
	if ln.joined {
		return false
	}
	for _, st := range ln.stmts {
		if strings.TrimSpace(st.code) != "" {
			return false
		}
	}
	return true
}

// codeLines yields the lines of src. It keeps track of block comments and
// statements that span lines, so whoever reads a source line by line must read it
// through this. FormatSource, which needs every character's class, steps a
// codeScanner itself.
func codeLines(rules dialect, src string) iter.Seq[codeLine] {
	return func(yield func(codeLine) bool) {
		s := newCodeScanner(rules)
		s.lines(src)(yield)
	}
}

// lines is codeLines for a scanner with options set. Afterwards s is at the end
// of src.
func (s *codeScanner) lines(src string) iter.Seq[codeLine] {
	return func(yield func(codeLine) bool) {
		ln := codeLine{source: src}
		for raw := range strings.SplitSeq(src, "\n") {
			ln.num++
			s.split(&ln, raw)

			ln.within, ln.joined = ln.open, ln.open && !isBlankCode(ln.stmts[0].code)
			if ln.joined {
				ln.stmts[0] = statement{}
			}
			within := ln.open && len(ln.stmts) == 1
			last := &ln.stmts[len(ln.stmts)-1]
			goesOn := s.block != blockNone || s.continued && !s.lineComment
			ln.open = goesOn && (within || !isBlankCode(last.code))
			if ln.open && !within {
				s.join(last, ln.source[len(raw):])
			}

			if !yield(ln) {
				return
			}
			ln.start += utf8.RuneCountInString(raw) + 1
			ln.source = ln.source[min(len(raw)+1, len(ln.source)):]
		}
	}
}

// isBlankCode reports whether code has nothing but spaces and the '\' with which
// NASM continues a line.
func isBlankCode(code string) bool { return strings.Trim(code, " \t\r\\") == "" }

// join adds to st, at whose line end s is, its code in the lines below. tail is
// the source from that line end on. Line ends become spaces, as does the '\'
// before them. st takes nothing from a comment that is never closed.
func (s codeScanner) join(st *statement, tail string) {
	if s.continued {
		blank := func(text string) string {
			body := strings.TrimSuffix(strings.TrimSuffix(text, "\r"), `\`)
			return body + strings.Repeat(" ", len(text)-len(body))
		}
		st.code, st.text = blank(st.code), blank(st.text)
	}
	var (
		code, text strings.Builder
		found      bool
	)
	for i, r := range tail {
		goesOn := s.continued || s.block != blockNone
		class := s.step(r, byteAfter(tail, i))
		if class == textSeparator || class == textComment || r == '\n' && !goesOn {
			break
		}
		if class == textBlockComment {
			code.WriteByte(' ')
			if s.begins {
				text.WriteByte(' ')
			}
			continue
		}
		if r == '\n' || r == '\r' || s.continued {
			r = ' '
		}
		found = found || r != ' ' && r != '\t'
		code.WriteRune(r)
		text.WriteRune(r)
	}
	if found {
		st.code += code.String()
		st.text += text.String()
	}
}

// statements yields every statement of src with the line it starts on. One that
// goes on after a block comment with a line end in it, or after a NASM '\', is
// whole: codeLine.at finds the place of a character in it.
func statements(rules dialect, src string) iter.Seq2[codeLine, statement] {
	return func(yield func(codeLine, statement) bool) {
		for ln := range codeLines(rules, src) {
			for _, st := range ln.stmts {
				if !yield(ln, st) {
					return
				}
			}
		}
	}
}

// split fills in ln, except for its place, from the line raw. s says whether raw
// starts inside a comment or literal, and afterwards whether it ends in one.
func (s *codeScanner) split(ln *codeLine, raw string) {
	ln.fixed = s.block != blockNone || s.continued || s.joinsString()
	s.startLine()
	ln.raw, ln.stmts = raw, ln.stmts[:0]
	ln.comment, ln.block, ln.goesOn = "", false, false
	inLiteral := s.quote != 0 // still in the one from the line before
	var (
		code, text strings.Builder // the statement so far, if it has a comment in it
		from       int             // where the statement starts in raw
		col, start int             // characters before the current one and before from
		blockStart int
	)
	flush := func(end int) {
		st := statement{code: raw[from:end], text: raw[from:end], col: start}
		if code.Len() > 0 {
			st.code, st.text = code.String(), text.String()
			code.Reset()
			text.Reset()
		}
		ln.stmts = append(ln.stmts, st)
	}
	for i := 0; i < len(raw); {
		// The inside of a comment, unless it stands after code to blank it out from.
		if skip := s.skipComment(raw[i:]); skip > 0 && code.Len() == 0 {
			if !ln.block {
				blockStart = i
			}
			col += utf8.RuneCountInString(raw[i : i+skip])
			i += skip
			ln.block, ln.comment = true, raw[blockStart:i]
			from, start = i, col
			continue
		}
		r, size := utf8.DecodeRuneInString(raw[i:])
		next := i + size
		class := s.step(r, byteAfter(raw, i))
		if ln.block && (class == textComment || s.begins || class != textBlockComment && r != ' ' && r != '\t' && r != '\r') {
			ln.fixed = true
		}
		if inLiteral = inLiteral && class == textLiteral && !s.begins; inLiteral {
			// Not code, and without its opening quote it would be read as such.
			from, start = next, col+1
		}
		switch class {
		case textSeparator:
			flush(i)
			from, start = i+1, col+1
		case textComment:
			flush(i)
			ln.comment, ln.block, ln.goesOn = raw[i:], false, !s.begins
			if strings.HasSuffix(strings.TrimSuffix(raw, "\r"), `\`) {
				s.step('\\', 0) // the rest of the comment says nothing else
			}
			ln.fixed = ln.fixed || s.continued
			return
		case textBlockComment:
			if s.begins || !ln.block {
				blockStart = i
			}
			ln.block = true
			ln.comment = raw[blockStart:next]
			if code.Len() == 0 {
				if strings.TrimSpace(raw[from:i]) == "" {
					from, start = next, col+1 // nothing to blank out yet
					break
				}
				code.WriteString(raw[from:i])
				text.WriteString(raw[from:i])
			}
			code.WriteByte(' ')
			if s.begins {
				text.WriteByte(' ')
			}
		default:
			if code.Len() > 0 {
				code.WriteRune(r)
				text.WriteRune(r)
			}
			// The rest of a word changes nothing in s, so step need not see it.
			if class == textCode && isWordByte(raw[i]) {
				end := next
				for end < len(raw) && isWordByte(raw[end]) {
					end++
				}
				if code.Len() > 0 {
					code.WriteString(raw[next:end])
					text.WriteString(raw[next:end])
				}
				col += end - next
				next = end
			}
		}
		col++
		i = next
	}
	flush(len(raw))
	ln.fixed = ln.fixed || s.block != blockNone || s.continued || s.joinsString()
}

// lastStatement returns the code of the statement that before ends in, for a
// caret at its end, and whether that is inside a comment.
func lastStatement(rules dialect, before string) (code string, inComment bool) {
	s := newCodeScanner(rules)
	for ln := range s.lines(before) {
		if !ln.within || len(ln.stmts) > 1 {
			code = ln.stmts[len(ln.stmts)-1].code
		}
	}
	return code, s.lineComment || s.block != blockNone
}

// InComment reports whether before, a source up to the caret, ends inside a
// comment. Pass it from the start of the source: a block comment can begin on
// any line. Comments are those of assembler, or if it is "" those that start
// with ';', '#' or "//".
func InComment(before, assembler string) bool {
	_, inComment := lastStatement(dialectOf(assembler, ""), before)
	return inComment
}

// ClangOpen is what a piece of GAS source leaves open for the text after it.
type ClangOpen uint8

// The values of ClangOpen. A comment and a string cannot be open at once.
const (
	ClangNothing ClangOpen = iota
	ClangComment           // a "/* */" comment
	ClangString            // a "..." string: Clang reads on past the line end, with a warning
)

// SplitClangStatements splits GAS source as Clang reads it: into trimmed,
// non-empty statements separated by ';', without '#', "//" and "/* */"
// comments. A line end ends a statement unless a block comment or a "..."
// string spans it. in says what src starts inside, and open what it ends
// inside; the rest of a string that src starts inside is left out.
func SplitClangStatements(src string, in ClangOpen) (stmts []string, open ClangOpen) {
	s := newCodeScanner(dialectGAS)
	s.joinStrings = true
	switch in {
	case ClangComment:
		s.block = blockInside
	case ClangString:
		s.quote = '"'
	}
	var ln codeLine
	s.split(&ln, src)
	for _, st := range ln.stmts {
		if text := strings.TrimSpace(st.text); text != "" {
			stmts = append(stmts, text)
		}
	}
	switch {
	case s.block != blockNone:
		open = ClangComment
	case s.quote == '"':
		open = ClangString
	}
	return stmts, open
}

func parseSectionDirective(code string) (name string, colOff int, ok bool) {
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

func parseMacroDirective(code string) (name string, colOff int, ok bool) {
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

func parseEquDirective(code string) (name string, colOff int, ok bool) {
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
		return strings.TrimSuffix(fields[0], ":"), lead, true // NASM allows `len: equ 5`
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
