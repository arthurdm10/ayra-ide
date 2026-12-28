package toolchain

import (
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// nasmSourceCol is the 0-based column where NASM prints source text in a
// listing (LIST_INDENT); a "<N>" nesting marker occupies the four before it.
const nasmSourceCol = 40

// gasSourceWidth is the most source text GAS lists of a line, one less than the
// largest --listing-rhs-width it accepts.
const gasSourceWidth = 199

// ParseListing maps 1-based lines to the bytes the assembler emitted for them,
// read from an assembler listing (nasm -l, or as -aln). The first key is docID,
// whose text is source, or the DocID of one of included, the files that source
// includes. Lines that emit nothing are absent, and so are files without bytes.
//
// A listing row counts only when its line number and its source text fit the
// file it has to come from. Rows of a file that is not in included, and
// listings of a source that was edited afterwards, are dropped rather than
// misattributed. NASM macro expansions are attributed to the line that invoked
// the macro. A file included more than once has the bytes of the first time.
func ParseListing(kind Kind, listing, docID, source string, included []lang.IncludedSource) map[string]map[int][]byte {
	lp := listingParser{kind: kind, included: included, out: map[string]map[int][]byte{}}
	lp.push(docID, source, 0)
	for row := range strings.SplitSeq(listing, "\n") {
		row = strings.TrimRight(row, "\r")
		if kind == KindNASM {
			lp.nasmRow(row)
		} else {
			lp.gasRow(row)
		}
	}
	maps.DeleteFunc(lp.out, func(_ string, lines map[int][]byte) bool { return len(lines) == 0 })
	return lp.out
}

type listingParser struct {
	kind     Kind
	included []lang.IncludedSource
	out      map[string]map[int][]byte
	stack    []*listingFile // the built file, then the includes being read
	owner    listingLine    // NASM: receives the rows of a macro expansion
	cont     listingLine    // receives a continuation row
	foreign  int            // GAS: last row of a file that is not known, or 0
}

// listingLine is a line that bytes go to. The zero value drops them.
type listingLine struct {
	out  map[int][]byte
	line int
}

func (l listingLine) add(b []byte) {
	if l.out != nil && len(b) > 0 {
		l.out[l.line] = append(l.out[l.line], b...)
	}
}

// listingFile is one reading of a file.
type listingFile struct {
	id       string
	lines    []string
	includes map[int]string // line -> target as written
	last     int            // last line matched
	out      map[int][]byte // set at the first match; nil when an earlier reading has the bytes
	depth    int            // NASM: the nesting marker of its rows
	started  bool           // NASM: a row was seen
	unknown  bool           // NASM: its rows cannot be placed
}

func (lp *listingParser) push(id, text string, depth int) {
	f := &listingFile{id: id, lines: strings.Split(text, "\n"), includes: map[int]string{}, depth: depth}
	for i := range f.lines {
		f.lines[i] = strings.TrimRight(f.lines[i], " \t\r")
	}
	for _, inc := range lang.ExtractIncludes(id, text, string(lp.kind)) {
		f.includes[inc.Line] = inc.Target
	}
	lp.stack = append(lp.stack, f)
}

// pushInclude starts the file that target names and reports whether it is known.
func (lp *listingParser) pushInclude(target string, depth int) bool {
	i := slices.IndexFunc(lp.included, func(inc lang.IncludedSource) bool { return inc.Target == target })
	if target == "" || i < 0 {
		return false
	}
	lp.push(lp.included[i].DocID, lp.included[i].Text, depth)
	return true
}

// fits reports whether a row numbered n with text can be a line of f that comes
// after the last one.
func (f *listingFile) fits(n int, text string) bool {
	if n <= f.last || n > len(f.lines) {
		return false
	}
	trimmed := strings.TrimRight(text, " \t\r")
	return trimmed == f.lines[n-1] || len(text) >= gasSourceWidth && strings.HasPrefix(f.lines[n-1], trimmed)
}

// place records that a row is line n of f.
func (lp *listingParser) place(f *listingFile, n int) listingLine {
	if _, taken := lp.out[f.id]; f.last == 0 && !taken {
		f.out = map[int][]byte{}
		lp.out[f.id] = f.out
	}
	f.last = n
	return listingLine{f.out, n}
}

// nasmRow handles one row of a NASM listing:
//
//	"%6d %08X <hex, up to 18 chars>" padded to column 36, an optional "<N>"
//	nesting marker at columns 36-39, then source text at column 40.
func (lp *listingParser) nasmRow(row string) {
	if len(row) < 7 {
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(row[:6]))
	if err != nil || n < 1 {
		return
	}
	var hexField string
	if len(row) >= 16 && isHexRun(row[7:15]) {
		hexField = row[16:min(len(row), nasmSourceCol-4)]
	}
	b, more := decodeNASMHex(hexField)

	if lp.cont.line != 0 { // second half of a row ending in "-"
		lp.cont.add(b)
		if !more {
			lp.cont = listingLine{}
		}
		return
	}

	var text string
	if len(row) > nasmSourceCol {
		text = row[nasmSourceCol:]
	}
	depth := 0
	if len(row) > nasmSourceCol-4 {
		marker := strings.TrimSpace(row[nasmSourceCol-4 : min(len(row), nasmSourceCol)])
		if marker != "" {
			if depth, err = strconv.Atoi(strings.Trim(marker, "<>")); err != nil {
				return
			}
		}
	}

	for len(lp.stack) > 1 && lp.stack[len(lp.stack)-1].depth > depth {
		lp.stack = lp.stack[:len(lp.stack)-1]
		lp.owner = listingLine{}
	}
	f := lp.stack[len(lp.stack)-1]
	target := lp.owner // of a macro expansion
	if depth == f.depth {
		target, lp.owner = listingLine{}, listingLine{}
		// nasm 2.15 does not number the rows of an included file from 1.
		if !f.started && depth > 0 && n != 1 {
			f.unknown = true
		}
		f.started = true
		if !f.unknown && f.fits(n, text) {
			target = lp.place(f, n)
			if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "%include") {
				lp.owner = target
			} else if !lp.pushInclude(f.includes[n], depth+1) {
				lp.stack = append(lp.stack, &listingFile{depth: depth + 1, unknown: true})
			}
		}
	}
	target.add(b)
	if more {
		// Its rows are continuations even when the bytes are dropped.
		lp.cont = listingLine{target.out, n}
	}
}

// decodeNASMHex decodes a listing hex field. Relocation brackets are removed
// and their digits kept; a "<rep Nh>" suffix keeps the bytes printed before
// it. more reports a trailing "-", meaning the next row continues the line.
func decodeNASMHex(field string) (b []byte, more bool) {
	field = strings.TrimSpace(field)
	if i := strings.IndexByte(field, '<'); i >= 0 {
		field = field[:i]
	}
	more = strings.HasSuffix(field, "-")
	field = strings.NewReplacer("-", "", "(", "", ")", "", "[", "", "]", "", " ", "").Replace(field)
	b, err := hex.DecodeString(field)
	if err != nil {
		return nil, false
	}
	return b, more
}

func isHexRun(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.Is(unicode.ASCII_Hex_Digit, r) {
			return false
		}
	}
	return true
}

// gasRow handles one row of an `as -aln` listing: "%4d %04x" then groups of
// hex bytes, a tab, and the source. A continuation row has a line number, no
// address, hex groups and no tab.
func (lp *listingParser) gasRow(row string) {
	left, text, hasText := strings.Cut(row, "\t")
	fields := strings.Fields(left)
	if len(fields) == 0 {
		return
	}
	n, err := strconv.Atoi(fields[0])
	if err != nil || n < 1 {
		return
	}
	rest := strings.TrimLeft(left, " ")[len(fields[0]):]
	hasAddr := len(rest) > 1 && rest[0] == ' ' && rest[1] != ' '
	groups := fields[1:]
	if hasAddr {
		groups = groups[1:]
	}
	b, err := hex.DecodeString(strings.Join(groups, ""))
	if err != nil {
		return
	}

	if !hasAddr && !hasText { // continuation of the previous row
		if n == lp.cont.line {
			lp.cont.add(b)
		}
		return
	}
	lp.cont = listingLine{}
	if !hasText {
		return
	}
	if i := lp.gasFile(n, text); i >= 0 {
		lp.stack = lp.stack[:i+1]
		f := lp.stack[i]
		lp.cont = lp.place(f, n)
		lp.cont.add(b)
		lp.pushInclude(f.includes[n], 0)
	}
}

// gasFile returns the index in stack of the file that a row belongs to, or -1.
// GAS does not say where an included file starts or ends, and lists only the
// first reading of it, but it lists every line in order outside .nolist.
func (lp *listingParser) gasFile(n int, text string) int {
	// A row 1 that no file explains starts one that was included from a macro.
	if lp.foreign > 0 && n == lp.foreign+1 {
		lp.foreign = n
		return -1
	}
	lp.foreign = 0
	found := -1
	for i, f := range slices.Backward(lp.stack) {
		if !f.fits(n, text) {
			continue
		}
		if n == f.last+1 {
			return i
		}
		if i > 0 && f.last == 0 {
			continue
		}
		if found >= 0 {
			return -1
		}
		found = i
	}
	if found < 0 && n == 1 && lp.stack[0].last > 0 {
		lp.foreign = n
	}
	return found
}
