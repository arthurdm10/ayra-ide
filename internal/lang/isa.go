package lang

import (
	"slices"
	"strings"
)

//go:generate go run ./gen -data ./gen/data -out isa_table_gen.go

// ISAEntry describes one canonical x86-64 instruction mnemonic generated from
// pinned x86.csv and Intel XED tables.
type ISAEntry struct {
	Mnemonic   string   // canonical lowercase Intel mnemonic (e.g. "mov", "vaddps", "vmcall", "push2")
	IntelForms []string // deduplicated 64-bit Intel operand forms (capped at 12 representative forms)
	ATTForms   []string // deduplicated GNU/AT&T forms (capped at 12 representative forms)
	CPUID      []string // sorted required CPUID/ISA tags (e.g. "AVX2", "AES", "SHA", "AVX512F", "VMX", "APX_F")
	Category   string   // broad family ("BASE", "SSE", "AVX", "AVX2", "AES", "SHA", "AVX512", "VMX", "APX", "SYSTEM", "IO")
	CPL        uint8    // minimum privilege ring (0 for privileged instructions, 3 for user-mode)
	XEDFlags   string   // raw XED FLAGS spec when available (e.g. "MUST [ of-mod sf-mod ... ]")
	Unusual    bool     // true for SYSCALL/CPUID/RDTSC/UD2, privileged, I/O, and VMX instructions
}

// LookupISA returns the generated ISAEntry for a canonical or AT&T-aliased
// x86-64 mnemonic (case-insensitive).
func LookupISA(mnemonic string) (ISAEntry, bool) {
	canon, ok := CanonicalMnemonic(mnemonic)
	if !ok {
		return ISAEntry{}, false
	}
	entry, ok := isaTable[canon]
	return entry, ok
}

// CanonicalMnemonic resolves an Intel or valid AT&T-suffixed mnemonic to its
// canonical lowercase Intel mnemonic. Invalid AT&T suffixes (such as "nopq",
// "retl", or "syscallq") return "", false.
func CanonicalMnemonic(mnemonic string) (string, bool) {
	lower := strings.ToLower(mnemonic)
	if lower == "" {
		return "", false
	}
	if _, ok := isaTable[lower]; ok {
		return lower, true
	}
	if canon, ok := attAliasToCanonical[lower]; ok {
		return canon, true
	}
	if len(lower) >= 2 {
		if mask, ok := attSuffixableMnemonics[lower[:len(lower)-1]]; ok {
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
			}
			if bit != 0 && mask&bit != 0 {
				return lower[:len(lower)-1], true
			}
		}
	}
	return "", false
}

// AllMnemonics returns a sorted copy of all canonical x86-64 mnemonics in the
// generated ISA table.
func AllMnemonics() []string {
	return slices.Clone(sortedMnemonics)
}

// IsUnusualMnemonic reports whether mnemonic is a system transition, trap,
// CPU feature/entropy query, privileged control, port I/O, or VMX instruction.
func IsUnusualMnemonic(mnemonic string) bool {
	entry, ok := LookupISA(mnemonic)
	return ok && entry.Unusual
}
