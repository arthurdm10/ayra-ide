package debug

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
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
			if got := isCallInstruction(tc.code); got != tc.want {
				t.Errorf("isCallInstruction(%x) = %v, want %v", tc.code, got, tc.want)
			}
		})
	}
}

func TestParseStackFrames(t *testing.T) {
	t.Parallel()

	t.Run("start", func(t *testing.T) {
		line := `^done,stack=[frame={level="0",addr="0x0000000000401000",func="_start",file="t.s",fullname="/tmp/t.s",line="4"}]`
		frames := parseStackFrames(line)
		if len(frames) != 1 || frames[0].Level != 0 || frames[0].Addr != 0x401000 || frames[0].Func != "_start" {
			t.Fatalf("unexpected frames: %+v", frames)
		}
	})
	t.Run("framed", func(t *testing.T) {
		line := `^done,stack=[frame={level="0",addr="0x0000000000401030",func="inner"},frame={level="1",addr="0x0000000000401020",func="outer"}]`
		frames := parseStackFrames(line)
		if len(frames) != 2 || frames[1].Addr != 0x401020 || frames[1].Func != "outer" {
			t.Fatalf("unexpected frames: %+v", frames)
		}
	})
	t.Run("midpush", func(t *testing.T) {
		line := `^done,stack=[frame={level="0",addr="0x0000000000401040",func="midpush"},frame={level="1",addr="0x0000000000000001",func="??"}]`
		frames := parseStackFrames(line)
		if len(frames) != 2 || frames[1].Addr != 1 || frames[1].Func != "??" {
			t.Fatalf("unexpected frames: %+v", frames)
		}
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
	if len(ss.frames) != 1 || ss.frames[0].returnAddr != 0x401017 || ss.frames[0].entryRSP != 0x7fff0ff8 {
		t.Fatalf("after call 1: %+v", ss.frames)
	}

	// Nested call from 0x401030 (len 5 -> retAddr 0x401035).
	disasm2 := []DisasmLine{{Address: 0x401030, Bytes: []byte{0xe8, 0x20, 0x00, 0x00, 0x00}}}
	ss.armBeforeStep(disasm2, 0x401030, 0x7fff0ff0, [6]uint64{}, false)
	ss.onStop(0x401055, 0x7fff0fe8, [6]uint64{}, readQword, false)
	if len(ss.frames) != 2 {
		t.Fatalf("after call 2: depth = %d, want 2", len(ss.frames))
	}

	// ret pops top frame (RSP moves above 0x7fff0fe8).
	ss.onStop(0x401035, 0x7fff0ff0, [6]uint64{}, readQword, false)
	if len(ss.frames) != 1 || ss.frames[0].returnAddr != 0x401017 {
		t.Fatalf("after ret: %+v", ss.frames)
	}

	// Invalidate clears stack and sets valid=false.
	ss.invalidate("Continue")
	if ss.valid || len(ss.frames) != 0 {
		t.Fatalf("after invalidate: valid=%v depth=%d", ss.valid, len(ss.frames))
	}

	// Returning to outermost _start resets valid=true.
	ss.onStop(0x401000, 0x7fff1000, [6]uint64{}, readQword, true)
	if !ss.valid || len(ss.frames) != 0 {
		t.Fatalf("after returning to _start: valid=%v depth=%d", ss.valid, len(ss.frames))
	}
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
		if st.Method != StepOutDisabled || !strings.Contains(st.Reason, "_start") {
			t.Fatalf("got %+v, want Disabled mentioning _start", st)
		}
	})
	t.Run("valid unwind", func(t *testing.T) {
		ss := &shadowStack{valid: true}
		frames := []stackFrame{
			{Level: 0, Addr: 0x401030, Func: "inner"},
			{Level: 1, Addr: 0x401020, Func: "outer"},
		}
		st := decideStepOut(frames, ss, goodMem)
		if st.Method != StepOutFinish {
			t.Fatalf("got %+v, want StepOutFinish", st)
		}
	})
	t.Run("broken unwind with valid shadow stack", func(t *testing.T) {
		ss := &shadowStack{valid: true, frames: []shadowFrame{{returnAddr: 0x401017, entryRSP: 0x7fff0ff8}}}
		frames := []stackFrame{
			{Level: 0, Addr: 0x401040, Func: "midpush"},
			{Level: 1, Addr: 1, Func: "??"},
		}
		st := decideStepOut(frames, ss, goodMem)
		if st.Method != StepOutShadow || st.ReturnAddr != 0x401017 {
			t.Fatalf("got %+v, want StepOutShadow 0x401017", st)
		}
	})
	t.Run("broken unwind invalidated by Continue", func(t *testing.T) {
		ss := &shadowStack{valid: false, invalidationReason: "shadow stack cleared by Continue"}
		frames := []stackFrame{
			{Level: 0, Addr: 0x401040, Func: "midpush"},
			{Level: 1, Addr: 1, Func: "??"},
		}
		st := decideStepOut(frames, ss, goodMem)
		if st.Method != StepOutDisabled || !strings.Contains(st.Reason, "Continue") {
			t.Fatalf("got %+v, want Disabled mentioning Continue", st)
		}
	})
	t.Run("broken unwind with overwritten return address", func(t *testing.T) {
		ss := &shadowStack{valid: true, frames: []shadowFrame{{returnAddr: 0x401017, entryRSP: 0x7fff0ff8}}}
		frames := []stackFrame{
			{Level: 0, Addr: 0x401040, Func: "midpush"},
			{Level: 1, Addr: 1, Func: "??"},
		}
		st := decideStepOut(frames, ss, clobberedMem)
		if st.Method != StepOutDisabled || !strings.Contains(st.Reason, "modified") {
			t.Fatalf("got %+v, want Disabled mentioning modified", st)
		}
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
	if !ok {
		t.Fatal("expected unmatched ^error to be forwarded to async queue")
	}
	if rec.Kind != '^' || rec.Class != "error" || extractField(rec.Line, "msg") != "Command aborted." {
		t.Fatalf("unexpected record: %+v", rec)
	}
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
	if !rep.Checked || len(rep.Violations) != 0 || len(ss.frames) != 1 {
		t.Fatalf("callee entry: %+v frames=%d", rep, len(ss.frames))
	}
	rep = ss.onStop(abiCalleeRIP+4, abiEntryRSP, [6]uint64{0x99, 2, 3, 4, 5, 6}, fx.read, false)
	if !rep.Checked || len(rep.Violations) != 0 {
		t.Fatalf("mid callee: %+v", rep)
	}
	rep = ss.onStop(abiReturn, abiEntryRSP+8, [6]uint64{0x99, 2, 3, 4, 5, 6}, fx.read, false)
	if !rep.Checked || len(rep.Violations) != 1 || rep.Violations[0].Register != "rbx" || rep.Violations[0].Before != 1 || rep.Violations[0].After != 0x99 {
		t.Fatalf("return: %+v", rep)
	}
	if len(ss.frames) != 0 {
		t.Fatalf("frames left: %+v", ss.frames)
	}
}

func TestShadowStackStepOverReturnReportsClobber(t *testing.T) {
	t.Parallel()
	fx := newABIFixture()
	ss := shadowStack{valid: true}
	saved := [6]uint64{1, 2, 3, 4, 5, 6}
	ss.armBeforeStep(fx.disasm, abiCallAddr, abiCallRSP, saved, true)

	rep := ss.onStop(abiReturn, abiCallRSP, [6]uint64{1, 2, 3, 4, 5, 0x77}, fx.read, false)
	if len(rep.Violations) != 1 || rep.Violations[0].Register != "r15" {
		t.Fatalf("got %+v, want one r15 clobber", rep)
	}
	if len(ss.frames) != 0 {
		t.Fatalf("frames left: %+v", ss.frames)
	}
}

func TestShadowStackStepOverStoppedInsideCalleePushesFrame(t *testing.T) {
	t.Parallel()
	fx := newABIFixture()
	ss := shadowStack{valid: true}
	saved := [6]uint64{1, 2, 3, 4, 5, 6}
	ss.armBeforeStep(fx.disasm, abiCallAddr, abiCallRSP, saved, true)

	// A breakpoint inside the callee, after a push.
	rep := ss.onStop(abiCalleeRIP+2, abiEntryRSP-8, [6]uint64{9, 2, 3, 4, 5, 6}, fx.read, false)
	if len(rep.Violations) != 0 || len(ss.frames) != 1 {
		t.Fatalf("got %+v frames=%d, want no violations and one frame", rep, len(ss.frames))
	}
	rep = ss.onStop(abiReturn, abiCallRSP, [6]uint64{9, 2, 3, 4, 5, 6}, fx.read, false)
	if len(rep.Violations) != 1 || rep.Violations[0].Register != "rbx" {
		t.Fatalf("later return: %+v", rep)
	}
}

func TestShadowStackReturnElsewhereIsNotChecked(t *testing.T) {
	t.Parallel()
	fx := newABIFixture()
	ss := shadowStack{valid: true}
	saved := [6]uint64{1, 2, 3, 4, 5, 6}
	ss.armBeforeStep(fx.disasm, abiCallAddr, abiCallRSP, saved, false)
	ss.onStop(abiCalleeRIP, abiEntryRSP, saved, fx.read, false)

	rep := ss.onStop(0x402000, abiCallRSP, [6]uint64{0xff, 0, 0, 0, 0, 0}, fx.read, false)
	if len(rep.Violations) != 0 || len(ss.frames) != 0 {
		t.Fatalf("got %+v frames=%d", rep, len(ss.frames))
	}
}

func TestShadowStackInvalidReportsNotChecked(t *testing.T) {
	t.Parallel()
	ss := shadowStack{valid: true}
	ss.invalidate("shadow stack cleared by Continue")
	rep := ss.onStop(0x401000, 0x7fff0000, [6]uint64{}, newABIFixture().read, false)
	if rep.Checked || rep.Reason != "shadow stack cleared by Continue" {
		t.Fatalf("got %+v", rep)
	}
}

func TestShadowStackOutermostResetStillReportsReturn(t *testing.T) {
	t.Parallel()
	fx := newABIFixture()
	ss := shadowStack{valid: true}
	saved := [6]uint64{1, 2, 3, 4, 5, 6}
	ss.armBeforeStep(fx.disasm, abiCallAddr, abiCallRSP, saved, false)
	ss.onStop(abiCalleeRIP, abiEntryRSP, saved, fx.read, false)

	rep := ss.onStop(abiReturn, abiCallRSP, [6]uint64{0x99, 2, 3, 4, 5, 6}, fx.read, true)
	if !rep.Checked || len(rep.Violations) != 1 || rep.Violations[0].Register != "rbx" {
		t.Fatalf("got %+v", rep)
	}
	if !ss.valid || len(ss.frames) != 0 {
		t.Fatalf("not reset: valid=%v frames=%d", ss.valid, len(ss.frames))
	}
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
	if len(got) != 1 || got[0].Kind != ABIMisalignedCall || got[0].RSP != misRSP || got[0].CallAddr != abiCallAddr {
		t.Fatalf("got %+v", got)
	}
}
