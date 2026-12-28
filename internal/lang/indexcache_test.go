package lang

import (
	"cmp"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// extractOutlineReference is ExtractOutline as it was when it read the whole
// source each time. It scans src for sections, global/local labels, macros, and
// numeric/constant definitions in both Intel/NASM and AT&T/GAS dialects.
// assembler decides how literals and comments are read; if it is "", docID's
// extension does.
func extractOutlineReference(docID, src, assembler string) []Symbol {
	if src == "" {
		return nil
	}
	rules := dialectOf(assembler, docID)

	var (
		symbols       []Symbol
		activeSection string
		lastGlobal    string
		prevComment   string
	)

	for ln := range codeLines(rules, src) {
		attached := commentText(ln.comment, ln.block)
		if ln.isBlank() {
			// Remember a comment-only line so the next declaration can attach it.
			// The lines of a block comment without text, such as " */", keep it, and
			// so does the rest of a comment that may have begun beside code.
			if !ln.goesOn && (attached != "" || !ln.block) {
				prevComment = attached
			}
			continue
		}
		attached = cmp.Or(attached, prevComment)
		prevComment = ""

		for _, st := range ln.stmts {
			// A label is followed by the rest of its statement, which can declare more.
			for code, col, more := st.code, st.col, true; more; {
				sym := Symbol{DocID: docID, Comment: attached}
				var (
					colOff int
					ok     bool
				)
				more = false
				// 1. Section directive: `section .text`, `.section .rodata`, `.text`, `.data`, `.bss`, `.rodata`
				// 2. Macros: GAS `.macro NAME`, NASM `%macro NAME`, `%define NAME`
				// 3. Constants: GAS `.equ NAME, expr`, `.set NAME, expr`, NASM `NAME equ expr` / `NAME = expr`
				// 4. Label definition: `name:` or `.local:` (outside quotes/comments)
				if sym.Name, colOff, ok = parseSectionDirective(code); ok {
					sym.Kind = SymbolSection
					activeSection = sym.Name
				} else if sym.Name, colOff, ok = parseMacroDirective(code); ok {
					sym.Kind = SymbolMacro
				} else if sym.Name, colOff, ok = parseEquDirective(code); ok {
					sym.Kind = SymbolEqu
				} else if sym.Name, colOff, ok = parseLabelDef(code); ok {
					more = true
					if isLocalName(sym.Name) {
						sym.Kind = SymbolLocalLabel
						sym.Parent = lastGlobal
					} else {
						sym.Kind = SymbolLabel
						lastGlobal = sym.Name
					}
				} else {
					break
				}
				colOff += col
				sym.Section = activeSection
				sym.Line, sym.Col, sym.LineText = ln.at(colOff)
				sym.LineText = strings.TrimSpace(sym.LineText)
				sym.Start = ln.start + colOff
				sym.End = sym.Start + utf8.RuneCountInString(sym.Name)
				symbols = append(symbols, sym)
				if more {
					_, code, _ = strings.Cut(code, ":")
					col = colOff + utf8.RuneCountInString(sym.Name) + 1
				}
			}
		}
	}

	return symbols
}

// extractIncludesReference is the same for ExtractIncludes. It scans src for GAS `.include "..."` and NASM `%include "..."`
// / `%include '...'` directives, returning exact quote-interior rune offsets.
// assembler decides how literals and comments are read.
func extractIncludesReference(docID, src, assembler string) []IncludeRef {
	if src == "" {
		return nil
	}
	rules := dialectOf(assembler, docID)

	var refs []IncludeRef
	for ln, st := range statements(rules, src) {
		code := st.code
		trimmed := strings.TrimLeft(code, " \t")
		leadRunes := utf8.RuneCountInString(code) - utf8.RuneCountInString(trimmed)
		lower := strings.ToLower(trimmed)
		var rest string
		var kwLen int
		switch {
		case strings.HasPrefix(lower, ".include"):
			kwLen = len(".include")
			rest = trimmed[kwLen:]
		case strings.HasPrefix(lower, "%include"):
			kwLen = len("%include")
			rest = trimmed[kwLen:]
		}
		if rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
			afterWS := strings.TrimLeft(rest, " \t")
			wsRunes := utf8.RuneCountInString(rest) - utf8.RuneCountInString(afterWS)
			if len(afterWS) >= 2 && (afterWS[0] == '"' || afterWS[0] == '\'') {
				q := afterWS[0]
				if closeIdx := strings.IndexByte(afterWS[1:], q); closeIdx > 0 {
					target := afterWS[1 : 1+closeIdx]
					colOff := st.col + leadRunes + kwLen + wsRunes + 1
					start := ln.start + colOff
					line, col, _ := ln.at(colOff)
					refs = append(refs, IncludeRef{
						DocID:  docID,
						Target: target,
						Line:   line,
						Col:    col,
						Start:  start,
						End:    start + utf8.RuneCountInString(target),
					})
				}
			}
		}
	}
	return refs
}

func TestIndexCacheMatchesFresh(t *testing.T) {
	t.Parallel()
	randomEdits(t, func() func(*testing.T, string, string) {
		var c IndexCache
		rng := rand.New(rand.NewPCG(5, 6))
		files := map[string]string{"b.s": "# doc\nhelper: ret\n.include \"a.s\"\n"}
		return func(t *testing.T, src, assembler string) {
			files["a.s"] = src
			switch rng.IntN(8) {
			case 0:
				files["c.s"] = "other: nop\n" + src
			case 1:
				delete(files, "c.s")
			}
			paths := slices.Sorted(maps.Keys(files))
			got := c.Update(files, paths, assembler)
			assert.Equal(t, BuildWorkspaceIndex(files, paths, assembler), got)
			for id, text := range files {
				assertItems(t, extractOutlineReference(id, text, assembler), got.outlines[id], "outline of "+id)
				assertItems(t, extractIncludesReference(id, text, assembler), got.includes[id], "includes of "+id)
				assertItems(t, got.outlines[id], ExtractOutline(id, text, assembler), "ExtractOutline of "+id)
				assertItems(t, got.includes[id], ExtractIncludes(id, text, assembler), "ExtractIncludes of "+id)
			}
		}
	})
}

// Other goroutines read an index while the next one is made.
func TestIndexCacheKeepsOldIndexes(t *testing.T) {
	t.Parallel()
	var c IndexCache
	src := strings.Repeat("# doc\nf: nop\n.L1: ret\n.include \"b.s\"\n", 20)
	files := map[string]string{"a.s": src}
	c.Update(files, nil, "gas")
	files["a.s"] = "nop\n" + src // the first change makes the cache of lines
	old := c.Update(files, nil, "gas")
	outline, includes, globals := slices.Clone(old.outlines["a.s"]), slices.Clone(old.includes["a.s"]), slices.Clone(old.globalSyms)
	require.NotEmpty(t, outline)
	require.NotEmpty(t, includes)
	for range 50 {
		files["a.s"] = "g: nop\n" + files["a.s"]
		c.Update(files, nil, "gas")
	}
	assert.Equal(t, outline, old.outlines["a.s"])
	assert.Equal(t, includes, old.includes["a.s"])
	assert.Equal(t, globals, old.globalSyms)
	assert.Equal(t, "nop\n"+src, old.files["a.s"])
}

// A workspace can have thousands of files, of which few are edited.
func TestIndexCacheKeepsLinesOfEditedFilesOnly(t *testing.T) {
	t.Parallel()
	var c IndexCache
	files := map[string]string{"a.s": "a: nop\n", "b.s": "b: nop\n"}
	c.Update(files, nil, "gas")
	files["a.s"] = "a: ret\n"
	c.Update(files, nil, "gas")
	require.Contains(t, c.files, "b.s")
	assert.NotNil(t, c.files["a.s"].blocks)
	assert.Nil(t, c.files["b.s"].blocks)
	delete(files, "b.s")
	c.Update(files, nil, "gas")
	assert.NotContains(t, c.files, "b.s", "a file that is gone")
}
