// Package lang provides pure-Go x86-64 assembly language analysis for Intel and
// AT&T syntax, read by the rules of GAS, Clang, or NASM: tokenization, outline
// and symbol navigation, completion, instruction docs, formatting, rename,
// include rewriting, source warnings, and debug annotations. It works on source
// text passed in by the caller and is intentionally decoupled from any UI or
// editor rendering packages.
package lang

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// TokenKind classifies a lexical token produced by TokenizeX86.
type TokenKind uint8

const (
	// TokenMnemonic identifies an x86-64 instruction mnemonic (Intel or AT&T).
	TokenMnemonic TokenKind = iota + 1
	// TokenRegister identifies an x86-64 general-purpose, instruction-pointer, or SIMD register.
	TokenRegister
	// TokenDirective identifies an assembler directive or operand size qualifier.
	TokenDirective
	// TokenLabel identifies a label definition including its trailing colon.
	TokenLabel
	// TokenNumber identifies a numeric literal or AT&T immediate value.
	TokenNumber
	// TokenString identifies a single- or double-quoted string or character literal.
	TokenString
	// TokenComment identifies a line comment, or a whole block comment, which
	// can span lines.
	TokenComment
	// TokenUnusualMnemonic identifies system, privileged, I/O, or trap instructions
	// (such as SYSCALL, CPUID, RDTSC, UD2, HLT, IN/OUT, and VMX instructions).
	TokenUnusualMnemonic
)

// Token represents a single lexical token using a half-open rune offset range
// [Start, End) into the tokenized source string.
type Token struct {
	Start int
	End   int
	Kind  TokenKind
}

var mnemonics = map[string]struct{}{
	// Data movement & conversion
	"mov": {}, "movabs": {}, "movabsq": {}, "movzx": {}, "movsx": {}, "movsxd": {},
	"movzbq": {}, "movzbl": {}, "movzwq": {}, "movzwl": {},
	"movsbq": {}, "movsbl": {}, "movswq": {}, "movswl": {}, "movslq": {},
	"lea": {}, "xchg": {}, "bswap": {},
	"cbw": {}, "cwd": {}, "cwde": {}, "cdq": {}, "cdqe": {}, "cqo": {},
	"cbtw": {}, "cwtd": {}, "cwtl": {}, "cltd": {}, "cltq": {}, "cqto": {},
	// Conditional moves
	"cmove": {}, "cmovne": {}, "cmovz": {}, "cmovnz": {},
	"cmovg": {}, "cmovge": {}, "cmovl": {}, "cmovle": {},
	"cmova": {}, "cmovae": {}, "cmovb": {}, "cmovbe": {},
	"cmovs": {}, "cmovns": {}, "cmovo": {}, "cmovno": {},
	// Conditional set
	"sete": {}, "setne": {}, "setz": {}, "setnz": {},
	"setg": {}, "setge": {}, "setl": {}, "setle": {},
	"seta": {}, "setae": {}, "setb": {}, "setbe": {},
	"sets": {}, "setns": {}, "seto": {}, "setno": {},
	// Stack
	"push": {}, "pop": {}, "pushfq": {}, "popfq": {}, "enter": {}, "leave": {}, "leaveq": {},
	// Arithmetic
	"add": {}, "adc": {}, "sub": {}, "sbb": {}, "inc": {}, "dec": {}, "neg": {},
	"mul": {}, "imul": {}, "div": {}, "idiv": {},
	// Bitwise & shifts
	"and": {}, "or": {}, "xor": {}, "not": {},
	"shl": {}, "shr": {}, "sar": {}, "sal": {}, "rol": {}, "ror": {},
	"bt": {}, "bts": {}, "btr": {}, "btc": {}, "bsf": {}, "bsr": {},
	"lzcnt": {}, "tzcnt": {}, "popcnt": {},
	// Comparison & control flow
	"cmp": {}, "test": {},
	"jmp": {}, "jmpq": {},
	"je": {}, "jz": {}, "jne": {}, "jnz": {},
	"jg": {}, "jge": {}, "jl": {}, "jle": {},
	"ja": {}, "jae": {}, "jb": {}, "jbe": {},
	"js": {}, "jns": {}, "jo": {}, "jno": {},
	"jp": {}, "jpe": {}, "jnp": {}, "jpo": {},
	"jrcxz": {}, "jecxz": {}, "loop": {}, "loope": {}, "loopne": {},
	"call": {}, "callq": {}, "ret": {}, "retq": {},
	// System & misc
	"syscall": {}, "sysenter": {}, "int": {}, "nop": {}, "hlt": {},
	"endbr32": {}, "endbr64": {}, "ud2": {}, "cpuid": {}, "rdtsc": {},
	// String operations
	"rep": {}, "repe": {}, "repz": {}, "repne": {}, "repnz": {},
	"movsb": {}, "movsw": {}, "movsl": {}, "movsd": {}, "movsq": {},
	"stosb": {}, "stosw": {}, "stosl": {}, "stosd": {}, "stosq": {},
	"scasb": {}, "scasw": {}, "scasl": {}, "scasd": {}, "scasq": {},
	"lodsb": {}, "lodsw": {}, "lodsl": {}, "lodsd": {}, "lodsq": {},
	"cmpsb": {}, "cmpsw": {}, "cmpsl": {}, "cmpsd": {}, "cmpsq": {},
	// SIMD / floating-point
	"movaps": {}, "movups": {}, "movapd": {}, "movupd": {},
	"movss": {}, "movd": {}, "movdqa": {}, "movdqu": {},
	"addps": {}, "addpd": {}, "addss": {}, "addsd": {},
	"subps": {}, "subpd": {}, "subss": {}, "subsd": {},
	"mulps": {}, "mulpd": {}, "mulss": {}, "mulsd": {},
	"divps": {}, "divpd": {}, "divss": {}, "divsd": {},
	"pxor": {}, "xorps": {}, "xorpd": {}, "andps": {}, "orps": {},
	"comiss": {}, "comisd": {}, "ucomiss": {}, "ucomisd": {},
	"cvtsi2ss": {}, "cvtsi2sd": {}, "cvttss2si": {}, "cvttsd2si": {},
	"vaddps": {}, "vaddpd": {}, "vsubps": {}, "vsubpd": {},
	"vmulps": {}, "vmulpd": {}, "vdivps": {}, "vdivpd": {},
	"vmovaps": {}, "vmovups": {}, "vmovdqa": {}, "vmovdqu": {},
	"vpxor": {}, "vzeroupper": {},
}

// attSuffixMask is a bitmask of valid AT&T operand-size suffixes for a base mnemonic.
type attSuffixMask uint8

const (
	attSuffixB attSuffixMask = 1 << iota
	attSuffixW
	attSuffixL
	attSuffixQ

	attSuffixBWLQ = attSuffixB | attSuffixW | attSuffixL | attSuffixQ
	attSuffixWLQ  = attSuffixW | attSuffixL | attSuffixQ
	attSuffixLQ   = attSuffixL | attSuffixQ
)

// attSuffixableMnemonics maps base mnemonics to the AT&T operand-size suffixes
// ('b', 'w', 'l', 'q') they legally accept.
var attSuffixableMnemonics = map[string]attSuffixMask{
	"mov": attSuffixBWLQ, "xchg": attSuffixBWLQ,
	"lea": attSuffixWLQ, "bswap": attSuffixLQ,
	"cmove": attSuffixWLQ, "cmovne": attSuffixWLQ, "cmovz": attSuffixWLQ, "cmovnz": attSuffixWLQ,
	"cmovg": attSuffixWLQ, "cmovge": attSuffixWLQ, "cmovl": attSuffixWLQ, "cmovle": attSuffixWLQ,
	"cmova": attSuffixWLQ, "cmovae": attSuffixWLQ, "cmovb": attSuffixWLQ, "cmovbe": attSuffixWLQ,
	"cmovs": attSuffixWLQ, "cmovns": attSuffixWLQ, "cmovo": attSuffixWLQ, "cmovno": attSuffixWLQ,
	"push": attSuffixWLQ, "pop": attSuffixWLQ,
	"sysret": attSuffixLQ,
	"add":    attSuffixBWLQ, "adc": attSuffixBWLQ, "sub": attSuffixBWLQ, "sbb": attSuffixBWLQ,
	"inc": attSuffixBWLQ, "dec": attSuffixBWLQ, "neg": attSuffixBWLQ,
	"mul": attSuffixBWLQ, "imul": attSuffixBWLQ, "div": attSuffixBWLQ, "idiv": attSuffixBWLQ,
	"and": attSuffixBWLQ, "or": attSuffixBWLQ, "xor": attSuffixBWLQ, "not": attSuffixBWLQ,
	"shl": attSuffixBWLQ, "shr": attSuffixBWLQ, "sar": attSuffixBWLQ, "sal": attSuffixBWLQ,
	"rol": attSuffixBWLQ, "ror": attSuffixBWLQ,
	"cmp": attSuffixBWLQ, "test": attSuffixBWLQ,
	"bt": attSuffixWLQ, "bts": attSuffixWLQ, "btr": attSuffixWLQ, "btc": attSuffixWLQ,
}

var directives = map[string]struct{}{
	"section": {}, "segment": {}, "global": {}, "extern": {}, "default": {}, "rel": {},
	"bits": {}, "use64": {}, "equ": {}, "db": {}, "dw": {}, "dd": {}, "dq": {},
	"resb": {}, "resw": {}, "resd": {}, "resq": {}, "times": {},
	"byte": {}, "word": {}, "dword": {}, "qword": {}, "ptr": {}, "noprefix": {},
	"fword": {}, "tbyte": {}, "oword": {}, "xmmword": {}, "ymmword": {}, "zmmword": {},
}

// instructionPrefixes are the words after which an instruction still follows.
var instructionPrefixes = map[string]bool{
	"lock": true, "rep": true, "repe": true, "repz": true, "repne": true, "repnz": true,
	"xacquire": true, "xrelease": true, "bnd": true, "notrack": true,
	"data16": true, "data32": true, "addr16": true, "addr32": true,
	"cs": true, "ds": true, "es": true, "ss": true, "fs": true, "gs": true,
	"rex": true, "rex64": true, // and every "rex.…", see isInstructionPrefix
}

func isInstructionPrefix(word string) bool {
	lower := strings.ToLower(word)
	return instructionPrefixes[lower] || strings.HasPrefix(lower, "rex.")
}

// defineDirectives name a text to be put in place of a name, so what follows the
// name can be an instruction.
var defineDirectives = map[string]bool{"%define": true, "%xdefine": true, "%idefine": true, "%assign": true}

// TokenizeX86 scans x86-64 assembly source (Intel, GAS, or NASM syntax) and
// returns non-overlapping tokens ordered by rune offset. Punctuation,
// whitespace, and unrecognized identifiers are omitted. A word is a mnemonic
// only where a statement takes its instruction; in an operand, "wait" or "loop"
// is the name of a symbol. assembler decides which
// text is a literal or a comment; if it is "", ';', '#' and "//" all start one.
func TokenizeX86(src, assembler string) []Token {
	return tokenize(dialectOf(assembler, ""), src)
}

func tokenize(rules dialect, src string) []Token {
	if src == "" {
		return nil
	}

	tokens := make([]Token, 0, len(src)/8)
	bytePos := 0
	runePos := 0
	n := len(src)
	scan := newCodeScanner(rules)
	// atInstruction is whether the next word is where an instruction goes.
	atInstruction := true
	// naming is whether the next word is the name a %define gives.
	naming := false

	for bytePos < n {
		if skip := scan.skipComment(src[bytePos:]); skip > 0 {
			runePos += utf8.RuneCountInString(src[bytePos : bytePos+skip])
			bytePos += skip
			tokens[len(tokens)-1].End = runePos
			continue
		}
		r, size := utf8.DecodeRuneInString(src[bytePos:])

		goesOn := scan.continued
		class := scan.step(r, byteAfter(src, bytePos))
		if class == textSeparator || r == '\n' && !goesOn && class != textBlockComment && class != textLiteral {
			atInstruction, naming = true, false
		}
		if class != textCode && class != textSeparator {
			if scan.begins {
				kind := TokenComment
				if class == textLiteral {
					kind = TokenString
				}
				tokens = append(tokens, Token{Start: runePos, Kind: kind})
			}
			bytePos += size
			runePos++
			tokens[len(tokens)-1].End = runePos
			continue
		}

		// Numeric literal (123, 3.14, 0x10, 0b1010, 1_000) or AT&T immediate ($42, $0x10).
		if unicode.IsDigit(r) || (r == '$' && bytePos+size < n && startsWithDigit(src[bytePos+size:])) {
			startRune := runePos
			bytePos += size
			runePos++
			seenDot := false
			for bytePos < n {
				nr, nsize := utf8.DecodeRuneInString(src[bytePos:])
				if nr == '.' && !seenDot && bytePos+nsize < n && startsWithDigit(src[bytePos+nsize:]) {
					seenDot = true
					bytePos += nsize
					runePos++
					continue
				}
				if !unicode.IsLetter(nr) && !unicode.IsDigit(nr) && nr != '_' {
					break
				}
				bytePos += nsize
				runePos++
			}
			tokens = append(tokens, Token{Start: startRune, End: runePos, Kind: TokenNumber})
			continue
		}

		// Identifiers, labels, registers, mnemonics, and directives.
		if unicode.IsLetter(r) || r == '_' || r == '.' || r == '%' {
			startByte := bytePos
			startRune := runePos
			firstRune := r
			bytePos += size
			runePos++
			for bytePos < n {
				ir, isize := utf8.DecodeRuneInString(src[bytePos:])
				if !unicode.IsLetter(ir) && !unicode.IsDigit(ir) && ir != '_' && ir != '.' {
					break
				}
				bytePos += isize
				runePos++
			}
			word := src[startByte:bytePos]

			// Label definition (including local labels such as ".sum_loop:") followed immediately by ':'.
			if bytePos < n && src[bytePos] == ':' && firstRune != '%' && word != "." {
				scan.step(':', byteAfter(src, bytePos))
				bytePos++
				runePos++
				tokens = append(tokens, Token{Start: startRune, End: runePos, Kind: TokenLabel})
				continue
			}

			kind, ok := classifyWord(word, atInstruction && !naming)
			if ok {
				tokens = append(tokens, Token{Start: startRune, End: runePos, Kind: kind})
			}
			switch {
			case naming:
				naming = false
			case !atInstruction || startByte > 0 && src[startByte-1] == '{':
			case defineDirectives[strings.ToLower(word)]:
				naming = true
			default:
				atInstruction = leavesInstructionPosition(rules, src, startByte, word, kind)
			}
			continue
		}

		bytePos += size
		runePos++
	}

	return tokens
}

func startsWithDigit(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsDigit(r)
}

// leavesInstructionPosition reports whether an instruction can still follow
// word, which stood where one goes.
func leavesInstructionPosition(rules dialect, src string, at int, word string, kind TokenKind) bool {
	switch kind {
	case TokenMnemonic, TokenUnusualMnemonic:
		return isInstructionPrefix(word)
	case TokenRegister:
		return true
	}
	// "%1" is a macro parameter, which can stand for a label.
	if len(word) > 1 && word[0] == '%' && word[1] >= '0' && word[1] <= '9' {
		return true
	}
	// NASM takes a first word it does not know for a label without a colon,
	// and "%%name" is a label of a macro.
	if rules == dialectNASM {
		lower := strings.ToLower(word)
		if _, directive := directives[lower]; directive {
			return lower == "times"
		}
		return word == "%" || word[0] != '%' || at > 0 && src[at-1] == '%'
	}
	// GAS takes it for a macro, so its operands follow.
	return isInstructionPrefix(word)
}

// classifyWord gives the kind of word. Where no instruction goes, a mnemonic is
// the name of a symbol and has none.
func classifyWord(word string, atInstruction bool) (TokenKind, bool) {
	lower := strings.ToLower(word)

	if reg, ok := strings.CutPrefix(lower, "%"); ok {
		if _, known := LookupRegister(reg); known {
			return TokenRegister, true
		}
		return 0, false
	}

	if rest, ok := strings.CutPrefix(lower, "."); ok {
		if len(rest) > 0 && ((rest[0] >= 'a' && rest[0] <= 'z') || rest[0] == '_') {
			return TokenDirective, true
		}
		return 0, false
	}

	if _, ok := LookupRegister(lower); ok {
		return TokenRegister, true
	}
	if atInstruction && isMnemonic(lower) {
		if IsUnusualMnemonic(lower) {
			return TokenUnusualMnemonic, true
		}
		return TokenMnemonic, true
	}
	if _, ok := directives[lower]; ok {
		return TokenDirective, true
	}
	return 0, false
}

func isMnemonic(lower string) bool {
	if _, ok := CanonicalMnemonic(lower); ok {
		return true
	}
	if _, ok := mnemonics[lower]; ok {
		return true
	}
	return false
}
