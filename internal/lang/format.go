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
	TabWidth int  // config editor.tab_width; values < 1 mean 4
	SoftTabs bool // config editor.soft_tabs: indent with spaces instead of a tab
	NASM     bool // the source is NASM, where only `...` strings take \ escapes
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
// idempotent. Text inside quotes is opaque. Existing line endings (LF or
// CRLF) are kept, and the result ends with exactly one newline.
func FormatSource(src string, opts FormatOptions) string {
	if strings.TrimSpace(src) == "" {
		return ""
	}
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

	lines := strings.Split(src, "\n")
	for i, line := range lines {
		lines[i] = formatLine(line, tw, indent, opts.NASM)
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, eol) + eol
}

func formatLine(line string, tw int, indent string, nasm bool) string {
	line = strings.TrimRight(line, " \t\r")
	if line == "" {
		return ""
	}
	atCol0 := line[0] != ' ' && line[0] != '\t'
	code, _ := splitCodeAndComment(line, nasm)
	comment := strings.TrimSpace(line[len(code):])
	code = strings.TrimSpace(code)

	if code == "" {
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
		stmt = formatStatement(rest, nasm)
	}

	out := head + stmt
	if comment == "" {
		return out
	}
	width := col + utf8.RuneCountInString(stmt)
	if label != "" && rest == "" {
		width = utf8.RuneCountInString(label)
	}
	pad := 1
	if width < formatCommentCol {
		pad = formatCommentCol - width
	}
	return out + strings.Repeat(" ", pad) + comment
}

// splitFormatLabel splits code (trimmed, comment removed) into a leading
// label as written and the statement after it. A label without a colon is
// recognized only at column 0, before a data or equate directive or alone.
func splitFormatLabel(code string, atCol0 bool) (label, rest string) {
	if _, _, ok := parseLabelDef(code); ok {
		colon := findLabelColon(code)
		return code[:colon+1], strings.TrimSpace(code[colon+1:])
	}
	if !atCol0 {
		return "", code
	}
	word, after := splitFirstWord(code)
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

// formatStatement pads the first word to the mnemonic width and puts exactly
// one space after each comma outside quotes and none before it.
func formatStatement(stmt string, nasm bool) string {
	word, operands := splitFirstWord(stmt)
	if operands == "" {
		return word
	}
	pad := max(1, formatMnemonicWidth-utf8.RuneCountInString(word))
	return word + strings.Repeat(" ", pad) + formatOperands(operands, nasm)
}

func formatOperands(ops string, nasm bool) string {
	var b strings.Builder
	q := quoteScanner{nasm: nasm}
	runes := []rune(ops)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case q.quoted(r):
			b.WriteRune(r)
		case r == ',':
			s := strings.TrimRight(b.String(), " \t")
			b.Reset()
			b.WriteString(s)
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
