package lang

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// RegisterInfo describes an x86-64 register's canonical 64-bit parent, bit width,
// high-byte slice flag, and System V AMD64 ABI role.
type RegisterInfo struct {
	Name    string // lowercase name without '%' (e.g. "eax", "ah", "zmm0", "k1")
	Parent  string // canonical 64-bit architectural parent (e.g. "rax", "zmm0", "rip", "k1")
	Bits    int    // 8, 16, 32, 64, 128, 256, 512
	High8   bool   // true for ah, bh, ch, dh (bits 8..15 of parent)
	ABIRole string // concise SysV AMD64 ABI role
}

var (
	registerTable   map[string]RegisterInfo
	sortedRegisters []string
)

func init() {
	table := make(map[string]RegisterInfo, 256)
	add := func(name, parent string, bits int, high8 bool, role string) {
		table[name] = RegisterInfo{
			Name:    name,
			Parent:  parent,
			Bits:    bits,
			High8:   high8,
			ABIRole: role,
		}
	}

	gprs := []struct {
		r64, r32, r16, r8l, r8h string
		role                    string
	}{
		{"rax", "eax", "ax", "al", "ah", "Caller-saved · Return value / Syscall #"},
		{"rbx", "ebx", "bx", "bl", "bh", "Callee-saved"},
		{"rcx", "ecx", "cx", "cl", "ch", "Caller-saved · Arg 4 / Shift count"},
		{"rdx", "edx", "dx", "dl", "dh", "Caller-saved · Arg 3 / Return high"},
		{"rsi", "esi", "si", "sil", "", "Caller-saved · Arg 2 / String src"},
		{"rdi", "edi", "di", "dil", "", "Caller-saved · Arg 1 / String dst"},
		{"rbp", "ebp", "bp", "bpl", "", "Callee-saved · Frame pointer"},
		{"rsp", "esp", "sp", "spl", "", "Stack pointer"},
	}
	for _, g := range gprs {
		add(g.r64, g.r64, 64, false, g.role)
		add(g.r32, g.r64, 32, false, g.role)
		add(g.r16, g.r64, 16, false, g.role)
		add(g.r8l, g.r64, 8, false, g.role)
		if g.r8h != "" {
			add(g.r8h, g.r64, 8, true, g.role)
		}
	}

	extRoles := map[int]string{
		8:  "Caller-saved · Arg 5",
		9:  "Caller-saved · Arg 6",
		10: "Caller-saved · Syscall Arg 4",
		11: "Caller-saved · Clobbered by syscall",
		12: "Callee-saved",
		13: "Callee-saved",
		14: "Callee-saved",
		15: "Callee-saved",
	}
	for i := 8; i <= 31; i++ {
		r64 := fmt.Sprintf("r%d", i)
		role := extRoles[i]
		if role == "" {
			role = "APX extended GPR"
		}
		add(r64, r64, 64, false, role)
		add(r64+"d", r64, 32, false, role)
		add(r64+"w", r64, 16, false, role)
		add(r64+"b", r64, 8, false, role)
	}

	// Instruction pointer, flags, and common segment registers.
	add("rip", "rip", 64, false, "Instruction pointer")
	add("eip", "rip", 32, false, "Instruction pointer (32-bit)")
	add("rflags", "rflags", 64, false, "CPU status/control flags")
	add("eflags", "rflags", 32, false, "CPU status/control flags (32-bit)")
	add("fs", "fs", 64, false, "Segment register (TLS base on Linux)")
	add("gs", "gs", 64, false, "Segment register (kernel/per-CPU base)")

	// AVX-512 opmask registers k0–k7.
	for i := range 8 {
		k := fmt.Sprintf("k%d", i)
		add(k, k, 64, false, "AVX-512 opmask register")
	}

	// SIMD vector registers xmm0–31, ymm0–31, zmm0–31 share family zmm<N>.
	for i := range 32 {
		fam := fmt.Sprintf("zmm%d", i)
		role := "Caller-saved · SIMD vector"
		if i < 8 {
			role = fmt.Sprintf("Caller-saved · FP/SIMD Arg %d", i+1)
		}
		add(fmt.Sprintf("xmm%d", i), fam, 128, false, role)
		add(fmt.Sprintf("ymm%d", i), fam, 256, false, role)
		add(fam, fam, 512, false, role)
	}

	registerTable = table
	sortedRegisters = slices.Sorted(maps.Keys(table))
}

// LookupRegister returns metadata for an x86-64 register name (case-insensitive,
// optional leading '%' stripped).
func LookupRegister(name string) (RegisterInfo, bool) {
	lower := strings.TrimPrefix(strings.ToLower(name), "%")
	info, ok := registerTable[lower]
	return info, ok
}

// RegisterFamily returns the canonical architectural family name for name
// (for example "eax" -> "rax", "%dil" -> "rdi", "xmm0" -> "zmm0"), or "" if
// name is not a known register.
func RegisterFamily(name string) string {
	info, ok := LookupRegister(name)
	if !ok {
		return ""
	}
	return info.Parent
}

// ExtractSubRegister extracts the masked value, bit width, and canonical parent
// register name for name given the parent's 64-bit register value.
func ExtractSubRegister(name string, parentVal uint64) (val uint64, bits int, parent string, ok bool) {
	info, found := LookupRegister(name)
	if !found {
		return 0, 0, "", false
	}
	if info.High8 {
		return (parentVal >> 8) & 0xff, 8, info.Parent, true
	}
	switch info.Bits {
	case 8:
		return parentVal & 0xff, 8, info.Parent, true
	case 16:
		return parentVal & 0xffff, 16, info.Parent, true
	case 32:
		return parentVal & 0xffffffff, 32, info.Parent, true
	default:
		return parentVal, info.Bits, info.Parent, true
	}
}

// RegisterOccurrences finds the register token at runeOff (if any) and returns
// its canonical family name and every TokenRegister span in src belonging to
// that same family. tokens must be what TokenizeX86 returns for this very src,
// so that comments, strings and label substrings are excluded.
func RegisterOccurrences(src string, tokens []Token, runeOff int) (family string, spans []Token) {
	i, _ := slices.BinarySearchFunc(tokens, runeOff, func(t Token, off int) int { return cmp.Compare(t.End, off) })
	for ; i < len(tokens) && tokens[i].Start <= runeOff; i++ {
		if tokens[i].Kind == TokenRegister {
			name := tokenText{src: src}
			family = RegisterFamily(name.of(tokens[i]))
			break
		}
	}
	if family == "" {
		return "", nil
	}
	name := tokenText{src: src}
	for _, tok := range tokens {
		if tok.Kind == TokenRegister && RegisterFamily(name.of(tok)) == family {
			spans = append(spans, tok)
		}
	}
	return family, spans
}

// tokenText cuts tokens, whose offsets count runes, out of src without copying
// it. It reads forward only, so tokens must be asked for in order.
type tokenText struct {
	src           string
	byteAt, runes int
}

func (t *tokenText) of(tok Token) string {
	for ; t.runes < tok.Start; t.runes++ {
		_, size := utf8.DecodeRuneInString(t.src[t.byteAt:])
		t.byteAt += size
	}
	end := t.byteAt
	for range tok.End - tok.Start {
		_, size := utf8.DecodeRuneInString(t.src[end:])
		end += size
	}
	return t.src[t.byteAt:end]
}

// AllRegisters returns a sorted copy of all known x86-64 register names
// without leading '%'.
func AllRegisters() []string {
	return slices.Clone(sortedRegisters)
}
