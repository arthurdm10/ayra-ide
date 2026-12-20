// Package lang provides pure-Go x86-64 assembly language analysis, including
// syntax tokenization for Intel, GAS, and NASM dialects. It is intentionally
// decoupled from any UI or editor rendering packages.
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
	// TokenComment identifies a line comment starting with ';', '#', or '//'.
	TokenComment
)

// Token represents a single lexical token using a half-open rune offset range
// [Start, End) into the tokenized source string.
type Token struct {
	Start int
	End   int
	Kind  TokenKind
}

var registers = map[string]struct{}{
	// 64-bit GPR and instruction pointer
	"rax": {}, "rbx": {}, "rcx": {}, "rdx": {}, "rsi": {}, "rdi": {}, "rbp": {}, "rsp": {},
	"r8": {}, "r9": {}, "r10": {}, "r11": {}, "r12": {}, "r13": {}, "r14": {}, "r15": {}, "rip": {},
	// 32-bit GPR and instruction pointer
	"eax": {}, "ebx": {}, "ecx": {}, "edx": {}, "esi": {}, "edi": {}, "ebp": {}, "esp": {},
	"r8d": {}, "r9d": {}, "r10d": {}, "r11d": {}, "r12d": {}, "r13d": {}, "r14d": {}, "r15d": {}, "eip": {},
	// 16-bit GPR
	"ax": {}, "bx": {}, "cx": {}, "dx": {}, "si": {}, "di": {}, "bp": {}, "sp": {},
	"r8w": {}, "r9w": {}, "r10w": {}, "r11w": {}, "r12w": {}, "r13w": {}, "r14w": {}, "r15w": {},
	// 8-bit GPR
	"al": {}, "ah": {}, "bl": {}, "bh": {}, "cl": {}, "ch": {}, "dl": {}, "dh": {},
	"sil": {}, "dil": {}, "bpl": {}, "spl": {},
	"r8b": {}, "r9b": {}, "r10b": {}, "r11b": {}, "r12b": {}, "r13b": {}, "r14b": {}, "r15b": {},
	// SIMD (SSE/AVX/AVX-512)
	"xmm0": {}, "xmm1": {}, "xmm2": {}, "xmm3": {}, "xmm4": {}, "xmm5": {}, "xmm6": {}, "xmm7": {},
	"xmm8": {}, "xmm9": {}, "xmm10": {}, "xmm11": {}, "xmm12": {}, "xmm13": {}, "xmm14": {}, "xmm15": {},
	"xmm16": {}, "xmm17": {}, "xmm18": {}, "xmm19": {}, "xmm20": {}, "xmm21": {}, "xmm22": {}, "xmm23": {},
	"xmm24": {}, "xmm25": {}, "xmm26": {}, "xmm27": {}, "xmm28": {}, "xmm29": {}, "xmm30": {}, "xmm31": {},
	"ymm0": {}, "ymm1": {}, "ymm2": {}, "ymm3": {}, "ymm4": {}, "ymm5": {}, "ymm6": {}, "ymm7": {},
	"ymm8": {}, "ymm9": {}, "ymm10": {}, "ymm11": {}, "ymm12": {}, "ymm13": {}, "ymm14": {}, "ymm15": {},
	"ymm16": {}, "ymm17": {}, "ymm18": {}, "ymm19": {}, "ymm20": {}, "ymm21": {}, "ymm22": {}, "ymm23": {},
	"ymm24": {}, "ymm25": {}, "ymm26": {}, "ymm27": {}, "ymm28": {}, "ymm29": {}, "ymm30": {}, "ymm31": {},
	"zmm0": {}, "zmm1": {}, "zmm2": {}, "zmm3": {}, "zmm4": {}, "zmm5": {}, "zmm6": {}, "zmm7": {},
	"zmm8": {}, "zmm9": {}, "zmm10": {}, "zmm11": {}, "zmm12": {}, "zmm13": {}, "zmm14": {}, "zmm15": {},
	"zmm16": {}, "zmm17": {}, "zmm18": {}, "zmm19": {}, "zmm20": {}, "zmm21": {}, "zmm22": {}, "zmm23": {},
	"zmm24": {}, "zmm25": {}, "zmm26": {}, "zmm27": {}, "zmm28": {}, "zmm29": {}, "zmm30": {}, "zmm31": {},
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
	"endbr64": {}, "ud2": {}, "cpuid": {}, "rdtsc": {},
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
	"add": attSuffixBWLQ, "adc": attSuffixBWLQ, "sub": attSuffixBWLQ, "sbb": attSuffixBWLQ,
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
}

// TokenizeX86 scans x86-64 assembly source (Intel, GAS, or NASM syntax) and
// returns non-overlapping tokens ordered by rune offset. Punctuation,
// whitespace, and unrecognized identifiers are omitted.
func TokenizeX86(src string) []Token {
	if src == "" {
		return nil
	}

	tokens := make([]Token, 0, len(src)/8)
	bytePos := 0
	runePos := 0
	n := len(src)

	for bytePos < n {
		r, size := utf8.DecodeRuneInString(src[bytePos:])

		// Line comment: ';', '#', or '//'
		if r == ';' || r == '#' || (r == '/' && bytePos+1 < n && src[bytePos+1] == '/') {
			startRune := runePos
			for bytePos < n {
				cr, csize := utf8.DecodeRuneInString(src[bytePos:])
				if cr == '\n' {
					break
				}
				bytePos += csize
				runePos++
			}
			tokens = append(tokens, Token{Start: startRune, End: runePos, Kind: TokenComment})
			continue
		}

		// String or character literal with backslash escapes; stops at closing quote or '\n'.
		if r == '"' || r == '\'' {
			quote := r
			startRune := runePos
			bytePos += size
			runePos++
			for bytePos < n {
				sr, ssize := utf8.DecodeRuneInString(src[bytePos:])
				if sr == '\n' {
					break
				}
				bytePos += ssize
				runePos++
				if sr == '\\' && bytePos < n {
					nr, nsize := utf8.DecodeRuneInString(src[bytePos:])
					if nr == '\n' {
						break
					}
					bytePos += nsize
					runePos++
					continue
				}
				if sr == quote {
					break
				}
			}
			tokens = append(tokens, Token{Start: startRune, End: runePos, Kind: TokenString})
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
				bytePos++
				runePos++
				tokens = append(tokens, Token{Start: startRune, End: runePos, Kind: TokenLabel})
				continue
			}

			if kind, ok := classifyWord(word); ok {
				tokens = append(tokens, Token{Start: startRune, End: runePos, Kind: kind})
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

func classifyWord(word string) (TokenKind, bool) {
	lower := strings.ToLower(word)

	if reg, ok := strings.CutPrefix(lower, "%"); ok {
		if _, known := registers[reg]; known {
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

	if _, ok := registers[lower]; ok {
		return TokenRegister, true
	}
	if isMnemonic(lower) {
		return TokenMnemonic, true
	}
	if _, ok := directives[lower]; ok {
		return TokenDirective, true
	}
	return 0, false
}

func isMnemonic(lower string) bool {
	if _, ok := mnemonics[lower]; ok {
		return true
	}
	if len(lower) < 2 {
		return false
	}
	var bit attSuffixMask
	switch lower[len(lower)-1] {
	case 'b':
		bit = attSuffixB
	case 'w':
		bit = attSuffixW
	case 'l':
		bit = attSuffixL
	case 'q':
		bit = attSuffixQ
	default:
		return false
	}
	return attSuffixableMnemonics[lower[:len(lower)-1]]&bit != 0
}
