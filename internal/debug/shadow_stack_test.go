package debug

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsCallInstruction(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		code []byte
		want bool
	}{
		{"call rel32", []byte{0xe8, 0x05, 0x00, 0x00, 0x00}, true},
		{"call rax", []byte{0xff, 0xd0}, true},
		{"call [rip+0]", []byte{0xff, 0x15, 0x00, 0x00, 0x00, 0x00}, true},
		{"call r8", []byte{0x41, 0xff, 0xd0}, true},
		{"jmp rax", []byte{0xff, 0xe0}, false},
		{"mov rbp, rsp", []byte{0x48, 0x89, 0xe5}, false},
		{"ret", []byte{0xc3}, false},
		{"empty", nil, false},
		{"truncated ff", []byte{0xff}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, isCallInstruction(tc.code), "isCallInstruction(%x)", tc.code)
		})
	}
}

func TestParseStackFrames(t *testing.T) {
	t.Parallel()

	t.Run("start", func(t *testing.T) {
		line := `^done,stack=[frame={level="0",addr="0x0000000000401000",func="_start",file="t.s",fullname="/tmp/t.s",line="4"}]`
		frames := parseStackFrames(line)
		require.Len(t, frames, 1, "unexpected frames")
		require.Equal(t, 0, frames[0].Level, "unexpected frames")
		require.Equal(t, uint64(0x401000), frames[0].Addr, "unexpected frames")
		require.Equal(t, "_start", frames[0].Func, "unexpected frames")
	})
	t.Run("framed", func(t *testing.T) {
		line := `^done,stack=[frame={level="0",addr="0x0000000000401030",func="inner"},frame={level="1",addr="0x0000000000401020",func="outer"}]`
		frames := parseStackFrames(line)
		require.Len(t, frames, 2, "unexpected frames")
		require.Equal(t, uint64(0x401020), frames[1].Addr, "unexpected frames")
		require.Equal(t, "outer", frames[1].Func, "unexpected frames")
	})
	t.Run("midpush", func(t *testing.T) {
		line := `^done,stack=[frame={level="0",addr="0x0000000000401040",func="midpush"},frame={level="1",addr="0x0000000000000001",func="??"}]`
		frames := parseStackFrames(line)
		require.Len(t, frames, 2, "unexpected frames")
		require.Equal(t, uint64(1), frames[1].Addr, "unexpected frames")
		require.Equal(t, "??", frames[1].Func, "unexpected frames")
	})
}

func TestShadowStackPushPopAndInvalidate(t *testing.T) {
	t.Parallel()

	var ss shadowStack
	ss.valid = true

	mem := map[uint64]uint64{
		0x7fff0ff8: 0x401017,
		0x7fff0fe8: 0x401035,
	}
	readQword := func(addr uint64) (uint64, bool) {
		v, ok := mem[addr]
		return v, ok
	}

	// Arm call at 0x401012 (len 5 -> retAddr 0x401017).
	disasm := []DisasmLine{{Address: 0x401012, Bytes: []byte{0xe8, 0x10, 0x00, 0x00, 0x00}}}
	ss.armBeforeStep(disasm, 0x401012, 0x7fff1000, [6]uint64{}, false)
	ss.onStop(0x401027, 0x7fff0ff8, [6]uint64{}, readQword, false)
	require.Len(t, ss.frames, 1, "after call 1")
	require.Equal(t, uint64(0x401017), ss.frames[0].returnAddr, "after call 1")
	require.Equal(t, uint64(0x7fff0ff8), ss.frames[0].entryRSP, "after call 1")

	// Nested call from 0x401030 (len 5 -> retAddr 0x401035).
	disasm2 := []DisasmLine{{Address: 0x401030, Bytes: []byte{0xe8, 0x20, 0x00, 0x00, 0x00}}}
	ss.armBeforeStep(disasm2, 0x401030, 0x7fff0ff0, [6]uint64{}, false)
	ss.onStop(0x401055, 0x7fff0fe8, [6]uint64{}, readQword, false)
	require.Len(t, ss.frames, 2, "after call 2: depth")

	// ret pops top frame (RSP moves above 0x7fff0fe8).
	ss.onStop(0x401035, 0x7fff0ff0, [6]uint64{}, readQword, false)
	require.Len(t, ss.frames, 1, "after ret")
	require.Equal(t, uint64(0x401017), ss.frames[0].returnAddr, "after ret")

	// Invalidate clears stack and sets valid=false.
	ss.invalidate("Continue")
	require.False(t, ss.valid, "after invalidate: valid=%v depth=%d", ss.valid, len(ss.frames))
	require.Empty(t, ss.frames, "after invalidate: valid=%v depth=%d", ss.valid, len(ss.frames))

	// Returning to outermost _start resets valid=true.
	ss.onStop(0x401000, 0x7fff1000, [6]uint64{}, readQword, true)
	require.True(t, ss.valid, "after returning to _start: valid=%v depth=%d", ss.valid, len(ss.frames))
	require.Empty(t, ss.frames, "after returning to _start: valid=%v depth=%d", ss.valid, len(ss.frames))
}

func TestDecideStepOut(t *testing.T) {
	t.Parallel()

	goodMem := func(addr uint64) (uint64, bool) {
		if addr == 0x7fff0ff8 {
			return 0x401017, true
		}
		return 0, false
	}
	clobberedMem := func(addr uint64) (uint64, bool) {
		if addr == 0x7fff0ff8 {
			return 0xdeadbeef, true
		}
		return 0, false
	}

	t.Run("at _start", func(t *testing.T) {
		ss := &shadowStack{valid: true, frames: []shadowFrame{{returnAddr: 0x401017, entryRSP: 0x7fff0ff8}}}
		frames := []stackFrame{{Level: 0, Addr: 0x401000, Func: "_start"}}
		st := decideStepOut(frames, ss, goodMem)
		require.Equal(t, StepOutDisabled, st.Method)
		require.Contains(t, st.Reason, "_start")
	})
	t.Run("valid unwind", func(t *testing.T) {
		ss := &shadowStack{valid: true}
		frames := []stackFrame{
			{Level: 0, Addr: 0x401030, Func: "inner"},
			{Level: 1, Addr: 0x401020, Func: "outer"},
		}
		st := decideStepOut(frames, ss, goodMem)
		require.Equal(t, StepOutFinish, st.Method, "got %+v, want StepOutFinish", st)
	})
	t.Run("broken unwind with valid shadow stack", func(t *testing.T) {
		ss := &shadowStack{valid: true, frames: []shadowFrame{{returnAddr: 0x401017, entryRSP: 0x7fff0ff8}}}
		frames := []stackFrame{
			{Level: 0, Addr: 0x401040, Func: "midpush"},
			{Level: 1, Addr: 1, Func: "??"},
		}
		st := decideStepOut(frames, ss, goodMem)
		require.Equal(t, StepOutShadow, st.Method)
		require.Equal(t, uint64(0x401017), st.ReturnAddr)
	})
	t.Run("unwind disagrees with the shadow stack", func(t *testing.T) {
		stepped := shadowFrame{returnAddr: 0x401017, entryRSP: 0x7fff0ff8}
		skipped := stepped
		skipped.over = true
		for _, tc := range []struct {
			name   string
			top    shadowFrame
			caller string
			mem    func(uint64) (uint64, bool)
			want   StepOutMethod
		}{
			{"a wrong guess", stepped, "other", goodMem, StepOutShadow},
			{"calls were not seen", skipped, "outer", goodMem, StepOutFinish},
			{"in a signal handler", stepped, "<signal handler called>", goodMem, StepOutFinish},
			{"return address modified", stepped, "other", clobberedMem, StepOutFinish},
		} {
			ss := &shadowStack{valid: true, frames: []shadowFrame{tc.top}}
			st := decideStepOut([]stackFrame{{Addr: 0x401040, Func: "f"}, {Level: 1, Addr: 0x401020, Func: tc.caller}}, ss, tc.mem)
			assert.Equal(t, tc.want, st.Method, tc.name)
		}
	})
	t.Run("broken unwind invalidated by Continue", func(t *testing.T) {
		ss := &shadowStack{valid: false, invalidationReason: "shadow stack cleared by Continue"}
		frames := []stackFrame{
			{Level: 0, Addr: 0x401040, Func: "midpush"},
			{Level: 1, Addr: 1, Func: "??"},
		}
		st := decideStepOut(frames, ss, goodMem)
		require.Equal(t, StepOutDisabled, st.Method)
		require.Contains(t, st.Reason, "Continue")
	})
	t.Run("broken unwind with overwritten return address", func(t *testing.T) {
		ss := &shadowStack{valid: true, frames: []shadowFrame{{returnAddr: 0x401017, entryRSP: 0x7fff0ff8}}}
		frames := []stackFrame{
			{Level: 0, Addr: 0x401040, Func: "midpush"},
			{Level: 1, Addr: 1, Func: "??"},
		}
		st := decideStepOut(frames, ss, clobberedMem)
		require.Equal(t, StepOutDisabled, st.Method)
		require.Contains(t, st.Reason, "modified")
	})
}

func TestMIConnUnmatchedErrorDoesNotWedge(t *testing.T) {
	t.Parallel()

	input := "13^error,msg=\"Command aborted.\"\n"
	c := newMIConn(bytes.NewBufferString(input), &bytes.Buffer{})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = ctx
	}()

	rec, ok := c.next()
	require.True(t, ok, "expected unmatched ^error to be forwarded to async queue")
	require.Equal(t, byte('^'), rec.Kind, "unexpected record")
	require.Equal(t, "error", rec.Class, "unexpected record")
	require.Equal(t, "Command aborted.", extractField(rec.Line, "msg"), "unexpected record")
}

// abiFixture is a call at 0x401000 (5 bytes, returns to 0x401005) made with
// the caller's rsp at callRSP.
type abiFixture struct {
	disasm []DisasmLine
	mem    map[uint64]uint64
}

const (
	abiCallAddr  = 0x401000
	abiReturn    = 0x401005
	abiCallRSP   = 0x7fff1000
	abiEntryRSP  = abiCallRSP - 8
	abiCalleeRIP = 0x401100
)

func newABIFixture() abiFixture {
	return abiFixture{
		disasm: []DisasmLine{{Address: abiCallAddr, Text: "call   0x401100 <f>", Bytes: []byte{0xe8, 0xfb, 0x00, 0x00, 0x00}}},
		mem:    map[uint64]uint64{abiEntryRSP: abiReturn},
	}
}

func (f abiFixture) read(addr uint64) (uint64, bool) {
	v, ok := f.mem[addr]
	return v, ok
}

func TestShadowStackStepIntoReturnReportsClobber(t *testing.T) {
	t.Parallel()
	fx := newABIFixture()
	ss := shadowStack{valid: true}
	saved := [6]uint64{1, 2, 3, 4, 5, 6}
	ss.armBeforeStep(fx.disasm, abiCallAddr, abiCallRSP, saved, false)

	rep := ss.onStop(abiCalleeRIP, abiEntryRSP, saved, fx.read, false)
	require.True(t, rep.Checked, "callee entry: %+v frames=%d", rep, len(ss.frames))
	require.Empty(t, rep.Violations, "callee entry: %+v frames=%d", rep, len(ss.frames))
	require.Len(t, ss.frames, 1, "callee entry: %+v frames=%d", rep, len(ss.frames))
	rep = ss.onStop(abiCalleeRIP+4, abiEntryRSP, [6]uint64{0x99, 2, 3, 4, 5, 6}, fx.read, false)
	require.True(t, rep.Checked, "mid callee: %+v", rep)
	require.Empty(t, rep.Violations, "mid callee: %+v", rep)
	rep = ss.onStop(abiReturn, abiEntryRSP+8, [6]uint64{0x99, 2, 3, 4, 5, 6}, fx.read, false)
	require.True(t, rep.Checked, "return: %+v", rep)
	require.Len(t, rep.Violations, 1, "return: %+v", rep)
	require.Equal(t, "rbx", rep.Violations[0].Register, "return: %+v", rep)
	require.Equal(t, uint64(1), rep.Violations[0].Before, "return: %+v", rep)
	require.Equal(t, uint64(0x99), rep.Violations[0].After, "return: %+v", rep)
	require.Empty(t, ss.frames, "frames left")
}

func TestShadowStackStepOverReturnReportsClobber(t *testing.T) {
	t.Parallel()
	fx := newABIFixture()
	ss := shadowStack{valid: true}
	saved := [6]uint64{1, 2, 3, 4, 5, 6}
	ss.armBeforeStep(fx.disasm, abiCallAddr, abiCallRSP, saved, true)

	rep := ss.onStop(abiReturn, abiCallRSP, [6]uint64{1, 2, 3, 4, 5, 0x77}, fx.read, false)
	require.Len(t, rep.Violations, 1)
	require.Equal(t, "r15", rep.Violations[0].Register)
	require.Empty(t, ss.frames, "frames left")
}

func TestShadowStackStepOverStoppedInsideCalleePushesFrame(t *testing.T) {
	t.Parallel()
	fx := newABIFixture()
	ss := shadowStack{valid: true}
	saved := [6]uint64{1, 2, 3, 4, 5, 6}
	ss.armBeforeStep(fx.disasm, abiCallAddr, abiCallRSP, saved, true)

	// A breakpoint inside the callee, after a push.
	rep := ss.onStop(abiCalleeRIP+2, abiEntryRSP-8, [6]uint64{9, 2, 3, 4, 5, 6}, fx.read, false)
	require.Empty(t, rep.Violations)
	require.Len(t, ss.frames, 1)
	rep = ss.onStop(abiReturn, abiCallRSP, [6]uint64{9, 2, 3, 4, 5, 6}, fx.read, false)
	require.Len(t, rep.Violations, 1, "later return")
	require.Equal(t, "rbx", rep.Violations[0].Register, "later return")
}

func TestShadowStackReturnElsewhereIsNotChecked(t *testing.T) {
	t.Parallel()
	fx := newABIFixture()
	ss := shadowStack{valid: true}
	saved := [6]uint64{1, 2, 3, 4, 5, 6}
	ss.armBeforeStep(fx.disasm, abiCallAddr, abiCallRSP, saved, false)
	ss.onStop(abiCalleeRIP, abiEntryRSP, saved, fx.read, false)

	rep := ss.onStop(0x402000, abiCallRSP, [6]uint64{0xff, 0, 0, 0, 0, 0}, fx.read, false)
	require.Empty(t, rep.Violations)
	require.Empty(t, ss.frames)
}

func TestShadowStackInvalidReportsNotChecked(t *testing.T) {
	t.Parallel()
	ss := shadowStack{valid: true}
	ss.invalidate("shadow stack cleared by Continue")
	rep := ss.onStop(0x401000, 0x7fff0000, [6]uint64{}, newABIFixture().read, false)
	require.False(t, rep.Checked, "got %+v", rep)
	require.Equal(t, "shadow stack cleared by Continue", rep.Reason, "got %+v", rep)
}

func TestShadowStackOutermostResetStillReportsReturn(t *testing.T) {
	t.Parallel()
	fx := newABIFixture()
	ss := shadowStack{valid: true}
	saved := [6]uint64{1, 2, 3, 4, 5, 6}
	ss.armBeforeStep(fx.disasm, abiCallAddr, abiCallRSP, saved, false)
	ss.onStop(abiCalleeRIP, abiEntryRSP, saved, fx.read, false)

	rep := ss.onStop(abiReturn, abiCallRSP, [6]uint64{0x99, 2, 3, 4, 5, 6}, fx.read, true)
	require.True(t, rep.Checked, "got %+v", rep)
	require.Len(t, rep.Violations, 1, "got %+v", rep)
	require.Equal(t, "rbx", rep.Violations[0].Register, "got %+v", rep)
	require.True(t, ss.valid, "not reset: valid=%v frames=%d", ss.valid, len(ss.frames))
	require.Empty(t, ss.frames, "not reset: valid=%v frames=%d", ss.valid, len(ss.frames))
}

func TestShadowStackMisalignedFrameReportedOnCrash(t *testing.T) {
	t.Parallel()
	fx := newABIFixture()
	ss := shadowStack{valid: true}
	const misRSP = abiCallRSP - 8 // rsp % 16 == 8 before the call
	fx.mem = map[uint64]uint64{misRSP - 8: abiReturn}
	ss.armBeforeStep(fx.disasm, abiCallAddr, misRSP, [6]uint64{}, true)

	ss.onStop(abiCalleeRIP+8, misRSP-24, [6]uint64{}, fx.read, false)
	got := ss.misalignedFrames()
	require.Len(t, got, 1)
	require.Equal(t, ABIMisalignedCall, got[0].Kind)
	require.Equal(t, uint64(misRSP), got[0].RSP)
	require.Equal(t, uint64(abiCallAddr), got[0].CallAddr)
}
