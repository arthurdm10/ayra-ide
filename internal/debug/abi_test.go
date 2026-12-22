package debug

import (
	"fmt"
	"testing"
)

func TestCheckABIReturn(t *testing.T) {
	t.Parallel()

	f := shadowFrame{
		returnAddr: 0x401020, entryRSP: 0x7fff0ff8,
		callAddr: 0x40101b, callText: "call   0x401025 <helper>",
		saved: [6]uint64{1, 2, 3, 4, 5, 6},
	}

	t.Run("unchanged", func(t *testing.T) {
		if got := checkABIReturn(f, [6]uint64{1, 2, 3, 4, 5, 6}); got != nil {
			t.Fatalf("got %+v, want nil", got)
		}
	})
	t.Run("clobbers in calleeSaved order", func(t *testing.T) {
		got := checkABIReturn(f, [6]uint64{0x99, 2, 3, 4, 5, 7})
		if len(got) != 2 {
			t.Fatalf("got %d violations, want 2: %+v", len(got), got)
		}
		want := []struct {
			reg           string
			before, after uint64
		}{{"rbx", 1, 0x99}, {"r15", 6, 7}}
		for i, w := range want {
			v := got[i]
			msg := fmt.Sprintf("callee-saved %s changed across %q at 0x%x: 0x%x -> 0x%x", w.reg, f.callText, f.callAddr, w.before, w.after)
			if v.Kind != ABIClobber || v.Register != w.reg || v.Before != w.before || v.After != w.after || v.CallAddr != f.callAddr || v.CallText != f.callText || v.Message != msg {
				t.Errorf("violation %d = %+v, want register %s message %q", i, v, w.reg, msg)
			}
		}
	})
	t.Run("misaligned call", func(t *testing.T) {
		m := f
		m.misaligned = true
		got := checkABIReturn(m, f.saved)
		if len(got) != 1 {
			t.Fatalf("got %+v, want one violation", got)
		}
		rsp := f.entryRSP + 8
		msg := fmt.Sprintf("stack not 16-byte aligned at %q (0x%x): rsp=0x%x, rsp %% 16 = %d", f.callText, f.callAddr, rsp, rsp%16)
		if got[0].Kind != ABIMisalignedCall || got[0].RSP != rsp || got[0].Message != msg {
			t.Fatalf("got %+v, want RSP 0x%x message %q", got[0], rsp, msg)
		}
	})
}
