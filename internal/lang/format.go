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
// idempotent. Text inside quotes is opaque, and so are lines on which a block
// comment spans line ends or stands before code, those of a GAS string that spans
// them, and those NASM joins with '\' or would if the space after it were
// trimmed. Existing line endings (LF or
// CRLF) are kept, and the result ends with exactly one newline.
func FormatSource(src string, opts FormatOptions) string {
	if strings.TrimSpace(src) == "" {
		return ""
	}
	rules := dialectOf(opts.Assembler, opts.DocID)
	tw := opts.TabWidth
	if tw < 1 {
		tw = 4
	}
	indent := "\t"
	if opts.SoftTabs {
		indent = strings.Repeat(" ", tw)
	}
	eol := "\n"
	if strings.Contains(src, "\r\n") {
		eol = "\r\n"
	}

	var lines []string
	scan := newCodeScanner(rules)
	scan.joinStrings = true
	for ln := range scan.lines(src) {
		lines = append(lines, formatLine(ln, tw, indent, rules))
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, eol) + eol
}

func formatLine(ln codeLine, tw int, indent string, rules dialect) string {
	raw := strings.TrimSuffix(ln.raw, "\r")
	if ln.fixed || rules != dialectGAS && strings.HasSuffix(strings.TrimRight(raw, " \t\r"), `\`) {
		return raw
	}
	comment := strings.TrimRight(ln.comment, " \t\r")
	code := trimCode(ln.stmts[0].code, rules)
	var tail strings.Builder // the statements after the first
	for _, st := range ln.stmts[1:] {
		tail.WriteByte(';')
		if text := trimCode(st.code, rules); text != "" {
			tail.WriteString(" " + formatStatement(text, 0, rules))
		}
	}
	if code == "" && tail.Len() == 0 && comment == "" {
		return ""
	}
	atCol0 := ln.raw[0] != ' ' && ln.raw[0] != '\t'

	if code == "" && tail.Len() == 0 {
		if atCol0 {
			return comment
		}
		return indent + comment
	}

	label, rest := splitFormatLabel(code, atCol0)
	var head, stmt string
	col := 0 // display column where stmt starts
	switch {
	case label != "" && rest != "":
		n := utf8.RuneCountInString(label)
		if n < tw {
			head, col = label+strings.Repeat(" ", tw-n), tw
			if indent == "\t" {
				head = label + "\t"
			}
		} else {
			head, col = label+" ", n+1
		}
	case label != "":
		head = label
	case !atCol0:
		head, col = indent, tw
	}
	if rest != "" {
		stmt = formatStatement(rest, formatMnemonicWidth, rules)
	}

	out := head + stmt + tail.String()
	if comment == "" {
		return out
	}
	width := col + utf8.RuneCountInString(stmt)
	if label != "" && rest == "" {
		width = utf8.RuneCountInString(label)
	}
	width += utf8.RuneCountInString(tail.String())
	pad := 1
	if width < formatCommentCol {
		pad = formatCommentCol - width
	}
	return out + strings.Repeat(" ", pad) + comment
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
	if after == "" || formatDataWords[strings.ToLower(next)] {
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
		return word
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
