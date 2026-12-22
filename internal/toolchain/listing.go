package toolchain

import (
	"encoding/hex"
	"strconv"
	"strings"
	"unicode"
)

// nasmSourceCol is the 0-based column where NASM prints source text in a
// listing (LIST_INDENT); a "<N>" nesting marker occupies the four before it.
const nasmSourceCol = 40

// ParseListing maps 1-based lines of source to the bytes the assembler
// emitted for them, read from an assembler listing (nasm -l, or as -aln).
// Lines that emit nothing are absent, and the result is never nil.
//
// A listing row counts only when its line number is greater than the last
// matched one and its source text equals that line of source, so rows from
// included files (GAS restarts numbering there) and listings of a source that
// was edited afterwards are dropped rather than misattributed. NASM macro
// expansions are attributed to the line that invoked the macro; rows of
// %include'd files are dropped.
func ParseListing(kind Kind, listing, source string) map[int][]byte {
	lp := listingParser{
		lines: strings.Split(source, "\n"),
		out:   map[int][]byte{},
	}
	for i := range lp.lines {
		lp.lines[i] = strings.TrimRight(lp.lines[i], " \t\r")
	}
	for row := range strings.SplitSeq(listing, "\n") {
		row = strings.TrimRight(row, "\r")
		if kind == KindNASM {
			lp.nasmRow(row)
		} else {
			lp.gasRow(row)
		}
	}
	return lp.out
}

type listingParser struct {
	lines []string
	out   map[int][]byte
	last  int // last source line matched
	owner int // NASM: line receiving depth>0 rows; 0 drops them
	cont  int // line a continuation row appends to; 0 when none pending
}

// match reports whether a depth-0 row numbered n with text belongs to source.
func (lp *listingParser) match(n int, text string) bool {
	return n > lp.last && n <= len(lp.lines) && strings.TrimRight(text, " \t\r") == lp.lines[n-1]
}

func (lp *listingParser) add(line int, b []byte) {
	if len(b) > 0 {
		lp.out[line] = append(lp.out[line], b...)
	}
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

	if lp.cont != 0 { // second half of a row ending in "-"
		lp.add(lp.cont, b)
		if !more {
			lp.cont = 0
		}
		return
	}

	var text string
	if len(row) > nasmSourceCol {
		text = row[nasmSourceCol:]
	}
	marker := ""
	if len(row) > nasmSourceCol-4 {
		marker = strings.TrimSpace(row[nasmSourceCol-4 : min(len(row), nasmSourceCol)])
	}

	target := 0
	if marker != "" { // included file or macro expansion
		target = lp.owner
	} else { // depth 0: a line of the main source
		lp.owner = 0
		if lp.match(n, text) {
			lp.last = n
			target = n
			if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "%include") {
				lp.owner = n
			}
		}
	}
	if target != 0 {
		lp.add(target, b)
		if more {
			lp.cont = target
		}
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

	switch {
	case !hasAddr && !hasText: // continuation of the previous row
		if lp.cont != 0 && n == lp.cont {
			lp.add(n, b)
		}
	case hasText && lp.match(n, text):
		lp.last = n
		lp.cont = n
		lp.add(n, b)
	default:
		lp.cont = 0
	}
}
