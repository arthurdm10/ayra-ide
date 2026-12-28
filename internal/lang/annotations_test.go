package lang

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseAnnotations(t *testing.T) {
	watch := func(line int, text string, width int, access string) Annotation {
		return Annotation{Kind: AnnotationWatch, Line: line, Text: text, Width: width, Access: access}
	}
	text := func(kind AnnotationKind, line int, text string) Annotation {
		return Annotation{Kind: kind, Line: line, Text: text}
	}
	bad := func(kind AnnotationKind, err string) []Annotation {
		return []Annotation{{Kind: kind, Line: 1, Err: err}}
	}
	const (
		widthErr  = "WATCH width must be 1, 2, 4 or 8"
		accessErr = "WATCH access must be r, w or rw"
	)

	tests := []struct {
		name string
		doc  string
		src  string
		want []Annotation
	}{
		{"nasm assert", "a.asm", "_start:\n\n    mov rax, 1 ; ASSERT $rax == 1\n", []Annotation{text(AnnotationAssert, 3, "$rax == 1")}},
		{"gas watch defaults", "a.s", "# WATCH counter", []Annotation{watch(1, "counter", 8, "w")}},
		{"slashes width and access", "a.s", "// WATCH buf,1,RW", []Annotation{watch(1, "buf", 1, "rw")}},
		{"spaces around parts", "a.asm", "; WATCH counter , 4 , r", []Annotation{watch(1, "counter", 4, "r")}},
		{"tabs", "a.asm", ";\tWATCH\tcounter,2", []Annotation{watch(1, "counter", 2, "w")}},
		{"log", "a.asm", "; LOG i={$rcx:d} sum={$rax}", []Annotation{text(AnnotationLog, 1, "i={$rcx:d} sum={$rax}")}},

		{"longer word", "a.asm", "; LOGGING is off", nil},
		{"lower case", "a.asm", "# assert later", nil},
		{"lower case watch", "a.asm", "; watch counter", nil},
		{"suffix", "a.asm", ";ASSERTION x", nil},
		{"inside a string", "a.asm", `db "; ASSERT $rax"`, nil},
		{"keyword not first", "a.asm", "; note: ASSERT $rax == 1", nil},
		{"second marker", "a.asm", ";# WATCH x", nil},
		{"block comment", "a.s", "/* WATCH x */", nil},

		{"nasm backslash is literal", "a.asm", `db 'C:\' ; ASSERT $rax`, []Annotation{text(AnnotationAssert, 1, "$rax")}},
		{"gas escaped quote", "a.s", `.ascii "a\" # LOG no" # LOG yes`, []Annotation{text(AnnotationLog, 1, "yes")}},
		{"inside a gas string", "a.s", `.ascii "\"# ASSERT $rax"`, nil},
		{"gas character without a closing quote", "a.s", "mov $'a, %al # ASSERT $rax", []Annotation{text(AnnotationAssert, 1, "$rax")}},

		{"assert empty", "a.asm", "; ASSERT", bad(AnnotationAssert, "ASSERT needs an expression")},
		{"assert empty crlf", "a.asm", "; ASSERT\r\n", bad(AnnotationAssert, "ASSERT needs an expression")},
		{"log empty", "a.asm", "; LOG   ", bad(AnnotationLog, "LOG needs a message")},
		{"watch empty", "a.asm", "; WATCH", bad(AnnotationWatch, "WATCH needs an expression")},
		{"watch width", "a.asm", "; WATCH x,3", bad(AnnotationWatch, widthErr)},
		{"watch width empty", "a.asm", "; WATCH x,", bad(AnnotationWatch, widthErr)},
		{"watch access", "a.asm", "; WATCH x,8,z", bad(AnnotationWatch, accessErr)},
		{"watch arity", "a.asm", "; WATCH a,8,rw,extra", bad(AnnotationWatch, "WATCH takes expr[,width[,access]]")},

		{"crlf and multi-byte", "a.asm", "; café\r\n; ASSERT $rax\r\n", []Annotation{text(AnnotationAssert, 2, "$rax")}},
		{"multi-byte on the line", "a.asm", "db 'é€' ; LOG né={$rax}\n", []Annotation{text(AnnotationLog, 1, "né={$rax}")}},
		{
			"line order", "a.asm",
			"\n; WATCH a\n\n\n; LOG b\n\n\n\n; ASSERT c\n",
			[]Annotation{watch(2, "a", 8, "w"), text(AnnotationLog, 5, "b"), text(AnnotationAssert, 9, "c")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseAnnotations(tt.doc, tt.src, "")
			assert.True(t, slices.Equal(got, tt.want), "ParseAnnotations(%q, %q) = %+v, want %+v", tt.doc, tt.src, got, tt.want)
		})
	}
}

func TestNextCodeLine(t *testing.T) {
	src := "; c\n\nl1: ; x\n  .L2:\nglobal _start\nsection .text\n%define N 1\nnop\nx: db 1\nalign 16\n"
	for line, want := range map[int]int{1: 8, 8: 8, 9: 9, 10: 10, 11: 0} {
		assert.Equal(t, want, NextCodeLine("a.asm", src, "nasm", line), "line %d", line)
	}
	gas := "# c\n.globl _start\n_start:\n.section .text\n.intel_syntax noprefix\n/* a\nb */\n1: .p2align 4\n"
	assert.Equal(t, 8, NextCodeLine("a.s", gas, "gas", 1))
}

// includedIn is IncludedSources with files for the disk.
func includedIn(files map[string]string, docID string, dirs ...string) []IncludedSource {
	isFile := func(p string) bool { _, ok := files[p]; return ok }
	return IncludedSources(docID, files[docID], "nasm", dirs, isFile, func(p string) string { return files[p] })
}

func TestIncludedSourcesVisitsEachFileOnce(t *testing.T) {
	files := map[string]string{
		"src/main.asm": "%include \"a.inc\"\n%include \"b.inc\"\n%include \"missing.inc\"\n",
		"src/a.inc":    "%include \"b.inc\"\n%include \"main.asm\"\n",
		"src/b.inc":    "%include \"a.inc\"\n; ASSERT 1\n",
		"other.inc":    "; ASSERT 2\n",
	}
	assert.Equal(t, []IncludedSource{
		{DocID: "src/a.inc", Target: "a.inc", Text: "%include \"b.inc\"\n%include \"main.asm\"\n"},
		{DocID: "src/b.inc", Target: "b.inc", Text: "%include \"a.inc\"\n; ASSERT 1\n"},
	}, includedIn(files, "src/main.asm"))
}

func TestIncludedSourcesSearchesAsTheBuildDoes(t *testing.T) {
	const main = "%include \"lib/mid.inc\"\n%include \"only.inc\"\n%include \"both.inc\"\n"
	files := map[string]string{
		"src/main.asm": main,
		// No assembler searches the folder of the including file.
		"lib/mid.inc":    "%include \"who.inc\"\n%include \"beside.inc\"\n",
		"lib/who.inc":    "; beside the including file\n",
		"src/who.inc":    "; beside the main source\n",
		"lib/beside.inc": "; not found by a build\n",
		"inc/only.inc":   "; through include_paths\n",
		"both.inc":       "; root\n",
		"inc/both.inc":   "; include_paths\n",
	}

	var got []string
	for _, inc := range includedIn(files, "src/main.asm", "inc") {
		got = append(got, inc.DocID)
	}
	assert.Equal(t, []string{"lib/mid.inc", "src/who.inc", "inc/only.inc", "both.inc"}, got)
}
