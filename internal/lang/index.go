package lang

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TargetKind distinguishes symbol definitions from include files.
type TargetKind uint8

const (
	// TargetSymbol identifies a label, macro, or constant definition.
	TargetSymbol TargetKind = iota + 1
	// TargetInclude identifies an included source file.
	TargetInclude
)

// DefTarget is a resolved Go-to-Definition destination.
type DefTarget struct {
	Kind  TargetKind
	DocID string
	Name  string
	Line  int // 1-based
	Col   int // 1-based
}

// Reference is one definition or usage of a symbol in the workspace.
type Reference struct {
	DocID    string
	Name     string
	Line     int // 1-based
	Col      int // 1-based
	Start    int // 0-based rune offset
	End      int // 0-based rune offset
	LineText string
	IsDef    bool
}

// CompletionKind tags a completion item for theme coloring and badge text.
type CompletionKind string

// CompletionItem is a UI-agnostic completion suggestion.
type CompletionItem struct {
	Label      string
	InsertText string
	Kind       CompletionKind
	Detail     string
	FilterText string
	Score      int
}

// WorkspaceIndex indexes symbols, includes, and workspace file paths across all
// open and on-disk workspace assembly files. Immutable once built.
type WorkspaceIndex struct {
	files       map[string]string
	allRelPaths []string
	pathSet     map[string]bool
	outlines    map[string][]Symbol
	includes    map[string][]IncludeRef
	globalSyms  []Symbol
}

var (
	gasDirectives = []string{
		".text", ".data", ".bss", ".rodata", ".section", ".globl", ".global",
		".extern", ".equ", ".set", ".macro", ".endm", ".include",
		".byte", ".word", ".long", ".quad", ".ascii", ".asciz", ".string",
		".align", ".balign", ".p2align", ".space", ".skip", ".zero",
		".intel_syntax", ".att_syntax", ".type", ".size",
	}
	nasmDirectives = []string{
		"section", "segment", "global", "extern", "default", "rel", "bits",
		"use64", "equ", "db", "dw", "dd", "dq", "resb", "resw", "resd", "resq",
		"times", "byte", "word", "dword", "qword", "ptr", "%include",
		"%define", "%macro", "%endmacro", "%if", "%ifdef", "%endif", "align",
	}
)

// BuildWorkspaceIndex builds an immutable symbol and include index across files.
func BuildWorkspaceIndex(files map[string]string, allRelPaths []string) *WorkspaceIndex {
	idx := &WorkspaceIndex{
		files:       maps.Clone(files),
		allRelPaths: slices.Clone(allRelPaths),
		pathSet:     make(map[string]bool, len(files)+len(allRelPaths)),
		outlines:    make(map[string][]Symbol, len(files)),
		includes:    make(map[string][]IncludeRef, len(files)),
	}
	for _, p := range allRelPaths {
		idx.pathSet[normalizeRel(p)] = true
	}
	for _, docID := range slices.Sorted(maps.Keys(files)) {
		idx.pathSet[normalizeRel(docID)] = true
		src := files[docID]
		syms := ExtractOutline(docID, src)
		idx.outlines[docID] = syms
		idx.includes[docID] = ExtractIncludes(docID, src)
		for _, s := range syms {
			if s.Kind != SymbolLocalLabel && s.Kind != SymbolSection {
				idx.globalSyms = append(idx.globalSyms, s)
			}
		}
	}
	return idx
}

// Outline returns a copy of the extracted outline symbols for docID.
func (idx *WorkspaceIndex) Outline(docID string) []Symbol {
	if idx == nil {
		return nil
	}
	return slices.Clone(idx.outlines[docID])
}

// LookupSymbol finds a symbol definition visible from docID.
func (idx *WorkspaceIndex) LookupSymbol(docID, name string) (Symbol, bool) {
	if idx == nil || name == "" {
		return Symbol{}, false
	}
	// Prefer same-file definition.
	for _, s := range idx.outlines[docID] {
		if s.Kind != SymbolSection && s.Name == name {
			return s, true
		}
	}
	// Then directly included files.
	for _, inc := range idx.includes[docID] {
		if resolved, ok := idx.resolveIncludePath(docID, inc.Target); ok {
			for _, s := range idx.outlines[resolved] {
				if s.Kind != SymbolSection && s.Name == name {
					return s, true
				}
			}
		}
	}
	// Then any other workspace file (already deterministically sorted).
	for _, s := range idx.globalSyms {
		if s.Name == name {
			return s, true
		}
	}
	return Symbol{}, false
}

// ResolveDefinition resolves a Go-to-Definition target at runeOff in docID.
func (idx *WorkspaceIndex) ResolveDefinition(docID string, runeOff int) (DefTarget, bool) {
	if idx == nil {
		return DefTarget{}, false
	}
	src, ok := idx.files[docID]
	if !ok {
		return DefTarget{}, false
	}

	// 1. Include directive path.
	for _, inc := range idx.includes[docID] {
		if runeOff >= inc.Start && runeOff <= inc.End {
			target, ok := idx.resolveIncludePath(docID, inc.Target)
			if !ok {
				return DefTarget{}, false
			}
			return DefTarget{
				Kind:  TargetInclude,
				DocID: target,
				Name:  target,
				Line:  1,
				Col:   1,
			}, true
		}
	}

	runes := []rune(src)
	if runeOff < 0 || runeOff > len(runes) {
		return DefTarget{}, false
	}
	if inCommentOrString(docID, runes, runeOff) {
		return DefTarget{}, false
	}

	ident := identAtRune(runes, clampIdentRune(runes, runeOff))
	ident = ident[immediateSkip([]rune(ident)):]
	if ident == "" {
		return DefTarget{}, false
	}

	// 2. Local label scoped to enclosing global label in the same file.
	if strings.HasPrefix(ident, ".") || strings.HasPrefix(ident, "@@") {
		line1 := 1 + countNewlines(runes[:min(runeOff, len(runes))])
		parent := idx.enclosingGlobalLabel(docID, line1)
		for _, s := range idx.outlines[docID] {
			if s.Kind == SymbolLocalLabel && s.Name == ident && localScope(docID, s.Parent) == parent {
				return DefTarget{Kind: TargetSymbol, DocID: s.DocID, Name: s.Name, Line: s.Line, Col: s.Col}, true
			}
		}
		return DefTarget{}, false
	}

	// 3. Global symbol lookup (same file → includes → workspace).
	sym, found := idx.LookupSymbol(docID, ident)
	if !found {
		return DefTarget{}, false
	}
	return DefTarget{Kind: TargetSymbol, DocID: sym.DocID, Name: sym.Name, Line: sym.Line, Col: sym.Col}, true
}

// FindReferences returns all definitions and usages of the symbol at runeOff in docID.
func (idx *WorkspaceIndex) FindReferences(docID string, runeOff int) (symName string, refs []Reference) {
	if idx == nil {
		return "", nil
	}
	src, ok := idx.files[docID]
	if !ok {
		return "", nil
	}
	runes := []rune(src)
	if inCommentOrString(docID, runes, runeOff) {
		return "", nil
	}
	ident := identAtRune(runes, clampIdentRune(runes, runeOff))
	ident = ident[immediateSkip([]rune(ident)):]
	if ident == "" {
		return "", nil
	}
	ident = strings.TrimSuffix(ident, ":")

	isLocal := strings.HasPrefix(ident, ".") || strings.HasPrefix(ident, "@@")
	var targetParent string
	var docOrder []string
	if isLocal {
		line1 := 1 + countNewlines(runes[:min(runeOff, len(runes))])
		targetParent = idx.enclosingGlobalLabel(docID, line1)
		docOrder = []string{docID}
	} else {
		docOrder = slices.Sorted(maps.Keys(idx.files))
	}

	for _, id := range docOrder {
		fileSrc := idx.files[id]
		defSet := make(map[int]bool)
		for _, s := range idx.outlines[id] {
			if s.Name == ident && (!isLocal || localScope(id, s.Parent) == targetParent) {
				defSet[s.Start] = true
			}
		}
		lineNum := 0
		lineStart := 0
		curParent := ""
		for rawLine := range strings.SplitSeq(fileSrc, "\n") {
			lineNum++
			code, _ := splitCodeAndComment(rawLine, quoteRulesOf(id))
			if name, _, ok := parseLabelDef(code); ok && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "@@") {
				curParent = name
			}
			if isLocal && localScope(id, curParent) != targetParent {
				lineStart += utf8.RuneCountInString(rawLine) + 1
				continue
			}
			trimmedLine := strings.TrimSpace(rawLine)
			colStart := 0
			q := quoteScanner{rules: quoteRulesOf(id)}
			lineRunes := []rune(code)
			for i := 0; i < len(lineRunes); {
				r := lineRunes[i]
				if q.quoted(r) {
					i++
					continue
				}
				if isIdentRune(r) {
					j := i
					for j < len(lineRunes) && isIdentRune(lineRunes[j]) {
						j++
					}
					wi := i + immediateSkip(lineRunes[i:j])
					word := string(lineRunes[wi:j])
					if word == ident {
						// Skip if preceded by '%' (register) or if it's a pure register/mnemonic unless it's a defined symbol.
						isReg := i > 0 && lineRunes[i-1] == '%'
						if !isReg {
							start := lineStart + wi
							refs = append(refs, Reference{
								DocID:    id,
								Name:     ident,
								Line:     lineNum,
								Col:      wi + 1,
								Start:    start,
								End:      lineStart + j,
								LineText: trimmedLine,
								IsDef:    defSet[start],
							})
						}
					}
					i = j
					continue
				}
				i++
				_ = colStart
			}
			lineStart += utf8.RuneCountInString(rawLine) + 1
		}
	}
	return ident, refs
}

// Complete produces ranked, dialect-aware completion candidates at runeOff in docID.
func (idx *WorkspaceIndex) Complete(docID string, runeOff int, prefix string, flavor SyntaxFlavor, assembler string) []CompletionItem {
	if idx == nil {
		return nil
	}
	src := idx.files[docID]
	runes := []rune(src)
	if runeOff < 0 {
		runeOff = 0
	}
	if runeOff > len(runes) {
		runeOff = len(runes)
	}

	lineStart := runeOff
	for lineStart > 0 && runes[lineStart-1] != '\n' {
		lineStart--
	}
	before := string(runes[lineStart:runeOff])
	beforeLower := strings.ToLower(before)

	// 1. Inside an include directive quote: suggest workspace files.
	if strings.Contains(beforeLower, ".include") || strings.Contains(beforeLower, "%include") {
		if HasUnclosedQuote(before) {
			q := prefix
			if q == "" {
				if idxQ := strings.LastIndexAny(before, "\"'`"); idxQ >= 0 {
					q = before[idxQ+1:]
				}
			}
			return idx.completeFiles(q)
		}
	}

	q := strings.ToLower(prefix)
	// Determine whether caret is in instruction or operand position.
	trimmed := strings.TrimLeft(before, " \t")
	if colon := findLabelColon(trimmed); colon >= 0 {
		trimmed = strings.TrimLeft(trimmed[colon+1:], " \t")
	}
	operandMode := strings.ContainsAny(trimmed, " \t")

	var items []CompletionItem
	seen := make(map[string]bool, 128)
	add := func(label, insert string, kind CompletionKind, detail string, baseScore int) {
		if label == "" || seen[label] {
			return
		}
		score := matchScore(strings.ToLower(label), q, baseScore)
		if score < 0 {
			return
		}
		seen[label] = true
		items = append(items, CompletionItem{
			Label:      label,
			InsertText: insert,
			Kind:       kind,
			Detail:     detail,
			FilterText: label,
			Score:      score,
		})
	}

	regBase := 20
	mnemBase := 80
	dirBase := 60
	symBase := 50
	if operandMode {
		regBase = 90
		symBase = 80
		mnemBase = 10
		dirBase = 30
	}

	// Registers
	usePct := flavor == SyntaxATT
	for _, r := range AllRegisters() {
		label := r
		if usePct {
			label = "%" + r
		}
		detail := ""
		if info, ok := LookupRegister(r); ok && info.Bits > 0 {
			detail = info.ABIRole
		}
		score := regBase + regPriorityBoost(r)
		add(label, label, "register", detail, score)
	}

	// Directives
	dirs := nasmDirectives
	if UsesGASSyntax(assembler) || flavor == SyntaxATT {
		dirs = gasDirectives
	}
	for _, d := range dirs {
		add(d, d, "directive", "directive", dirBase)
	}

	// Workspace symbols (labels, macros, equs)
	for _, s := range idx.globalSyms {
		kind := CompletionKind("label")
		if s.Kind == SymbolMacro {
			kind = "macro"
		}
		add(s.Name, s.Name, kind, s.DocID, symBase)
	}

	// Mnemonics
	for _, m := range AllMnemonics() {
		detail := ""
		if entry, ok := isaTable[m]; ok {
			if flavor == SyntaxATT && len(entry.ATTForms) > 0 {
				detail = entry.ATTForms[0]
			} else if len(entry.IntelForms) > 0 {
				detail = entry.IntelForms[0]
			}
		}
		add(m, m, "mnemonic", detail, mnemBase)
	}

	slices.SortFunc(items, func(a, b CompletionItem) int {
		if c := cmp.Compare(b.Score, a.Score); c != 0 {
			return c
		}
		return cmp.Compare(a.Label, b.Label)
	})
	if len(items) > 80 {
		items = items[:80]
	}
	return items
}

func (idx *WorkspaceIndex) completeFiles(prefix string) []CompletionItem {
	q := strings.ToLower(prefix)
	var items []CompletionItem
	for _, p := range slices.Sorted(maps.Keys(idx.pathSet)) {
		score := matchScore(strings.ToLower(p), q, 100)
		if score < 0 {
			continue
		}
		items = append(items, CompletionItem{
			Label:      p,
			InsertText: p,
			Kind:       "file",
			Detail:     "workspace file",
			FilterText: p,
			Score:      score,
		})
	}
	slices.SortFunc(items, func(a, b CompletionItem) int {
		if c := cmp.Compare(b.Score, a.Score); c != 0 {
			return c
		}
		return cmp.Compare(a.Label, b.Label)
	})
	if len(items) > 80 {
		items = items[:80]
	}
	return items
}

func (idx *WorkspaceIndex) resolveIncludePath(docID, rawTarget string) (string, bool) {
	rawTarget = strings.ReplaceAll(strings.TrimSpace(rawTarget), "\\", "/")
	if rawTarget == "" || path.IsAbs(rawTarget) {
		return "", false
	}
	// Try relative to current file's directory first.
	dir := path.Dir(normalizeRel(docID))
	cand := path.Clean(path.Join(dir, rawTarget))
	if !strings.HasPrefix(cand, "..") && !path.IsAbs(cand) && idx.pathSet[cand] {
		return cand, true
	}
	// Fallback to workspace root.
	rootCand := path.Clean(rawTarget)
	if !strings.HasPrefix(rootCand, "..") && !path.IsAbs(rootCand) && idx.pathSet[rootCand] {
		return rootCand, true
	}
	return "", false
}

// localScope returns the label a local (dot-prefixed) label of docID belongs
// to. NASM scopes a local to the global label above it. A GAS source (.s, .S)
// has no such rule, so a local there is visible from the whole file and its
// scope is "".
func localScope(docID, enclosing string) string {
	if strings.EqualFold(path.Ext(docID), ".s") {
		return ""
	}
	return enclosing
}

// IsNASMSource reports whether docID names a NASM source (.asm, .nasm),
// where only backtick strings take backslash escapes. Include files (.inc)
// and other names are ambiguous and get the safe default, see quoteScanner.
func IsNASMSource(docID string) bool {
	switch strings.ToLower(path.Ext(docID)) {
	case ".asm", ".nasm":
		return true
	}
	return false
}

// quoteRulesOf returns the quoting rules of the source docID names.
func quoteRulesOf(docID string) quoteRules {
	switch {
	case IsNASMSource(docID):
		return quotesNASM
	case strings.EqualFold(path.Ext(docID), ".s"):
		return quotesGAS
	}
	return quotesNeutral
}

// immediateSkip is the length of a leading '$' that is not part of a symbol's
// name: the AT&T immediate marker in "mov $msg, %rsi" and the NASM identifier
// escape. A '$' before a digit starts a number, and a lone '$' is the
// current address.
func immediateSkip(word []rune) int {
	if len(word) > 1 && word[0] == '$' && (word[1] == '_' || word[1] == '.' || unicode.IsLetter(word[1])) {
		return 1
	}
	return 0
}

func (idx *WorkspaceIndex) enclosingGlobalLabel(docID string, line1 int) string {
	parent := ""
	for _, s := range idx.outlines[docID] {
		if s.Line > line1 {
			break
		}
		if s.Kind == SymbolLabel {
			parent = s.Name
		}
	}
	return localScope(docID, parent)
}

func regPriorityBoost(r string) int {
	switch r {
	case "rax", "rbx", "rcx", "rdx", "rsi", "rdi", "rbp", "rsp":
		return 4
	case "r8", "r9", "r10", "r11", "r12", "r13", "r14", "r15":
		return 2
	case "eax", "ebx", "ecx", "edx", "esi", "edi", "ebp", "esp":
		return 1
	default:
		return 0
	}
}

func matchScore(candidate, query string, base int) int {
	if query == "" {
		return base
	}
	if candidate == query {
		return base + 100
	}
	if strings.HasPrefix(candidate, query) {
		return base + 60 - min(len(candidate)-len(query), 30)
	}
	if strings.Contains(candidate, query) {
		return base + 20
	}
	return -1
}

func normalizeRel(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = path.Clean(p)
	return strings.TrimPrefix(p, "./")
}

func clampIdentRune(runes []rune, off int) int {
	if len(runes) == 0 {
		return -1
	}
	if off >= len(runes) {
		return len(runes) - 1
	}
	if off > 0 && !isIdentRune(runes[off]) && isIdentRune(runes[off-1]) {
		return off - 1
	}
	return off
}

// HasUnclosedQuote reports whether s ends inside a string or character
// literal, such as a caret within %include "lib or .include "lib. Literals use
// the dialect-neutral rules of quoteScanner.
func HasUnclosedQuote(s string) bool {
	var q quoteScanner
	for _, r := range s {
		q.quoted(r)
	}
	return q.quote != 0
}

// inCommentOrString reports whether rune offset runeOff of docID's runes lies
// in a comment or a string or character literal, by docID's dialect rules
// (see quoteScanner).
func inCommentOrString(docID string, runes []rune, runeOff int) bool {
	runeOff = min(max(runeOff, 0), len(runes))
	start := runeOff
	for start > 0 && runes[start-1] != '\n' {
		start--
	}
	q := quoteScanner{rules: quoteRulesOf(docID)}
	for i := start; i <= runeOff && i < len(runes) && runes[i] != '\n'; i++ {
		r := runes[i]
		if q.quoted(r) {
			if i == runeOff {
				return true
			}
			continue
		}
		if r == ';' || r == '#' || (r == '/' && i+1 < len(runes) && runes[i+1] == '/') {
			return true
		}
	}
	return q.quote != 0
}
