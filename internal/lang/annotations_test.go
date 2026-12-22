package lang

import (
	"slices"
	"testing"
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
		src  string
		want []Annotation
	}{
		{"nasm assert", "_start:\n\n    mov rax, 1 ; ASSERT $rax == 1\n", []Annotation{text(AnnotationAssert, 3, "$rax == 1")}},
		{"gas watch defaults", "# WATCH counter", []Annotation{watch(1, "counter", 8, "w")}},
		{"slashes width and access", "// WATCH buf,1,RW", []Annotation{watch(1, "buf", 1, "rw")}},
		{"spaces around parts", "; WATCH counter , 4 , r", []Annotation{watch(1, "counter", 4, "r")}},
		{"tabs", ";\tWATCH\tcounter,2", []Annotation{watch(1, "counter", 2, "w")}},
		{"log", "; LOG i={$rcx:d} sum={$rax}", []Annotation{text(AnnotationLog, 1, "i={$rcx:d} sum={$rax}")}},

		{"longer word", "; LOGGING is off", nil},
		{"lower case", "# assert later", nil},
		{"lower case watch", "; watch counter", nil},
		{"suffix", ";ASSERTION x", nil},
		{"inside a string", `db "; ASSERT $rax"`, nil},
		{"keyword not first", "; note: ASSERT $rax == 1", nil},
		{"second marker", ";# WATCH x", nil},
		{"block comment", "/* WATCH x */", nil},

		{"assert empty", "; ASSERT", bad(AnnotationAssert, "ASSERT needs an expression")},
		{"assert empty crlf", "; ASSERT\r\n", bad(AnnotationAssert, "ASSERT needs an expression")},
		{"log empty", "; LOG   ", bad(AnnotationLog, "LOG needs a message")},
		{"watch empty", "; WATCH", bad(AnnotationWatch, "WATCH needs an expression")},
		{"watch width", "; WATCH x,3", bad(AnnotationWatch, widthErr)},
		{"watch width empty", "; WATCH x,", bad(AnnotationWatch, widthErr)},
		{"watch access", "; WATCH x,8,z", bad(AnnotationWatch, accessErr)},
		{"watch arity", "; WATCH a,8,rw,extra", bad(AnnotationWatch, "WATCH takes expr[,width[,access]]")},

		{"crlf and multi-byte", "; café\r\n; ASSERT $rax\r\n", []Annotation{text(AnnotationAssert, 2, "$rax")}},
		{"multi-byte on the line", "db 'é€' ; LOG né={$rax}\n", []Annotation{text(AnnotationLog, 1, "né={$rax}")}},
		{
			"line order",
			"\n; WATCH a\n\n\n; LOG b\n\n\n\n; ASSERT c\n",
			[]Annotation{watch(2, "a", 8, "w"), text(AnnotationLog, 5, "b"), text(AnnotationAssert, 9, "c")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseAnnotations(tt.src); !slices.Equal(got, tt.want) {
				t.Errorf("ParseAnnotations(%q) = %+v, want %+v", tt.src, got, tt.want)
			}
		})
	}
}
