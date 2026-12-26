package tutorial

import "strings"

// parseInline cuts a paragraph at its `code` and **bold** markup, and returns
// nil when it has none. Markup does not nest, and a marker without its partner
// stays as text.
func parseInline(s string) []InlineSpan {
	var spans []InlineSpan
	plain := 0 // start of the text not yet in a span
	for i := 0; i < len(s); {
		span, n := markupAt(s[i:])
		if n == 0 {
			i++
			continue
		}
		if i > plain {
			spans = append(spans, InlineSpan{Text: s[plain:i]})
		}
		spans = append(spans, span)
		i += n
		plain = i
	}
	if spans != nil && plain < len(s) {
		spans = append(spans, InlineSpan{Text: s[plain:]})
	}
	return spans
}

// markupAt reads the markup s starts with, and how many bytes it takes: 0 if
// s does not start with any.
func markupAt(s string) (InlineSpan, int) {
	if body, ok := strings.CutPrefix(s, "`"); ok {
		if n := strings.IndexByte(body, '`'); n > 0 {
			return InlineSpan{Text: body[:n], Code: true}, n + 2
		}
	}
	// The space and backtick rules keep "char **argv, char **envp" as written
	// and leave code inside bold to the code rule.
	if body, ok := strings.CutPrefix(s, "**"); ok {
		if n := strings.Index(body, "**"); n > 0 && body[0] != ' ' && body[n-1] != ' ' && !strings.Contains(body[:n], "`") {
			return InlineSpan{Text: body[:n], Bold: true}, n + 4
		}
	}
	return InlineSpan{}, 0
}
