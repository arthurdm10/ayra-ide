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
	assembler   string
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
// All files are read by the rules of assembler ("gas", "nasm" or "clang"),
// whatever their extensions, because the IDE builds them all with it. If it is
// "", each file's extension decides. Build a new index when the assembler
// changes.
func BuildWorkspaceIndex(files map[string]string, allRelPaths []string, assembler string) *WorkspaceIndex {
	var c IndexCache
	return c.Update(files, allRelPaths, assembler)
}

// IndexCache builds the index of a workspace again after an edit, reading only
// what changed. The zero value is ready to use. It is not safe for concurrent
// use, but the indexes it returns are.
type IndexCache struct {
	files map[string]*indexedFile
}

// indexedFile is what an IndexCache keeps of a file. The slices are shared with
// the indexes, so they are replaced and never written to.
type indexedFile struct {
	src      string
	rules    dialect
	outline  []Symbol
	includes []IncludeRef
	blocks   *blockCache[outlineFacts] // made by the first edit, as few files get one
}

// update brings f up to date with the text of docID.
func (f *indexedFile) update(docID, src string, rules dialect) {
	switch {
	case src == f.src && rules == f.rules:
		return
	case rules != f.rules:
		f.blocks = nil
		f.outline, f.includes = extractSymbols(docID, src, rules)
	default:
		if f.blocks == nil {
			f.blocks = new(blockCache[outlineFacts])
		}
		f.blocks.update(rules, src, false, func(block string) outlineFacts { return readOutlineFacts(rules, block) })
		f.outline, f.includes = joinOutline(docID, f.blocks.facts, f.blocks.sizes)
	}
	f.src, f.rules = src, rules
}

// Update returns what BuildWorkspaceIndex does.
func (c *IndexCache) Update(files map[string]string, allRelPaths []string, assembler string) *WorkspaceIndex {
	idx := &WorkspaceIndex{
		assembler:   assembler,
		files:       maps.Clone(files),
		allRelPaths: slices.Clone(allRelPaths),
		pathSet:     make(map[string]bool, len(files)+len(allRelPaths)),
		outlines:    make(map[string][]Symbol, len(files)),
		includes:    make(map[string][]IncludeRef, len(files)),
	}
	for _, p := range allRelPaths {
		idx.pathSet[normalizeRel(p)] = true
	}
	if c.files == nil {
		c.files = make(map[string]*indexedFile, len(files))
	}
	maps.DeleteFunc(c.files, func(docID string, _ *indexedFile) bool {
		_, ok := files[docID]
		return !ok
	})
	for _, docID := range slices.Sorted(maps.Keys(files)) {
		idx.pathSet[normalizeRel(docID)] = true
		src, rules := files[docID], dialectOf(assembler, docID)
		file := c.files[docID]
		if file == nil {
			file = &indexedFile{src: src, rules: rules}
			file.outline, file.includes = extractSymbols(docID, src, rules)
			c.files[docID] = file
		}
		file.update(docID, src, rules)
		idx.outlines[docID] = file.outline
		idx.includes[docID] = file.includes
		for _, s := range file.outline {
			if s.Kind != SymbolLocalLabel && s.Kind != SymbolSection {
				idx.globalSyms = append(idx.globalSyms, s)
			}
		}
	}
	return idx
}

// rulesOf returns the dialect rules idx reads docID by.
func (idx *WorkspaceIndex) rulesOf(docID string) dialect {
	return dialectOf(idx.assembler, docID)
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
	rules := idx.rulesOf(docID)
	ident := identInCode(rules, runes, runeOff)
	if ident == "" {
		return DefTarget{}, false
	}

	// 2. Local label scoped to enclosing global label in the same file.
	if strings.HasPrefix(ident, ".") || strings.HasPrefix(ident, "@@") {
		line1 := 1 + countNewlines(runes[:min(runeOff, len(runes))])
		parent := idx.enclosingGlobalLabel(docID, line1)
		for _, s := range idx.outlines[docID] {
			if s.Kind == SymbolLocalLabel && s.Name == ident && localScope(rules, s.Parent) == parent {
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
	rules := idx.rulesOf(docID)
	ident := identInCode(rules, runes, runeOff)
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

	macro := idx.isMacro(ident)
	var overloads []paramRange
	if macro && isMnemonic(strings.ToLower(ident)) {
		overloads = idx.macroOverloads(ident)
	}
	for _, id := range docOrder {
		fileSrc := idx.files[id]
		rules := idx.rulesOf(id)
		defSet := make(map[int]bool)
		for _, s := range idx.outlines[id] {
			if s.Name == ident && (!isLocal || localScope(rules, s.Parent) == targetParent) {
				defSet[s.Start] = true
			}
		}
		instructions := instructionsNamed(rules, fileSrc, ident, macro, overloads)
		scanIdents(rules, fileSrc, func(o identOcc) {
			// A %define value can name a label NASM does not reserve, such as "outs".
			isInstruction := instructions[o.start] && !defSet[o.start] && !defineDirectives[strings.ToLower(firstWord(o.lineText))]
			if o.word != ident || isInstruction || isLocal && localScope(rules, o.parent) != targetParent {
				return
			}
			refs = append(refs, Reference{
				DocID:    id,
				Name:     ident,
				Line:     o.line,
				Col:      o.col,
				Start:    o.start,
				End:      o.end,
				LineText: o.lineText,
				IsDef:    defSet[o.start],
			})
		})
	}
	return ident, refs
}

// isMacro reports whether name is defined as a macro in the workspace.
func (idx *WorkspaceIndex) isMacro(name string) bool {
	for _, outline := range idx.outlines {
		for _, s := range outline {
			if s.Kind == SymbolMacro && s.Name == name {
				return true
			}
		}
	}
	return false
}

// instructionsNamed returns the rune offsets in src where name is the
// instruction of that name and so does not refer to a symbol called so, such as
// a GAS function "wait". A macro of the name takes the instruction's place,
// except that NASM does not expand a macro inside its own body, nor where no
// overload takes the number of arguments. Without overloads to tell by, only
// the bodies are left alone.
func instructionsNamed(rules dialect, src, name string, macro bool, overloads []paramRange) map[int]bool {
	if !isMnemonic(strings.ToLower(name)) || macro && rules != dialectNASM {
		return nil
	}
	out := make(map[int]bool)
	for _, t := range tokenize(rules, src) {
		if t.Kind == TokenMnemonic || t.Kind == TokenUnusualMnemonic {
			out[t.Start] = true
		}
	}
	if !macro {
		return out
	}
	own := make(map[int]bool)
	// The open macro bodies, and the counts of those of this name among them.
	type body struct {
		named bool
		rest  int // its greedy parameter, or 0
	}
	var bodies []body
	var enclosing []paramRange
	nameLen := utf8.RuneCountInString(name)
	for ln, st := range statements(rules, src) {
		if opens, named, spec := macroHeader(st.code, name); opens {
			// An unread count gives the zero range. For this name it leaves
			// overloads nil, so the range is not used.
			r, _ := parseParamRange(spec)
			bodies = append(bodies, body{named, r.rest})
			if named {
				enclosing = append(enclosing, r)
			}
			continue
		}
		switch word, _ := splitFirstWord(st.code); strings.ToLower(word) {
		case "%endmacro", "%endm":
			if last := len(bodies) - 1; last >= 0 {
				if bodies[last].named {
					enclosing = enclosing[:len(enclosing)-1]
				}
				bodies = bodies[:last]
			}
			continue
		}
		rest := 0
		if last := len(bodies) - 1; last >= 0 {
			rest = bodies[last].rest
		}
		from := ln.start + st.col
		code := []rune(st.code)
		for i := range code {
			end := i + nameLen
			if !out[from+i] || end > len(code) || string(code[i:end]) != name {
				continue
			}
			expands, known := expandsMacro(rules, string(code[:i]), string(code[end:]), rest, overloads, enclosing)
			if known && !expands || !known && len(enclosing) > 0 {
				own[from+i] = true
			}
		}
	}
	return own
}

// Complete produces ranked completion candidates for prefix, for operands in
// flavor and the directives of the index's assembler. upToCaret is the source
// of docID up to the caret. The caller passes it because the index may have
// been built before the last keystroke.
func (idx *WorkspaceIndex) Complete(docID, upToCaret, prefix string, flavor SyntaxFlavor) []CompletionItem {
	if idx == nil {
		return nil
	}
	before := upToCaret[strings.LastIndexByte(upToCaret, '\n')+1:]
	beforeLower := strings.ToLower(before)

	// 1. Inside an include directive quote: suggest workspace files.
	if strings.Contains(beforeLower, ".include") || strings.Contains(beforeLower, "%include") {
		if hasUnclosedQuote(idx.rulesOf(docID), upToCaret) {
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
	if stmt, inComment := lastStatement(idx.rulesOf(docID), upToCaret); !inComment {
		before = stmt
	}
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
	if UsesGASSyntax(idx.assembler) || flavor == SyntaxATT {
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

// localScope returns the label a local (dot-prefixed) label belongs to in a
// source with the given rules. NASM scopes a local to the global label above
// it. GAS has no such rule, so a local there is visible from the whole file and
// its scope is "".
func localScope(rules dialect, enclosing string) string {
	if rules == dialectGAS {
		return ""
	}
	return enclosing
}

// dialectOf returns the dialect rules to read a source by, and is the only
// place that chooses them. The assembler that builds the source decides. The
// extension of docID is a guess for when assembler is "" or unknown; include
// files (.inc) and other ambiguous names then get the neutral rules.
func dialectOf(assembler, docID string) dialect {
	switch {
	case UsesGASSyntax(assembler):
		return dialectGAS
	case strings.EqualFold(strings.TrimSpace(assembler), "nasm"):
		return dialectNASM
	}
	switch strings.ToLower(path.Ext(docID)) {
	case ".s":
		return dialectGAS
	case ".asm", ".nasm":
		return dialectNASM
	}
	return dialectNeutral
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
	return localScope(idx.rulesOf(docID), parent)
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

// identInCode returns the identifier at runeOff or ending right before it,
// without an immediate prefix, or "" when either place is in a comment or
// literal: after `$'a` the caret is in code, but the a before it is no name.
func identInCode(rules dialect, runes []rune, runeOff int) string {
	off := clampIdentRune(runes, runeOff)
	if off < 0 || inCommentOrString(rules, runes, runeOff) || off != runeOff && inCommentOrString(rules, runes, off) {
		return ""
	}
	ident := identAtRune(runes, off)
	return ident[immediateSkip([]rune(ident)):]
}

// HasUnclosedQuote reports whether before, a source up to the caret, ends inside
// a string or character literal, such as %include "lib or .include "lib. Pass it
// from the start of the source, as for InComment. Literals follow assembler's
// rules, or the neutral ones of quoteScanner if it is "".
func HasUnclosedQuote(before, assembler string) bool {
	return hasUnclosedQuote(dialectOf(assembler, ""), before)
}

func hasUnclosedQuote(rules dialect, before string) bool {
	s := newCodeScanner(rules)
	for i, r := range before {
		s.step(r, byteAfter(before, i))
	}
	return s.quote != 0
}

// inCommentOrString reports whether rune offset runeOff of runes lies in a
// comment or a string or character literal, by rules.
func inCommentOrString(rules dialect, runes []rune, runeOff int) bool {
	runeOff = min(max(runeOff, 0), len(runes))
	s := newCodeScanner(rules)
	class := textCode
	for i, r := range runes[:min(runeOff+1, len(runes))] {
		if i == runeOff && r == '\n' {
			break // the end of the line still belongs to what is open there
		}
		var next rune
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		if c := s.step(r, next); i == runeOff {
			class = c
		}
	}
	return s.inside() || class == textLiteral || class == textBlockComment
}
