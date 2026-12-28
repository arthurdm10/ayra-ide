package lang

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// identOcc is one identifier word in code (outside comments and quotes).
type identOcc struct {
	word       string
	start, end int    // 0-based rune offsets in the source
	line, col  int    // 1-based
	lineText   string // the trimmed line
	parent     string // enclosing global label at this line, as FindReferences scopes locals
}

// scanIdents calls fn for every identifier word in src's code, skipping
// comments, quoted text (by rules) and %-prefixed register names, with the
// same scoping rules FindReferences uses.
func scanIdents(rules dialect, src string, fn func(identOcc)) {
	parent := ""
	for ln, st := range statements(rules, src) {
		// As ExtractOutline reads them: an equate is no label, and labels stack.
		for code := st.code; ; {
			if _, _, ok := parseEquDirective(code); ok {
				break
			}
			name, _, ok := parseLabelDef(code)
			if !ok {
				break
			}
			if !isLocalName(name) {
				parent = name
			}
			_, code, _ = strings.Cut(code, ":")
		}
		runes := []rune(st.code)
		q := quoteScanner{rules: rules}
		for i := 0; i < len(runes); {
			r := runes[i]
			switch {
			case q.quoted(r):
				i++
			case isIdentRune(r):
				j := i
				for j < len(runes) && isIdentRune(runes[j]) {
					j++
				}
				if i == 0 || runes[i-1] != '%' {
					wi := i + immediateSkip(runes[i:j])
					start := ln.start + st.col
					line, col, text := ln.at(st.col + wi)
					fn(identOcc{
						word: string(runes[wi:j]), start: start + wi, end: start + j,
						line: line, col: col, lineText: strings.TrimSpace(text), parent: parent,
					})
				}
				i = j
			default:
				i++
			}
		}
	}
}

// gasKeywords are the words GAS reads as an operator or a size in Intel syntax,
// so that a label of the name does not assemble or gives a wrong address. AT&T
// syntax takes them, but a source can switch syntax.
var gasKeywords = map[string]bool{
	"and": true, "or": true, "xor": true, "not": true, "shl": true, "shr": true, "mod": true,
	"eq": true, "ne": true, "lt": true, "le": true, "gt": true, "ge": true,
	"offset": true, "ptr": true, "near": true, "far": true, "short": true, "flat": true,
	"byte": true, "word": true, "dword": true, "fword": true, "qword": true, "mmword": true,
	"tbyte": true, "oword": true, "xmmword": true, "ymmword": true, "zmmword": true,
}

// ValidateSymbolName reports why name cannot be a label, macro or constant for
// assembler. NASM reserves instruction names; GAS takes them as labels.
func ValidateSymbolName(name, assembler string) error {
	return validateName(dialectOf(assembler, ""), name)
}

func validateName(rules dialect, name string) error {
	if err := ValidateSymbolText(name); err != nil {
		return err
	}
	if _, ok := LookupISA(name); ok && rules == dialectNASM {
		return fmt.Errorf("%q is an instruction name", name)
	}
	if rules != dialectNASM && gasKeywords[strings.ToLower(name)] {
		return fmt.Errorf("%q is an operator or size in GAS Intel syntax", name)
	}
	return nil
}

// ValidateSymbolText reports why name cannot be a symbol at all. It is the
// check for a symbol that has its name already; a new name also has to pass
// ValidateSymbolName.
func ValidateSymbolText(name string) error {
	if name == "" {
		return errors.New("name is empty")
	}
	if name == "." || name[0] == '$' {
		return fmt.Errorf("%q is not a valid symbol name", name)
	}
	if r, _ := utf8.DecodeRuneInString(name); r >= '0' && r <= '9' {
		return errors.New("name cannot start with a digit")
	}
	for _, r := range name {
		if !isIdentRune(r) {
			return fmt.Errorf("name cannot contain %q", r)
		}
	}
	if _, ok := LookupRegister(name); ok {
		return fmt.Errorf("%q is a register name", name)
	}
	return nil
}

func isLocalName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "@@")
}

// textEdit replaces the runes from start to end of a text.
type textEdit struct {
	start, end int
	text       string
}

// applyEdits returns src with edits, which must not overlap, applied. Bytes that
// are not UTF-8 count as one rune each and are kept, so src is cut and never
// converted to runes.
func applyEdits(src string, edits []textEdit) string {
	slices.SortFunc(edits, func(a, b textEdit) int { return cmp.Compare(a.start, b.start) })
	var out strings.Builder
	at := 0 // the rune src now starts with
	cut := func(end int) string {
		i := 0
		for ; at < end; at++ {
			_, size := utf8.DecodeRuneInString(src[i:])
			i += size
		}
		head := src[:i]
		src = src[i:]
		return head
	}
	for _, e := range edits {
		out.WriteString(cut(e.start))
		out.WriteString(e.text)
		cut(e.end)
	}
	out.WriteString(src)
	return out.String()
}

// RenameEdits returns the new full text of every document that mentions the
// symbol at runeOff, without changing anything. Occurrences in comments and
// strings are left alone. Renaming a global label also rewrites NASM
// qualified references such as "label.local". The returned count is the
// number of replaced occurrences.
func (idx *WorkspaceIndex) RenameEdits(docID string, runeOff int, newName string) (oldName string, edits map[string]string, count int, err error) {
	if idx == nil {
		return "", nil, 0, errors.New("no symbol at cursor")
	}
	oldName, refs := idx.FindReferences(docID, runeOff)
	if oldName == "" || len(refs) == 0 {
		return "", nil, 0, errors.New("no symbol at cursor")
	}
	var def *Reference
	for i := range refs {
		if refs[i].IsDef {
			def = &refs[i]
			break
		}
	}
	if def == nil {
		return oldName, nil, 0, fmt.Errorf("%q is not a label, macro or constant defined in the workspace", oldName)
	}
	// A macro of an instruction's name replaces that instruction everywhere.
	if idx.isMacro(oldName) && isMnemonic(strings.ToLower(newName)) {
		return oldName, nil, 0, fmt.Errorf("%q is an instruction name", newName)
	}
	if err := validateName(idx.rulesOf(def.DocID), newName); err != nil {
		return oldName, nil, 0, err
	}
	if newName == oldName {
		return oldName, nil, 0, errors.New("the new name is the same as the old one")
	}
	local := isLocalName(oldName)
	switch {
	case local && !strings.HasPrefix(newName, oldName[:1]):
		return oldName, nil, 0, errors.New(`local labels must keep their "." prefix`)
	case !local && isLocalName(newName):
		return oldName, nil, 0, errors.New(`a global label cannot start with "."`)
	}

	var parent string
	if local {
		parent = idx.enclosingGlobalLabel(docID, 1+countNewlines([]rune(idx.files[docID])[:min(runeOff, len([]rune(idx.files[docID])))]))
		for _, s := range idx.outlines[docID] {
			if s.Kind == SymbolLocalLabel && localScope(idx.rulesOf(docID), s.Parent) == parent && s.Name == newName {
				return oldName, nil, 0, fmt.Errorf("%q is already defined at %s:%d", newName, s.DocID, s.Line)
			}
		}
	} else {
		for _, s := range idx.globalSyms {
			if s.Name == newName {
				return oldName, nil, 0, fmt.Errorf("%q is already defined at %s:%d", newName, s.DocID, s.Line)
			}
		}
	}

	byDoc := make(map[string][]textEdit)
	for _, r := range refs {
		byDoc[r.DocID] = append(byDoc[r.DocID], textEdit{r.Start, r.End, newName})
		count++
	}
	if !local && idx.isGlobalLabelDef(def) {
		prefix := oldName + "."
		oldLen := utf8.RuneCountInString(oldName)
		for id, src := range idx.files {
			scanIdents(idx.rulesOf(id), src, func(o identOcc) {
				if len(o.word) > len(prefix) && strings.HasPrefix(o.word, prefix) {
					byDoc[id] = append(byDoc[id], textEdit{o.start, o.start + oldLen, newName})
					count++
				}
			})
		}
	} else if local && parent != "" {
		qual := parent + oldName
		parentLen := utf8.RuneCountInString(parent)
		for id, src := range idx.files {
			scanIdents(idx.rulesOf(id), src, func(o identOcc) {
				if o.word == qual {
					byDoc[id] = append(byDoc[id], textEdit{o.start + parentLen, o.end, newName})
					count++
				}
			})
		}
	}

	edits = make(map[string]string, len(byDoc))
	for id, list := range byDoc {
		edits[id] = applyEdits(idx.files[id], list)
	}
	return oldName, edits, count, nil
}

// isGlobalLabelDef reports whether def is the definition of a global label.
func (idx *WorkspaceIndex) isGlobalLabelDef(def *Reference) bool {
	for _, s := range idx.outlines[def.DocID] {
		if s.Start == def.Start && s.Name == def.Name {
			return s.Kind == SymbolLabel
		}
	}
	return false
}
