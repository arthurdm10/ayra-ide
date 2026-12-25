package lang

import "strings"

// SyntaxFlavor identifies the x86-64 assembly operand syntax dialect shown in
// the toolbar and status bar. Its string value is the user-facing label.
type SyntaxFlavor string

const (
	// SyntaxIntel is destination-first syntax without sigils (mov rax, 1),
	// used by NASM and by GAS after ".intel_syntax".
	SyntaxIntel SyntaxFlavor = "Intel"
	// SyntaxATT is source-first syntax with '%' registers and '$' immediates
	// (movq $1, %rax), the GAS default.
	SyntaxATT SyntaxFlavor = "AT&T"
)

// DetectSyntaxFlavor infers whether src uses Intel or AT&T syntax for the
// active assembler ("gas", "nasm" or "clang"; case-insensitive, surrounding
// space ignored).
//
// NASM only accepts Intel syntax, so it always yields SyntaxIntel. Otherwise
// the last ".intel_syntax" or ".att_syntax" directive wins, mirroring how GAS and
// Clang switch modes mid-file. Without a directive, both fall back to their AT&T
// default; for unknown assemblers the presence of '%' registers or '$'
// immediates selects SyntaxATT. Only numeric immediates ($1, $0x10) count as
// markers; symbolic ones such as $msg are not tokenized and are ignored. Comments
// and string literals, as assembler reads them, never influence the result.
func DetectSyntaxFlavor(src, assembler string) SyntaxFlavor {
	return detectFlavor(dialectOf(assembler, ""), src, assembler)
}

// detectFlavor is DetectSyntaxFlavor for a source read by rules, which the
// source's name may have decided.
func detectFlavor(rules dialect, src, assembler string) SyntaxFlavor {
	asm := strings.ToLower(strings.TrimSpace(assembler))
	if asm == "nasm" {
		return SyntaxIntel
	}

	tokens := tokenize(rules, src)
	if len(tokens) == 0 {
		return defaultFlavor(asm, false)
	}

	runes := []rune(src)
	var directive SyntaxFlavor
	attMarker := false

	for _, tok := range tokens {
		switch tok.Kind {
		case TokenDirective:
			// Length pre-checks avoid building a string for every directive.
			switch tok.End - tok.Start {
			case len(".intel_syntax"):
				if strings.EqualFold(string(runes[tok.Start:tok.End]), ".intel_syntax") {
					directive = SyntaxIntel
				}
			case len(".att_syntax"):
				if strings.EqualFold(string(runes[tok.Start:tok.End]), ".att_syntax") {
					directive = SyntaxATT
				}
			}
		case TokenRegister:
			if runes[tok.Start] == '%' {
				attMarker = true
			}
		case TokenNumber:
			if runes[tok.Start] == '$' {
				attMarker = true
			}
		}
	}

	if directive != "" {
		return directive
	}
	return defaultFlavor(asm, attMarker)
}

// UsesGASSyntax reports whether assembler reads GAS directives and operand
// syntax, so that sources written for GAS suit it unchanged. Case and
// surrounding space are ignored.
func UsesGASSyntax(assembler string) bool {
	switch strings.ToLower(strings.TrimSpace(assembler)) {
	case "gas", "clang":
		return true
	}
	return false
}

// defaultFlavor picks the flavor when src contains no syntax directive.
func defaultFlavor(asm string, attMarker bool) SyntaxFlavor {
	if UsesGASSyntax(asm) || attMarker {
		return SyntaxATT
	}
	return SyntaxIntel
}
