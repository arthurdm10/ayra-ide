package lang

import (
	"strings"
	"unicode/utf8"
)

const (
	formatMnemonicWidth = 8  // a mnemonic or directive is padded to this width
	formatCommentCol    = 40 // trailing comments start in this 0-based column
)

// FormatOptions control how FormatSource indents.
type FormatOptions struct {
	TabWidth  int    // config editor.tab_width; values < 1 mean 4
	SoftTabs  bool   // config editor.soft_tabs: indent with spaces instead of a tab
	Assembler string // builds the source, and so decides what is a literal, a comment and a statement
	DocID     string // the source's name; its extension decides if Assembler is ""
}

// formatDataWords are the NASM data and equate directives that may follow a
// label written without a colon.
var formatDataWords = map[string]bool{
	"db": true, "dw": true, "dd": true, "dq": true, "dt": true, "ddq": true, "do": true,
	"resb": true, "resw": true, "resd": true, "resq": true, "rest": true, "reso": true,
	"equ": true, "=": true, "times": true, "incbin": true,
}

// FormatSource aligns labels, mnemonics, operands and trailing comments. It
// never changes a token's text, only the whitespace between tokens, and is
// idempotent. Text inside quotes and comments is opaque, the space before a
// comment that goes on in the next line stays as written, and so does the '\'
// with which NASM continues a line, with the space around it.
//
// Lines that are kept as written: those that start in a literal or a line
// comment, or end in an open GAS string; those of a block comment that have no
// code, unless the comment starts and ends on them; a NASM line that would
// continue if the space after its '\' were trimmed; and in a source of unknown
// dialect any line that ends in '\'. Existing line endings (LF or CRLF) are
// kept, and the result ends with exactly one newline. The end of the source stays
// as it is if that is in a block comment or an open string, and if a GAS string
// spans lines in a source that has no newline at its end.
func FormatSource(src string, opts FormatOptions) string {
	if strings.TrimSpace(src) == "" {
		return ""
	}
	f := formatter{rules: dialectOf(opts.Assembler, opts.DocID), tw: opts.TabWidth, indent: "\t"}
	if f.tw < 1 {
		f.tw = 4
	}
	if opts.SoftTabs {
		f.indent = strings.Repeat(" ", f.tw)
	}
	eol := "\n"
	if strings.Contains(src, "\r\n") {
		eol = "\r\n"
	}

	var lines []string
	scan := newCodeScanner(f.rules)
	scan.joinStrings = true
	inStmt := false  // a statement goes on from the lines above
	spanned := false // a line starts inside a string
	var parts []linePart
	for line := range strings.SplitSeq(src, "\n") {
		ln := formatInput{raw: strings.TrimSuffix(line, "\r"), inStmt: inStmt, continued: scan.continued}
		if len(lines) > 0 {
			scan.step('\n', 0)
		}
		ln.inBlock = scan.block != blockNone
		spanned = spanned || scan.quote != 0
		verbatim := scan.quote != 0 || scan.lineComment

		parts = parts[:0]
		from := 0
		var class textClass
		for i, r := range ln.raw {
			c := scan.step(r, byteAfter(ln.raw, i))
			if c == textLiteral {
				c = textCode
			}
			if i > 0 && (c != class || c == textSeparator) {
				parts = append(parts, linePart{class, ln.raw[from:i]})
				from = i
			}
			class = c
		}
		if ln.raw != "" {
			parts = append(parts, linePart{class, ln.raw[from:]})
		}
		ln.parts, ln.opensBlock = parts, scan.block != blockNone

		for _, p := range parts {
			switch p.class {
			case textSeparator:
				inStmt = false
			case textCode:
				inStmt = inStmt || !isBlankCode(p.text)
			}
		}
		inStmt = inStmt && (ln.opensBlock || scan.continued && !scan.lineComment)

		trimmed := strings.TrimRight(ln.raw, " \t\r")
		if strings.HasSuffix(trimmed, `\`) {
			switch {
			case f.rules == dialectNeutral || f.rules == dialectNASM && trimmed != ln.raw:
				verbatim = true
			case f.rules == dialectNASM && !scan.lineComment:
				// The line is one part of code: take the '\' and its space off it.
				body := strings.TrimRight(strings.TrimSuffix(ln.raw, `\`), " \t")
				ln.suffix = ln.raw[len(body):]
				parts[0].text = body
				verbatim = verbatim || body == ""
			}
		}

		out, end := ln.raw, eol
		if !verbatim && !scan.joinsString() {
			out = f.line(ln) + ln.suffix
		}
		if ln.opensBlock || scan.joinsString() {
			end = "\n" // inside a string or comment the line end is text
			if strings.HasSuffix(line, "\r") {
				end = "\r\n"
			}
		}
		lines = append(lines, out+strings.TrimSuffix(end, "\n"))
	}
	// With a GAS string that spans lines, a newline added to a source without
	// one at its end can change what GAS reads.
	_, last, _ := strings.CutLast(src, "\n")
	noEOL := spanned && f.rules == dialectGAS && strings.TrimSpace(last) != ""
	if scan.block != blockNone || scan.joinsString() || noEOL {
		out := strings.TrimSuffix(strings.Join(lines, "\n"), "\r") // the end of the source is text
		if strings.HasSuffix(src, "\r") {
			out += "\r"
		}
		return out
	}
	for len(lines) > 0 && strings.TrimSuffix(lines[len(lines)-1], "\r") == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.TrimSuffix(strings.Join(lines, "\n"), "\r") + eol
}

type formatter struct {
	rules  dialect
	tw     int
	indent string
}

// linePart is a run of one class on a line: code with its literals, a comment,
// or a ';' between statements.
type linePart struct {
	class textClass
	text  string
}

// formatInput is one line and what the lines around it mean for it.
type formatInput struct {
	raw        string
	parts      []linePart
	suffix     string // the NASM '\' that continues the line, and the space before it
	continued  bool   // the line before ends in that '\'
	inStmt     bool   // the line starts inside a statement
	inBlock    bool   // the line starts inside a block comment
	opensBlock bool   // the line ends inside one
}

// line formats ln, without its suffix.
func (f formatter) line(ln formatInput) string {
	parts := ln.parts
	// lastCode is the last part that is code or a ';', and label says whether
	// the first code starts with one.
	lastCode, label, seen := -1, false, false
	for i, p := range parts {
		code := ""
		if p.class == textCode {
			code = trimCode(p.text, f.rules)
		}
		if code != "" || p.class == textSeparator {
			lastCode = i
			if !seen {
				_, _, label = parseLabelDef(code)
				seen = true
			}
		}
	}
	// Space at the start of a continued line can be the space between two
	// tokens, or its absence can join them, so it stays.
	keepLead := ln.continued || ln.inStmt
	lead := ln.raw[:len(ln.raw)-len(strings.TrimLeft(ln.raw, " \t"))]
	atCol0 := lead == ""
	if !keepLead {
		switch {
		case atCol0 || label && !ln.inStmt:
			lead = ""
		default:
			lead = f.indent
		}
	}
	if lastCode < 0 {
		text := strings.Trim(ln.raw, " \t\r")
		switch {
		case ln.inBlock || ln.opensBlock:
			return ln.raw // moving one line of a comment would break its shape
		case text == "" || ln.suffix != "":
			return ""
		}
		return lead + text
	}

	var out strings.Builder
	if ln.inBlock {
		out.WriteString(parts[0].text) // the end of the comment
		parts, lastCode = parts[1:], lastCode-1
	} else {
		out.WriteString(lead)
		if parts[0].class == textCode && trimCode(parts[0].text, f.rules) == "" {
			parts, lastCode = parts[1:], lastCode-1 // lead stands for it
		}
	}
	var (
		gap          string // the space since the last thing written
		wrote        bool   // there is code or a ';' in out
		afterSep     bool
		afterComment = ln.inBlock
		first        = true       // in the first statement of the line
		fresh        = !ln.inStmt // no word of the statement yet, apart from a label
	)
	for i, p := range parts {
		switch p.class {
		case textSeparator:
			if afterComment {
				out.WriteString(gap)
			}
			out.WriteByte(';')
			gap, wrote, afterSep, afterComment, first, fresh = "", true, true, false, false, true
		case textCode:
			text := trimCode(p.text, f.rules)
			if text == "" {
				gap += p.text
				continue
			}
			before := p.text[:len(p.text)-len(strings.TrimLeft(p.text, " \t"))]
			switch {
			case afterSep:
				out.WriteByte(' ')
			case wrote || afterComment:
				out.WriteString(gap + before)
			}
			switch {
			case !fresh:
				out.WriteString(formatOperands(text, f.rules))
			case !first:
				out.WriteString(formatStatement(text, 0, f.rules))
				fresh = false
			default:
				name, rest := splitFormatLabel(text, atCol0 && !wrote && !afterComment)
				out.WriteString(name)
				if rest == "" {
					break
				}
				if name != "" {
					n := utf8.RuneCountInString(name)
					switch {
					case afterComment || n >= f.tw:
						out.WriteByte(' ')
					case f.indent == "\t":
						out.WriteByte('\t')
					default:
						out.WriteString(strings.Repeat(" ", f.tw-n))
					}
				}
				out.WriteString(formatStatement(rest, formatMnemonicWidth, f.rules))
				fresh = false
			}
			gap = p.text[len(before)+len(text):]
			wrote, afterSep, afterComment = true, false, false
		default:
			// A comment that goes on in the next line is no trailing one: the
			// statement may go on after it, and space added before it can
			// change what GAS reads.
			if wrote && i > lastCode && !ln.opensBlock {
				pad := max(1, formatCommentCol-columns(out.String(), f.tw))
				out.WriteString(strings.Repeat(" ", pad))
				for _, c := range parts[i:] {
					out.WriteString(c.text)
				}
				return strings.TrimRight(out.String(), " \t\r")
			}
			out.WriteString(gap + p.text)
			gap, afterSep, afterComment = "", false, true
		}
	}
	return out.String()
}

// columns is the width of s with tab stops every tw columns.
func columns(s string, tw int) int {
	n := 0
	for _, r := range s {
		if r == '\t' {
			n += tw - n%tw
		} else {
			n++
		}
	}
	return n
}

// trimCode removes the space around code. In GAS a character literal can be a
// space without a closing quote, as in `.byte ' `, which has to stay.
func trimCode(code string, rules dialect) string {
	code = strings.TrimLeft(strings.TrimSuffix(code, "\r"), " \t")
	trimmed := strings.TrimRight(code, " \t")
	if rules != dialectGAS || len(trimmed) == len(code) {
		return trimmed
	}
	q := quoteScanner{rules: rules}
	for i, r := range code {
		if q.quoted(r) && i >= len(trimmed) {
			trimmed = code[:i+1]
		}
	}
	return trimmed
}

// splitFormatLabel splits code (from trimCode) into a leading
// label as written and the statement after it. A label without a colon is
// recognized only at column 0, before a data or equate directive or alone.
func splitFormatLabel(code string, atCol0 bool) (label, rest string) {
	if _, _, ok := parseLabelDef(code); ok {
		colon := findLabelColon(code)
		return code[:colon+1], strings.TrimLeft(code[colon+1:], " \t")
	}
	if !atCol0 {
		return "", code
	}
	word, after := cutFirstWord(code)
	if word == "" || word[0] == '.' || word[0] == '%' {
		return "", code
	}
	if _, isISA := LookupISA(word); isISA || formatDirective(word) {
		return "", code
	}
	next, _ := splitFirstWord(after)
	if after == "" {
		return code, "" // whole, see trimCode
	}
	if formatDataWords[strings.ToLower(next)] {
		return word, after
	}
	return "", code
}

func formatDirective(word string) bool {
	switch strings.ToLower(word) {
	case "section", "segment", "global", "extern", "bits", "default", "org", "align",
		"alignb", "absolute", "cpu", "use16", "use32", "use64", "common", "static":
		return true
	}
	return formatDataWords[strings.ToLower(word)]
}

// cutFirstWord is splitFirstWord for code from trimCode: it keeps the end.
func cutFirstWord(code string) (word, rest string) {
	if i := strings.IndexAny(code, " \t"); i >= 0 {
		return code[:i], strings.TrimLeft(code[i+1:], " \t")
	}
	return code, ""
}

// formatStatement pads the first word to width and puts exactly one space after
// each comma outside quotes and none before it. A statement with a literal right
// after its first word, as in db'a  b', is kept as it is.
func formatStatement(stmt string, width int, rules dialect) string {
	word, operands := cutFirstWord(stmt)
	if operands == "" {
		return stmt // a space at its end is a GAS character, see trimCode
	}
	if strings.ContainsAny(word, "\"'`") {
		return stmt
	}
	pad := max(1, width-utf8.RuneCountInString(word))
	return word + strings.Repeat(" ", pad) + formatOperands(operands, rules)
}

func formatOperands(ops string, rules dialect) string {
	if !utf8.ValidString(ops) {
		return ops // written rune by rune below, which would replace the odd bytes
	}
	var b strings.Builder
	q := quoteScanner{rules: rules}
	literalEnd := 0 // of the last literal in b: GAS reads a space from $' ,
	runes := []rune(ops)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case q.quoted(r):
			b.WriteRune(r)
			literalEnd = b.Len()
		case r == ',':
			s := b.String()
			b.Reset()
			b.WriteString(s[:literalEnd])
			b.WriteString(strings.TrimRight(s[literalEnd:], " \t"))
			b.WriteByte(',')
			for i+1 < len(runes) && (runes[i+1] == ' ' || runes[i+1] == '\t') {
				i++
			}
			if i+1 < len(runes) {
				b.WriteByte(' ')
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
