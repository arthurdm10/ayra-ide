package lang

import (
	"slices"
	"strings"
)

// UnreferencedLabels returns labels defined in docID or a file it includes
// (transitively) that nothing in the workspace refers to, in file then line
// order. Entry points (_start, main), names listed in a global, .globl or
// .global directive, and numeric GAS labels are never reported.
func (idx *WorkspaceIndex) UnreferencedLabels(docID string) []Symbol {
	if idx == nil {
		return nil
	}
	type localKey struct{ doc, parent, name string }
	type qualKey struct{ parent, name string }
	var (
		globalRefs = map[string]bool{}
		localRefs  = map[localKey]bool{}
		qualRefs   = map[qualKey]bool{}
		exported   = map[string]bool{}
	)
	for id, src := range idx.files {
		defStarts := make(map[int]bool, len(idx.outlines[id]))
		for _, s := range idx.outlines[id] {
			defStarts[s.Start] = true
		}
		scanIdents(id, src, func(o identOcc) {
			if defStarts[o.start] {
				return
			}
			if i := strings.IndexByte(o.word[1:], '.'); i >= 0 {
				// "label.local": refers to the label and to its local.
				globalRefs[o.word[:i+1]] = true
				qualRefs[qualKey{o.word[:i+1], o.word[i+1:]}] = true
				return
			}
			if isLocalName(o.word) {
				localRefs[localKey{id, localScope(id, o.parent), o.word}] = true
				return
			}
			globalRefs[o.word] = true
		})
		for line := range strings.SplitSeq(src, "\n") {
			code, _ := splitCodeAndComment(line, IsNASMSource(id))
			fields := strings.Fields(code)
			if len(fields) < 2 {
				continue
			}
			switch strings.ToLower(fields[0]) {
			case "global", ".globl", ".global":
				for _, f := range strings.FieldsFunc(strings.Join(fields[1:], " "), func(r rune) bool { return r == ',' || r == ' ' }) {
					exported[f] = true
				}
			}
		}
	}

	var out []Symbol
	seen := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		for _, s := range idx.outlines[id] {
			switch s.Kind {
			case SymbolLabel:
				if s.Name == "_start" || s.Name == "main" || exported[s.Name] || globalRefs[s.Name] || startsWithDigit(s.Name) {
					continue
				}
			case SymbolLocalLabel:
				if localRefs[localKey{id, localScope(id, s.Parent), s.Name}] || qualRefs[qualKey{s.Parent, s.Name}] {
					continue
				}
			default:
				continue
			}
			out = append(out, s)
		}
		for _, inc := range idx.includes[id] {
			if resolved, ok := idx.resolveIncludePath(id, inc.Target); ok {
				walk(resolved)
			}
		}
	}
	walk(docID)
	return slices.Clip(out)
}
