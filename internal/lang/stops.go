package lang

import "strings"

// LineStop is where the program stops for a breakpoint on a line of source.
type LineStop uint8

const (
	// StopsHere is a line with code, or one that may have some, such as a macro call.
	StopsHere LineStop = iota
	// StopsBelow is a line without code: GDB moves the breakpoint to the next
	// line that has some.
	StopsBelow
	// StopsNever is a line without code, and with none below it.
	StopsNever
)

// LineStops returns where a breakpoint on each line of src stops, the first line
// at index 0.
func LineStops(src, assembler string) []LineStop {
	r := stopReader{rules: dialectOf(assembler, "")}
	stops := make([]LineStop, 0, strings.Count(src, "\n")+1)
	for ln := range codeLines(r.rules, src) {
		stop := StopsBelow
		if ln.joined { // goes on with a statement; which line has its code is up to the assembler
			stop = StopsHere
		}
		for _, st := range ln.stmts {
			if r.hasCode(trimCode(st.text, r.rules), st.col == 0) {
				stop = StopsHere
			}
		}
		stops = append(stops, stop)
	}
	for i := len(stops) - 1; i >= 0 && stops[i] != StopsHere; i-- {
		stops[i] = StopsNever
	}
	return stops
}

// stopReader is what the lines above say about the code of a line.
type stopReader struct {
	rules  dialect
	macros int  // GAS macro definitions the line is in
	data   bool // in a section that is not executed
}

// hasCode reports whether the debugger can stop at statement code. It is true
// when in doubt.
func (r *stopReader) hasCode(code string, atCol0 bool) bool {
	for code != "" {
		label, rest := splitFormatLabel(code, atCol0)
		if label == "" {
			break
		}
		if rest == "" && !strings.HasSuffix(strings.TrimRight(label, " \t"), ":") {
			break // a label without a colon looks like a macro call
		}
		code, atCol0 = rest, false
	}
	if code == "" {
		return false
	}
	if section, _, ok := parseSectionDirective(strings.TrimLeft(code, "[")); ok {
		r.data = isDataSection(strings.TrimRight(section, "]"))
		return false
	}
	if _, _, ok := parseEquDirective(code); ok {
		return false
	}
	word, rest := cutFirstWord(code)
	word = strings.ToLower(word)
	if r.rules != dialectNASM && word[0] == '.' {
		switch word {
		case ".macro":
			r.macros++
		case ".endm", ".endmacro":
			r.macros = max(r.macros-1, 0)
		case ".rept", ".irp", ".irpc", ".insn":
			return r.macros == 0
		}
		return false // GAS and Clang record no line for data either
	}
	if r.macros > 0 {
		return false // the code is on the line of the call
	}
	switch {
	case strings.ContainsAny(word, "=%[") || strings.HasPrefix(rest, "="):
		return false // an assignment, or a directive of NASM or its preprocessor
	case r.rules != dialectGAS && strings.HasPrefix(word, "res") && itemBytes[word] > 0, word == "equ":
		return false
	case word == "align", word == "times", word == "incbin", formatDataWords[word]:
		return !r.data // NASM records a line for these among code
	case word == "struc", word == "endstruc", word == "istruc", word == "iend", word == "at":
		return false
	}
	return !formatDirective(word)
}

// isDataSection reports whether a section of this name is known to hold no code.
func isDataSection(name string) bool {
	name = strings.Trim(name, `"'`)
	for _, data := range []string{".data", ".bss", ".rodata", ".tdata", ".tbss", ".comment", ".note"} {
		if name == data || strings.HasPrefix(name, data+".") {
			return true
		}
	}
	return false
}
