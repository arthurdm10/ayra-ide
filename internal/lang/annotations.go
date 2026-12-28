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

// ParseAnnotations returns the annotations in src in line order. assembler
// decides what a comment is; if it is "", docID's extension does. Only a comment
// that runs to the end of its line can be an annotation: one inside "/* */" is
// commented out, and a line that continues a NASM comment starts none.
func ParseAnnotations(docID, src, assembler string) []Annotation {
	var out []Annotation
	rules := dialectOf(assembler, docID)
	for ln := range codeLines(rules, src) {
		if ln.comment == "" || ln.block || ln.goesOn {
			continue
		}
		// With its marker: commentText removes up to one each of //, ; and #.
		if a, ok := parseAnnotation(strings.TrimSuffix(ln.comment, "\r")); ok {
			a.Line = ln.num
			out = append(out, a)
		}
	}
	return out
}

// IncludedSource is a file that another source includes.
type IncludedSource struct {
	DocID  string // its workspace path, which starts with ".." outside the workspace
	Target string // as the first include of it is written
	Text   string
}

// IncludedSources returns the files that src, the text of docID, includes,
// directly or not, each once and in include order, without docID itself.
// Includes are looked up as the build of docID does it, with includeDirs
// searched after the folder of docID and the root. isFile and read look at
// workspace paths; read is asked only about files.
func IncludedSources(docID, src, assembler string, includeDirs []string, isFile func(string) bool, read func(string) string) []IncludedSource {
	dirs := buildSearchDirs(docID, includeDirs)
	var out []IncludedSource
	seen := map[string]bool{docID: true}
	var walk func(id, src string)
	walk = func(id, src string) {
		for _, inc := range ExtractIncludes(id, src, assembler) {
			target, _ := findInclude(isFile, dirs, inc.Target)
			if target == "" || seen[target] {
				continue
			}
			seen[target] = true
			text := read(target)
			out = append(out, IncludedSource{DocID: target, Target: inc.Target, Text: text})
			walk(target, text)
		}
	}
	walk(docID, src)
	return out
}

// NextCodeLine returns the first line at or after line that may assemble to an
// instruction or data, which is where the debugger binds a breakpoint set on
// line, or 0 if there is none. Blank, comment and label lines and common
// directives that emit nothing are passed over; anything else counts as code.
// Unlike NextInstructionLine, it therefore stops at data and macro invocations.
func NextCodeLine(docID, src, assembler string, line int) int {
	for ln := range codeLines(dialectOf(assembler, docID), src) {
		if ln.num >= line && slices.ContainsFunc(ln.stmts, func(st statement) bool { return mayEmit(st.code) }) {
			return ln.num
		}
	}
	return 0
}

// mayEmit reports whether the statement code may put bytes in the program.
func mayEmit(code string) bool {
	fields := strings.Fields(code)
	for len(fields) > 0 && strings.HasSuffix(fields[0], ":") {
		fields = fields[1:]
	}
	if len(fields) == 0 || len(fields) > 1 && strings.EqualFold(fields[1], "equ") {
		return false
	}
	switch strings.ToLower(fields[0]) {
	case "global", "extern", "default", "bits", "section", "segment", "%define",
		".globl", ".global", ".extern", ".type", ".size", ".equ", ".set",
		".section", ".text", ".data", ".bss", ".intel_syntax", ".att_syntax":
		return false
	}
	return true
}

// parseAnnotation parses one comment, marker included; ok is false for an
// ordinary comment. The caller sets Line.
func parseAnnotation(comment string) (a Annotation, ok bool) {
	body, slashes := strings.CutPrefix(comment, "//")
	if !slashes {
		body = comment[1:] // ';', '#' or '/'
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
