package tutorial

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// markerPair matches the two wordings of one marker. The groups are lazy, so a
// wording may itself end in a brace.
var markerPair = regexp.MustCompile(`(?s)\{\{gas:(.*?)\}\}\{\{nasm:(.*?)\}\}`)

// renderMarkers returns text as one syntax reads it: each
// {{gas:...}}{{nasm:...}} pair becomes the NASM wording for "nasm" and the GAS
// wording otherwise.
//
// Double braces are reserved for markers. Any that are left mean a marker has
// lost its partner, has its halves apart or names another syntax, and that is
// an error: the learner would see the braces. A wording that holds a fence
// line is an error too, because it would change where a code block ends for
// one syntax only.
func renderMarkers(text, syntax string) (string, error) {
	if !strings.Contains(text, "{{") && !strings.Contains(text, "}}") {
		return text, nil
	}
	var b strings.Builder
	last := 0
	for _, m := range markerPair.FindAllStringSubmatchIndex(text, -1) {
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

// clip shortens s for an error message.
func clip(s string) string {
	return s[:min(len(s), 40)]
}

// fileRenamer returns a function that rewrites mentions of first's source
// files to the names v has for them. Lesson text names files as the first
// variant has them (main.s). A later variant holds the same program under
// another extension (main.asm), found by its path without the extension.
//
// A file both variants hold under one name is not a partner: v inherits first's
// other files, and one of them may share the path (main.c next to main.s).
//
// A name that no file of v matches, or more than one, is left alone, and so is
// a name inside a longer word.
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
	names := slices.Sorted(maps.Keys(renames))
	for i, name := range names {
		names[i] = regexp.QuoteMeta(name)
	}
	mention := regexp.MustCompile(`\b(?:` + strings.Join(names, "|") + `)\b`)
	return func(s string) string {
		return mention.ReplaceAllStringFunc(s, func(name string) string { return renames[name] })
	}
}
