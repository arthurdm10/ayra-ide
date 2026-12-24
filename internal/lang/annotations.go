package lang

import (
	"slices"
	"strings"
)

// AnnotationKind selects what a source-comment annotation asks the debugger to do.
type AnnotationKind uint8

// The annotation keywords, each with the syntax of the text that follows it.
const (
	AnnotationWatch  AnnotationKind = iota + 1 // WATCH expr[,width[,access]]
	AnnotationAssert                           // ASSERT expr
	AnnotationLog                              // LOG message with {expr} placeholders
)

// Annotation is one WATCH, ASSERT or LOG comment. A malformed one keeps its
// Kind and Line and carries the reason in Err; callers report it and do not
// apply it.
type Annotation struct {
	Kind   AnnotationKind
	Line   int    // 1-based line of the comment
	Text   string // WATCH: watched expression; ASSERT: condition; LOG: message
	Width  int    // WATCH only: 1, 2, 4 or 8 (8 when omitted)
	Access string // WATCH only: "w" (when omitted), "r" or "rw"
	Err    string
}

// ParseAnnotations returns the annotations in src in line order. docID selects
// the dialect's quoting rules, see IsNASMSource. Comments are found line by
// line, so block comments are not understood: a ';', '#' or "//" inside one
// still starts a line comment.
func ParseAnnotations(docID, src string) []Annotation {
	var out []Annotation
	rules := quoteRulesOf(docID)
	n := 0
	for line := range strings.SplitSeq(src, "\n") {
		n++
		line = strings.TrimSuffix(line, "\r")
		// The raw comment, marker included: the cleaned one that
		// splitCodeAndComment returns has lost up to one each of //, ; and #.
		code, _ := splitCodeAndComment(line, rules)
		comment := line[len(code):]
		if comment == "" {
			continue
		}
		if a, ok := parseAnnotation(comment); ok {
			a.Line = n
			out = append(out, a)
		}
	}
	return out
}

// parseAnnotation parses one comment, marker included; ok is false for an
// ordinary comment. The caller sets Line.
func parseAnnotation(comment string) (a Annotation, ok bool) {
	body, slashes := strings.CutPrefix(comment, "//")
	if !slashes {
		body = comment[1:] // ';' or '#'
	}
	body = strings.Trim(body, " \t")
	word, rest := body, ""
	if i := strings.IndexAny(body, " \t"); i >= 0 {
		word, rest = body[:i], strings.TrimSpace(body[i:])
	}

	switch word {
	case "WATCH":
		return parseWatch(rest), true
	case "ASSERT":
		a = Annotation{Kind: AnnotationAssert, Text: rest}
		if rest == "" {
			a.Err = "ASSERT needs an expression"
		}
		return a, true
	case "LOG":
		a = Annotation{Kind: AnnotationLog, Text: rest}
		if rest == "" {
			a.Err = "LOG needs a message"
		}
		return a, true
	}
	return Annotation{}, false
}

// parseWatch parses the expr[,width[,access]] that follows WATCH.
func parseWatch(args string) Annotation {
	fail := func(reason string) Annotation {
		return Annotation{Kind: AnnotationWatch, Err: reason}
	}
	parts := strings.Split(args, ",")
	if len(parts) > 3 {
		return fail("WATCH takes expr[,width[,access]]")
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	a := Annotation{Kind: AnnotationWatch, Text: parts[0], Width: 8, Access: "w"}
	if a.Text == "" {
		return fail("WATCH needs an expression")
	}
	if len(parts) > 1 {
		i := slices.Index([]string{"1", "2", "4", "8"}, parts[1])
		if i < 0 {
			return fail("WATCH width must be 1, 2, 4 or 8")
		}
		a.Width = 1 << i
	}
	if len(parts) > 2 {
		a.Access = strings.ToLower(parts[2])
		if a.Access != "r" && a.Access != "w" && a.Access != "rw" {
			return fail("WATCH access must be r, w or rw")
		}
	}
	return a
}
