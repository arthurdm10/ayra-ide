package debug

import (
	"fmt"
	"strings"
)

// ExplainFlagChanges generates concise plain-language explanations for each
// changed architectural status flag based on the instruction that just ran.
func ExplainFlagChanges(prevInsn string, flags []FlagEntry) []FlagReason {
	prevInsn = strings.TrimSpace(prevInsn)
	if prevInsn == "" || len(flags) == 0 {
		return nil
	}
	mnem := mnemonicOf(prevInsn)
	var out []FlagReason
	for _, f := range flags {
		if !f.Changed {
			continue
		}
		out = append(out, FlagReason{
			Flag:    f.Name,
			Changed: true,
			Set:     f.Set,
			Insn:    prevInsn,
			Reason:  describeFlagEffect(mnem, f.Name, f.Set),
		})
	}
	return out
}

// mnemonicOf returns the lowercase opcode of a disassembled instruction,
// skipping the prefixes GDB prints before it (lock, rep, ...). Operands are
// separated by spaces or tabs depending on the flavor.
func mnemonicOf(insn string) string {
	for f := range strings.FieldsSeq(insn) {
		switch m := strings.ToLower(f); m {
		case "lock", "rep", "repe", "repz", "repne", "repnz", "bnd", "notrack":
			continue
		default:
			return m
		}
	}
	return ""
}

func describeFlagEffect(mnem, flag string, set bool) string {
	bit := 0
	if set {
		bit = 1
	}
	switch mnem {
	case "cmp", "cmps", "cmpsb", "cmpsw", "cmpsd", "cmpsq", "cmpq", "cmpl":
		switch flag {
		case "ZF":
			if set {
				return "operands were equal (difference is zero)"
			}
			return "operands differed (difference is non-zero)"
		case "CF":
			if set {
				return "unsigned borrow occurred (destination < source)"
			}
			return "no unsigned borrow (destination >= source)"
		case "SF":
			if set {
				return "signed difference is negative"
			}
			return "signed difference is non-negative"
		case "OF":
			if set {
				return "signed subtraction overflowed"
			}
			return "no signed overflow"
		}
	case "test", "and", "or", "xor", "testq", "testl", "andq", "orq", "xorq":
		switch flag {
		case "CF", "OF":
			return fmt.Sprintf("always cleared to 0 by %s", mnem)
		case "ZF":
			if set {
				return "bitwise result is zero"
			}
			return "bitwise result is non-zero"
		case "SF":
			if set {
				return "most significant bit of result is 1"
			}
			return "most significant bit of result is 0"
		}
	case "add", "adc", "addq", "addl", "inc", "incq", "incl":
		switch flag {
		case "CF":
			if mnem == "inc" || mnem == "incq" || mnem == "incl" {
				return "CF preserved by inc"
			}
			if set {
				return "unsigned addition overflow (carry out)"
			}
			return "no unsigned carry out"
		case "ZF":
			if set {
				return "sum wrapped to zero"
			}
			return "sum is non-zero"
		case "OF":
			if set {
				return "signed addition overflow"
			}
			return "no signed overflow"
		}
	case "sub", "sbb", "subq", "subl", "dec", "decq", "decl", "neg":
		switch flag {
		case "CF":
			if set {
				return "borrow required / operand non-zero"
			}
			return "no borrow"
		case "ZF":
			if set {
				return "result is zero"
			}
			return "result is non-zero"
		case "OF":
			if set {
				return "signed subtraction overflow"
			}
			return "no signed overflow"
		}
	case "shl", "sal", "shr", "sar", "rol", "ror":
		if flag == "CF" {
			return fmt.Sprintf("last shifted-out bit moved into CF=%d", bit)
		}
	case "clc", "stc":
		return fmt.Sprintf("explicitly set CF=%d by %s", bit, mnem)
	case "cld", "std":
		return fmt.Sprintf("explicitly set DF=%d by %s", bit, mnem)
	}
	return fmt.Sprintf("%s became %d after %s", flag, bit, mnem)
}
