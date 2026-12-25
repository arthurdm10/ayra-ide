package tutorial

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// markerPair matches the two wordings of one marker. The groups are lazy, so
// the GAS wording may end in a brace. The NASM one may not: renderMarkers
// rejects a brace right after a marker, which could belong to either.
var markerPair = regexp.MustCompile(`(?s)\{\{gas:(.*?)\}\}\{\{nasm:(.*?)\}\}`)

// fenceLine matches the start of a line that parseBodyBlocks takes for a fence.
var fenceLine = regexp.MustCompile("(?m)^[ \\t]*```")

// renderMarkers returns text as one syntax reads it: each
// {{gas:...}}{{nasm:...}} pair becomes the NASM wording for "nasm" and the GAS
// wording otherwise.
//
// Double braces are reserved for markers. Any that are left mean a marker has
// lost its partner, has its halves apart or names another syntax, and that is
// an error: the learner would see the braces. A marker may not hold a fence
// line, which would end a code block for one syntax only, nor sit inside a code
// block, which is written once per syntax instead.
func renderMarkers(text, syntax string) (string, error) {
	if !strings.Contains(text, "{{") && !strings.Contains(text, "}}") {
		return text, nil
	}
	var b strings.Builder
	last := 0
	for _, m := range markerPair.FindAllStringSubmatchIndex(text, -1) {
		if len(fenceLine.FindAllStringIndex(text[:m[0]], -1))%2 == 1 {
			return "", fmt.Errorf("marker inside a code block near %q: close the fence above it, or write the block twice, tagged gas and nasm", clip(text[m[0]:]))
		}
		if strings.HasPrefix(text[m[1]:], "}") {
			return "", fmt.Errorf("brace right after the marker near %q", clip(text[m[0]:]))
		}
		gas, nasm := text[m[2]:m[3]], text[m[4]:m[5]]
		for _, wording := range []string{gas, nasm} {
			switch {
			case strings.Contains(wording, "```"):
				return "", fmt.Errorf("marker spans a code fence near %q", clip(text[m[0]:]))
			case strings.Contains(wording, "{{"), strings.Contains(wording, "}}"):
				return "", fmt.Errorf("unpaired marker near %q", clip(text[m[0]:]))
			}
		}
		b.WriteString(text[last:m[0]])
		if syntax == "nasm" {
			b.WriteString(nasm)
		} else {
			b.WriteString(gas)
		}
		last = m[1]
	}
	b.WriteString(text[last:])
	out := b.String()
	for _, braces := range []string{"{{", "}}"} {
		if i := strings.Index(out, braces); i >= 0 {
			return "", fmt.Errorf("unpaired marker or stray braces near %q", clip(out[i:]))
		}
	}
	return out, nil
}

// clip shortens s for an error message, dropping a character cut in half.
func clip(s string) string {
	return strings.ToValidUTF8(s[:min(len(s), 40)], "")
}

// fileMention matches a whole file name or path in a sentence, without the
// punctuation around it. A slash, hyphen or underscore joins words into one
// name, so main.s/other.s is a path and not two files.
var fileMention = regexp.MustCompile(`[\w-]+(?:[./][\w-]+)*`)

// fileRenamer returns a function that rewrites mentions of first's source
// files to the names v has for them. Lesson text names files as the first
// variant has them (main.s). A later variant holds the same program under
// another extension (main.asm), found by its path without the extension.
//
// A file both variants hold under one name is not a partner: v inherits first's
// other files, and one of them may share the path (main.c next to main.s).
//
// A name that no file of v matches, or more than one, is left alone, and so is
// a name inside a longer one (main.s.bak).
func fileRenamer(first, v Variant) func(string) string {
	renames := make(map[string]string)
	if v.Syntax != first.Syntax {
		for name := range first.Files {
			stem, isSource := strings.CutSuffix(name, ".s")
			if !isSource {
				continue
			}
			var partners []string
			for other := range v.Files {
				if _, shared := first.Files[other]; shared {
					continue
				}
				if strings.TrimSuffix(other, path.Ext(other)) == stem {
					partners = append(partners, other)
				}
			}
			if len(partners) == 1 {
				renames[name] = partners[0]
			}
		}
	}
	if len(renames) == 0 {
		return func(s string) string { return s }
	}
	return func(s string) string {
		return fileMention.ReplaceAllStringFunc(s, func(name string) string { return cmp.Or(renames[name], name) })
	}
}
