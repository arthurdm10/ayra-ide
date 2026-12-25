package debug

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckABIReturn(t *testing.T) {
	t.Parallel()

	f := shadowFrame{
		returnAddr: 0x401020, entryRSP: 0x7fff0ff8,
		callAddr: 0x40101b, callText: "call   0x401025 <helper>",
		saved: [6]uint64{1, 2, 3, 4, 5, 6},
	}

	t.Run("unchanged", func(t *testing.T) {
		require.Nil(t, checkABIReturn(f, [6]uint64{1, 2, 3, 4, 5, 6}))
	})
	t.Run("clobbers in calleeSaved order", func(t *testing.T) {
		got := checkABIReturn(f, [6]uint64{0x99, 2, 3, 4, 5, 7})
		require.Len(t, got, 2, "got %d violations, want 2: %+v", len(got), got)
		want := []struct {
			reg           string
			before, after uint64
		}{{"rbx", 1, 0x99}, {"r15", 6, 7}}
		for i, w := range want {
			v := got[i]
			msg := fmt.Sprintf("callee-saved %s changed across %q at 0x%x: 0x%x -> 0x%x", w.reg, f.callText, f.callAddr, w.before, w.after)
			assert.Equal(t, ABIClobber, v.Kind, "violation %d", i)
			assert.Equal(t, w.reg, v.Register, "violation %d", i)
			assert.Equal(t, w.before, v.Before, "violation %d", i)
			assert.Equal(t, w.after, v.After, "violation %d", i)
			assert.Equal(t, f.callAddr, v.CallAddr, "violation %d", i)
			assert.Equal(t, f.callText, v.CallText, "violation %d", i)
			assert.Equal(t, msg, v.Message, "violation %d", i)
		}
	})
	t.Run("misaligned call", func(t *testing.T) {
		m := f
		m.misaligned = true
		got := checkABIReturn(m, f.saved)
		require.Len(t, got, 1, "got %+v, want one violation", got)
		rsp := f.entryRSP + 8
		msg := fmt.Sprintf("stack not 16-byte aligned at %q (0x%x): rsp=0x%x, rsp %% 16 = %d", f.callText, f.callAddr, rsp, rsp%16)
		require.Equal(t, ABIMisalignedCall, got[0].Kind)
		require.Equal(t, rsp, got[0].RSP)
		require.Equal(t, msg, got[0].Message)
	})
}
