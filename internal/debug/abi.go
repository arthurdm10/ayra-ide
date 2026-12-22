package debug

import "fmt"

// calleeSaved lists the registers a System V AMD64 callee must preserve, in
// the order violations are reported.
var calleeSaved = [6]string{"rbx", "rbp", "r12", "r13", "r14", "r15"}

// calleeSavedValues extracts the callee-saved registers from a raw register map.
func calleeSavedValues(regs map[string]uint64) [6]uint64 {
	var out [6]uint64
	for i, name := range calleeSaved {
		out[i] = regs[name]
	}
	return out
}

// checkABIReturn compares the registers observed after f returned with the
// values saved at the call, and adds the misaligned-call finding recorded
// when the call was armed.
func checkABIReturn(f shadowFrame, now [6]uint64) []ABIViolation {
	var out []ABIViolation
	for i, name := range calleeSaved {
		if f.saved[i] == now[i] {
			continue
		}
		out = append(out, ABIViolation{
			Kind:     ABIClobber,
			CallAddr: f.callAddr,
			CallText: f.callText,
			Register: name,
			Before:   f.saved[i],
			After:    now[i],
			Message:  fmt.Sprintf("callee-saved %s changed across %q at 0x%x: 0x%x -> 0x%x", name, f.callText, f.callAddr, f.saved[i], now[i]),
		})
	}
	if f.misaligned {
		out = append(out, misalignedViolation(f))
	}
	return out
}

// misalignedViolation reports f's call as made with rsp not 16-byte aligned.
func misalignedViolation(f shadowFrame) ABIViolation {
	rsp := f.entryRSP + 8
	return ABIViolation{
		Kind:     ABIMisalignedCall,
		CallAddr: f.callAddr,
		CallText: f.callText,
		RSP:      rsp,
		Message:  fmt.Sprintf("stack not 16-byte aligned at %q (0x%x): rsp=0x%x, rsp %% 16 = %d", f.callText, f.callAddr, rsp, rsp%16),
	}
}
