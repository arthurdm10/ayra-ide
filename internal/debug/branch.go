package debug

import (
	"fmt"
	"strings"
)

// ExplainBranch evaluates an x86-64 conditional jump instruction against the
// current RFLAGS and RCX values, returning a human-readable explanation of
// whether the branch will be taken.
func ExplainBranch(instText string, flags []FlagEntry, regs []RegisterEntry) (*BranchInfo, bool) {
	instText = strings.TrimSpace(instText)
	if instText == "" {
		return nil, false
	}
	mnem, target, _ := strings.Cut(instText, " ")
	mnem = strings.ToLower(strings.TrimSpace(mnem))
	target = strings.TrimSpace(target)

	flagBit := func(name string) int {
		for _, f := range flags {
			if f.Name == name {
				if f.Set {
					return 1
				}
				return 0
			}
		}
		return 0
	}
	regVal := func(name string) uint64 {
		for _, r := range regs {
			if r.Name == name {
				return r.Value
			}
		}
		return 0
	}

	zf := flagBit("ZF")
	cf := flagBit("CF")
	sf := flagBit("SF")
	of := flagBit("OF")
	pf := flagBit("PF")

	var cond, state string
	var taken bool

	switch mnem {
	case "je", "jz":
		cond = "ZF == 1"
		state = fmt.Sprintf("ZF=%d", zf)
		taken = zf == 1
	case "jne", "jnz":
		cond = "ZF == 0"
		state = fmt.Sprintf("ZF=%d", zf)
		taken = zf == 0
	case "jc", "jb", "jnae":
		cond = "CF == 1"
		state = fmt.Sprintf("CF=%d", cf)
		taken = cf == 1
	case "jnc", "jae", "jnb":
		cond = "CF == 0"
		state = fmt.Sprintf("CF=%d", cf)
		taken = cf == 0
	case "ja", "jnbe":
		cond = "CF == 0 && ZF == 0"
		state = fmt.Sprintf("CF=%d, ZF=%d", cf, zf)
		taken = cf == 0 && zf == 0
	case "jbe", "jna":
		cond = "CF == 1 || ZF == 1"
		state = fmt.Sprintf("CF=%d, ZF=%d", cf, zf)
		taken = cf == 1 || zf == 1
	case "jg", "jnle":
		cond = "ZF == 0 && SF == OF"
		state = fmt.Sprintf("ZF=%d, SF=%d, OF=%d", zf, sf, of)
		taken = zf == 0 && sf == of
	case "jge", "jnl":
		cond = "SF == OF"
		state = fmt.Sprintf("SF=%d, OF=%d", sf, of)
		taken = sf == of
	case "jl", "jnge":
		cond = "SF != OF"
		state = fmt.Sprintf("SF=%d, OF=%d", sf, of)
		taken = sf != of
	case "jle", "jng":
		cond = "ZF == 1 || SF != OF"
		state = fmt.Sprintf("ZF=%d, SF=%d, OF=%d", zf, sf, of)
		taken = zf == 1 || sf != of
	case "jo":
		cond = "OF == 1"
		state = fmt.Sprintf("OF=%d", of)
		taken = of == 1
	case "jno":
		cond = "OF == 0"
		state = fmt.Sprintf("OF=%d", of)
		taken = of == 0
	case "js":
		cond = "SF == 1"
		state = fmt.Sprintf("SF=%d", sf)
		taken = sf == 1
	case "jns":
		cond = "SF == 0"
		state = fmt.Sprintf("SF=%d", sf)
		taken = sf == 0
	case "jp", "jpe":
		cond = "PF == 1"
		state = fmt.Sprintf("PF=%d", pf)
		taken = pf == 1
	case "jnp", "jpo":
		cond = "PF == 0"
		state = fmt.Sprintf("PF=%d", pf)
		taken = pf == 0
	case "jcxz":
		cx := uint16(regVal("RCX"))
		cond = "CX == 0"
		state = fmt.Sprintf("CX=0x%x", cx)
		taken = cx == 0
	case "jecxz":
		ecx := uint32(regVal("RCX"))
		cond = "ECX == 0"
		state = fmt.Sprintf("ECX=0x%x", ecx)
		taken = ecx == 0
	case "jrcxz":
		rcx := regVal("RCX")
		cond = "RCX == 0"
		state = fmt.Sprintf("RCX=0x%x", rcx)
		taken = rcx == 0
	default:
		return nil, false
	}

	return &BranchInfo{
		Mnemonic:  mnem,
		Target:    target,
		Condition: cond,
		FlagState: state,
		Taken:     taken,
	}, true
}
