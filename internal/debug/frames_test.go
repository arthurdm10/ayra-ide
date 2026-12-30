package debug

import (
	"cmp"
	"encoding/binary"
	"encoding/hex"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCallBefore(t *testing.T) {
	const ret = 0x2000
	for _, tc := range []struct {
		name, code       string
		target           uint64
		direct, indirect bool
	}{
		{name: "rel32", code: "90 90 e8 fb 0f 00 00", target: 0x2ffb, direct: true},
		{name: "rel32 backward", code: "e8 00 f0 ff ff", target: 0x1000, direct: true},
		{name: "register", code: "90 90 90 ff d0", indirect: true},
		{name: "extended register", code: "90 90 41 ff d3", indirect: true},
		{name: "rip-relative", code: "ff 15 10 00 00 00", indirect: true},
		{name: "scaled index", code: "ff 94 c8 00 01 00 00", indirect: true},
		{name: "could be either", code: "e8 00 00 ff d0", target: 0xffffffffd0ff2000, direct: true, indirect: true},
		{name: "jump", code: "90 90 e9 fb 0f 00 00"},
		{name: "nops", code: "90 90 90 90 90 90 90"},
		{name: "too short", code: "00"},
		{name: "ends like a cut VEX prefix", code: "90 90 c4 e2 78"},
		{name: "ends like a cut EVEX prefix", code: "90 62 f1 7c 48"},
		{name: "nothing", code: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mem := map[uint64]DisasmLine{}
			layout(t, mem, 0, tc.code)
			target, direct, indirect := callBefore(mem[0].Bytes, ret)
			assert.Equal(t, tc.direct, direct, "direct")
			assert.Equal(t, tc.indirect, indirect, "indirect")
			assert.Equal(t, tc.target, target)
		})
	}
}

// Addresses of the test program's functions.
const (
	fnStart     = 0x1000
	fnFactorial = 0x1100
	lblAgain    = 0x1104 // a loop label inside factorial
	fnAligned   = 0x1200
	fnOuter     = 0x1300
	fnJumpy     = 0x1400
	fnLeaf      = 0x1500
	lblSpin     = 0x1501 // a loop label inside leaf
	fnMain      = 0x1600
	fnTail      = 0x1700 // jumps down to leaf
	fnBig       = 0x1800
	fnPushy     = 0x1900 // pushes rbx after realigning rsp
	fnEnd       = 0x2000 // no symbol covers code from here on

	libcRet = 0x9002 // follows a call through a register, outside the program
	argcAt  = 0x7000 // rsp when the process started
)

// frameProgram is a program with the memory and the reader of one stop in it.
type frameProgram struct {
	frameReader
	words map[uint64]uint64
	ret   map[string]uint64 // return address of each call in _start
	keep  uint64            // keep_text, which _start falls through into
	syms  []frameSym
}

func newFrameProgram(t *testing.T) *frameProgram {
	t.Helper()
	mem := map[uint64]DisasmLine{}
	call := func(from, to uint64) string { return rel32("e8", from, to) }
	p := &frameProgram{words: map[uint64]uint64{argcAt: 1}, ret: map[string]uint64{}}
	pc := uint64(fnStart)
	add := func(insn string) {
		layout(t, mem, pc, insn)
		pc += uint64(len(mem[pc].Bytes))
	}
	const calls, exit = 9*5 + 2, 5 + 2
	p.keep = fnStart + calls + exit
	for _, c := range []struct {
		name string
		to   uint64
	}{
		{"factorial", fnFactorial},
		{"aligned", fnAligned},
		{"aligned2", fnAligned},
		{"outer", fnOuter},
		{"jumpy", fnJumpy},
		{"tail", fnTail},
		{"big", fnBig},
		{"pushy", fnPushy},
		{"keep", p.keep},
	} {
		add(call(pc, c.to))
		p.ret[c.name] = pc
	}
	add("ff d0") // call rax
	p.ret["pointer"] = pc
	add("b8 3c 00 00 00") // mov eax,60
	add("0f 05")
	require.Equal(t, p.keep, pc)
	layout(t, mem, p.keep, "48 83 ec 10", "90", "48 83 c4 10", "c3")
	layout(t, mem, fnFactorial,
		"53", "48 89 fb", "48 85 ff", "74 05", call(fnFactorial+9, fnFactorial), "5b", "c3")
	layout(t, mem, fnAligned, "55", "48 89 e5", "48 83 e4 f0", "90", "c9", "c3")
	layout(t, mem, fnOuter, "55", "48 89 e5", "48 83 e4 f0", call(fnOuter+8, fnAligned), "c9", "c3")
	layout(t, mem, fnJumpy, "53", "ff e0")
	layout(t, mem, fnLeaf, "90", "90", "c3")
	layout(t, mem, fnMain, "90", "c3")
	layout(t, mem, fnTail, "e9 fb fd ff ff") // jmp leaf
	layout(t, mem, fnBig, "48 81 ec 20 03 00 00", "90", "48 81 c4 20 03 00 00", "c3")
	layout(t, mem, fnPushy, "55", "48 89 e5", "48 83 e4 f0", "53", "90", "c9", "c3")
	layout(t, mem, libcRet-2, "ff d0", "90")

	p.load(mem,
		frameSym{"_start", fnStart},
		frameSym{"keep_text", p.keep},
		frameSym{"factorial", fnFactorial},
		frameSym{"again", lblAgain},
		frameSym{"aligned", fnAligned},
		frameSym{"outer", fnOuter},
		frameSym{"jumpy", fnJumpy},
		frameSym{"leaf", fnLeaf},
		frameSym{"spin", lblSpin},
		frameSym{"main", fnMain},
		frameSym{"tail", fnTail},
		frameSym{"big", fnBig},
		frameSym{"pushy", fnPushy},
	)
	return p
}

// rel32 encodes a call (e8) or a jump (e9) at from.
func rel32(op string, from, to uint64) string {
	return op + hex.EncodeToString(binary.LittleEndian.AppendUint32(nil, uint32(to-from-5)))
}

// load sets the code and its symbols, given in address order.
func (p *frameProgram) load(mem map[uint64]DisasmLine, syms ...frameSym) {
	p.syms = syms
	code := map[uint64]byte{}
	for _, l := range mem {
		for i, b := range l.Bytes {
			code[l.Address+uint64(i)] = b
		}
	}
	p.frameReader = frameReader{
		qword: func(a uint64) (uint64, bool) { v, ok := p.words[a]; return v, ok },
		effect: func(entry uint64) stackEffect {
			return analyzeStack(entry, func(a uint64) (DisasmLine, bool) { l, ok := mem[a]; return l, ok })
		},
		effectAvoiding: func(entry, avoid uint64) stackEffect {
			return analyzeStackAvoiding(entry, avoid, func(a uint64) (DisasmLine, bool) { l, ok := mem[a]; return l, ok })
		},
		symsBelow: func(a uint64, n int) []frameSym {
			var out []frameSym
			for _, s := range slices.Backward(p.syms) {
				if s.Addr <= a && a < fnEnd && len(out) < n {
					out = append(out, s)
				}
			}
			return out
		},
		callsBefore: func(ret uint64) (uint64, bool, bool) {
			var b []byte
			for a := ret - 7; a != ret; a++ {
				b = append(b, code[a])
			}
			return callBefore(b, ret)
		},
		addressTaken: func(uint64) bool { return false },
		stepped:      func(uint64, uint64) bool { return false },
		initialRSP:   argcAt,
		entryPoint:   fnStart,
		expired:      func() bool { return false },
	}
}

// put stores vals from addr up.
func (p *frameProgram) put(addr uint64, vals ...uint64) {
	for i, v := range vals {
		p.words[addr+uint64(i)*8] = v
	}
}

// recurse fills the stack with n calls of factorial and returns rsp in the last.
func (p *frameProgram) recurse(n int) uint64 {
	rsp := uint64(argcAt)
	ret := p.ret["factorial"]
	for i := range n {
		rsp -= 16
		p.put(rsp, uint64(100+i), ret)
		ret = fnFactorial + 14
	}
	return rsp
}

func frameNames(frames []CallFrame) []string {
	var out []string
	for _, f := range frames {
		out = append(out, f.Func)
	}
	return out
}

func TestCallerRBPUnsaved(t *testing.T) {
	regs := frameRegs{rbp: 7, rbpKnown: true}
	rbp, known := frameReader{}.callerRBP(frameFit{}, regs, nil)
	assert.True(t, known, "a function that leaves rbp alone")
	assert.Equal(t, uint64(7), rbp)
	_, known = frameReader{}.callerRBP(frameFit{point: stackPoint{RBPKnown: true}}, regs, nil)
	assert.False(t, known, "a function that set rbp without saving it")
}

func TestUnwindFrames(t *testing.T) {
	const noCall = "the value where the return address should be does not follow a call"
	const damaged = 0x4141414141414141

	t.Run("recursion", func(t *testing.T) {
		p := newFrameProgram(t)
		rsp := p.recurse(3)
		// again is nearer to rip than factorial.
		frames, reason := unwindFrames(p.frameReader, lblAgain, rsp, 0, nil)
		assert.Empty(t, reason)
		require.Equal(t, []string{"factorial", "factorial", "factorial", "_start"}, frameNames(frames))
		for i, f := range frames[:3] {
			low := rsp + uint64(i)*16
			assert.Equal(t, low, f.Low)
			assert.Equal(t, low+8, f.ReturnSlot)
			assert.Equal(t, uint64(fnFactorial), f.Entry)
			assert.False(t, f.Outermost)
			assert.Equal(t, []SlotLabel{
				{Addr: low, Value: uint64(102 - i), Kind: SlotSaved, Reg: "rbx"},
				{Addr: low + 8, Value: f.ReturnAddr, Kind: SlotReturn},
			}, f.Slots)
		}
		assert.Equal(t, uint64(lblAgain), frames[0].RIP)
		assert.Equal(t, frames[0].ReturnAddr, frames[1].RIP)
		assert.Equal(t, CallFrame{
			Func: "_start", Entry: fnStart, RIP: p.ret["factorial"], Low: argcAt, ReturnSlot: argcAt,
			Outermost: true, Found: 1, Slots: []SlotLabel{{Addr: argcAt, Value: 1, Kind: SlotArgc}},
		}, frames[3])
	})

	t.Run("first instruction and ret", func(t *testing.T) {
		p := newFrameProgram(t)
		rsp := p.recurse(1) + 8
		for _, rip := range []uint64{fnFactorial, fnFactorial + 15} {
			frames, reason := unwindFrames(p.frameReader, rip, rsp, 0, nil)
			assert.Empty(t, reason)
			require.Equal(t, []string{"factorial", "_start"}, frameNames(frames))
			assert.Equal(t, rsp, frames[0].ReturnSlot)
			assert.Equal(t, rsp, frames[0].Low)
		}
	})

	t.Run("realigned", func(t *testing.T) {
		p := newFrameProgram(t)
		p.put(argcAt-32, 7, 8, 0x55, p.ret["aligned"])
		frames, reason := unwindFrames(p.frameReader, fnAligned+8, argcAt-32, argcAt-16, nil)
		assert.Empty(t, reason)
		require.Equal(t, []string{"aligned", "_start"}, frameNames(frames))
		assert.Equal(t, uint64(argcAt-8), frames[0].ReturnSlot)
		assert.Equal(t, []SlotLabel{
			{Addr: argcAt - 32, Value: 7},
			{Addr: argcAt - 24, Value: 8},
			{Addr: argcAt - 16, Value: 0x55, Kind: SlotSaved, Reg: "rbp"},
			{Addr: argcAt - 8, Value: p.ret["aligned"], Kind: SlotReturn},
		}, frames[0].Slots)
	})

	t.Run("push after realigning", func(t *testing.T) {
		p := newFrameProgram(t)
		p.put(argcAt-24, 9, 0x55, p.ret["pushy"])
		frames, reason := unwindFrames(p.frameReader, fnPushy+9, argcAt-24, argcAt-16, nil)
		assert.Empty(t, reason)
		require.Equal(t, []string{"pushy", "_start"}, frameNames(frames))
		assert.Equal(t, []SlotLabel{
			{Addr: argcAt - 24, Value: 9, Kind: SlotUnknown}, // rbx
			{Addr: argcAt - 16, Value: 0x55, Kind: SlotSaved, Reg: "rbp"},
			{Addr: argcAt - 8, Value: p.ret["pushy"], Kind: SlotReturn},
		}, frames[0].Slots)
	})

	// aligned saved outer's rbp, and only that says where outer's frame is.
	alignedInOuter := func(p *frameProgram) (rip, rsp, rbp uint64) {
		p.put(argcAt-48, argcAt-16, fnOuter+13, 0, 0, 0x55, p.ret["outer"])
		return fnAligned + 8, argcAt - 48, argcAt - 48
	}
	t.Run("caller found through the saved rbp", func(t *testing.T) {
		p := newFrameProgram(t)
		rip, rsp, rbp := alignedInOuter(p)
		frames, reason := unwindFrames(p.frameReader, rip, rsp, rbp, nil)
		assert.Empty(t, reason)
		assert.Equal(t, []string{"aligned", "outer", "_start"}, frameNames(frames))

		p.words[argcAt-48] = damaged
		short, reason := unwindFrames(p.frameReader, rip, rsp, rbp, nil)
		assert.Equal(t, "cannot read the stack", reason)
		assert.Equal(t, []string{"aligned"}, frameNames(short))

		// The return address went too: the remembered frame still has the rbp.
		p.words[argcAt-40] = damaged
		frames, reason = unwindFrames(p.frameReader, rip, rsp, rbp, frames)
		assert.Empty(t, reason)
		require.Equal(t, []string{"aligned", "outer", "_start"}, frameNames(frames))
		assert.True(t, frames[0].Overwritten)
		assert.False(t, frames[1].Overwritten)
	})

	t.Run("a frame never lies below the one it called", func(t *testing.T) {
		p := newFrameProgram(t)
		rip, rsp, rbp := alignedInOuter(p)
		p.put(argcAt-80, 0, p.ret["outer"]) // left over from an earlier call
		p.words[argcAt-48] = argcAt - 80
		frames, reason := unwindFrames(p.frameReader, rip, rsp, rbp, nil)
		assert.Equal(t, []string{"aligned"}, frameNames(frames))
		assert.NotEmpty(t, reason)
	})

	t.Run("damaged before the first stop", func(t *testing.T) {
		p := newFrameProgram(t)
		p.put(argcAt-24, 0, 0, damaged)
		frames, reason := unwindFrames(p.frameReader, p.keep+4, argcAt-24, 0, nil)
		assert.Empty(t, frames)
		assert.Equal(t, noCall, reason)
	})

	t.Run("damaged after a stop", func(t *testing.T) {
		p := newFrameProgram(t)
		p.put(argcAt-24, 0, 0, p.ret["keep"])
		last, _ := unwindFrames(p.frameReader, p.keep+4, argcAt-24, 0, nil)
		require.Equal(t, []string{"keep_text", "_start"}, frameNames(last))
		p.put(argcAt-8, damaged)
		// The second round starts from frames that are already overwritten.
		for range 2 {
			before := slices.Clone(last)
			frames, reason := unwindFrames(p.frameReader, p.keep+4, argcAt-24, 0, last)
			assert.Empty(t, reason)
			require.Equal(t, []string{"keep_text", "_start"}, frameNames(frames))
			assert.True(t, frames[0].Overwritten)
			assert.Equal(t, uint64(damaged), frames[0].Found)
			assert.Equal(t, p.ret["keep"], frames[0].ReturnAddr)
			assert.Equal(t, SlotLabel{Addr: argcAt - 8, Value: damaged, Kind: SlotReturn}, frames[0].Slots[2])
			assert.True(t, frames[1].Outermost)
			assert.Equal(t, before, last, "last is not modified")
			last = frames
		}
	})

	t.Run("damaged frame that also looks like the entry point", func(t *testing.T) {
		p := newFrameProgram(t)
		p.put(argcAt-8, p.ret["keep"])
		last, _ := unwindFrames(p.frameReader, p.keep, argcAt-8, 0, nil)
		require.Equal(t, []string{"keep_text", "_start"}, frameNames(last))
		p.put(argcAt-8, damaged)
		effect := p.effect
		p.effect = func(entry uint64) stackEffect {
			eff := effect(entry)
			if entry == fnStart { // as if _start left 8 bytes on the stack before its exit
				eff.Points[p.keep] = stackPoint{RSP: -8, RSPKnown: true}
			}
			return eff
		}
		frames, _ := unwindFrames(p.frameReader, p.keep, argcAt-8, 0, last)
		require.Equal(t, []string{"keep_text", "_start"}, frameNames(frames))
		assert.True(t, frames[0].Overwritten)
	})

	t.Run("caller damaged by a helper", func(t *testing.T) {
		p := newFrameProgram(t)
		rsp := p.recurse(2)
		last, _ := unwindFrames(p.frameReader, lblAgain, rsp, 0, nil)
		p.put(argcAt-8, damaged)
		frames, reason := unwindFrames(p.frameReader, lblAgain, rsp, 0, last)
		assert.Empty(t, reason)
		require.Equal(t, []string{"factorial", "factorial", "_start"}, frameNames(frames))
		assert.False(t, frames[0].Overwritten)
		assert.True(t, frames[1].Overwritten)
	})

	t.Run("new value follows a call to another function", func(t *testing.T) {
		p := newFrameProgram(t)
		rsp := p.recurse(1)
		last, _ := unwindFrames(p.frameReader, lblAgain, rsp, 0, nil)
		p.put(argcAt-8, p.ret["aligned"])
		frames, _ := unwindFrames(p.frameReader, lblAgain, rsp, 0, last)
		require.NotEmpty(t, frames)
		assert.True(t, frames[0].Overwritten)

		frames, reason := unwindFrames(p.frameReader, lblAgain, rsp, 0, nil)
		assert.Empty(t, frames)
		assert.Equal(t, "the value where the return address should be follows a call to another function", reason)
	})

	t.Run("same function called from two places", func(t *testing.T) {
		p := newFrameProgram(t)
		p.put(argcAt-16, 0x55, p.ret["aligned"])
		last, _ := unwindFrames(p.frameReader, fnAligned+8, argcAt-16, argcAt-16, nil)
		require.Len(t, last, 2)
		p.put(argcAt-16, 0x66, p.ret["aligned2"])
		frames, _ := unwindFrames(p.frameReader, fnAligned+8, argcAt-16, argcAt-16, last)
		require.Len(t, frames, 2)
		assert.False(t, frames[0].Overwritten)
		assert.Equal(t, p.ret["aligned2"], frames[0].ReturnAddr)
		assert.False(t, frames[0].Slots[0].Changed, "another call saves another value")
	})

	t.Run("saved register changed", func(t *testing.T) {
		p := newFrameProgram(t)
		rsp := p.recurse(1)
		last, _ := unwindFrames(p.frameReader, lblAgain, rsp, 0, nil)
		frames, _ := unwindFrames(p.frameReader, lblAgain, rsp, 0, last)
		require.Len(t, frames, 2)
		assert.False(t, frames[0].Slots[0].Changed)
		p.put(rsp, 5)
		frames, _ = unwindFrames(p.frameReader, lblAgain, rsp, 0, last)
		require.Len(t, frames, 2)
		assert.True(t, frames[0].Slots[0].Changed)
		assert.False(t, frames[0].Overwritten)
	})

	taken := func(addrs ...uint64) func(uint64) bool {
		return func(a uint64) bool { return slices.Contains(addrs, a) }
	}
	t.Run("called through a pointer", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			rip     uint64
			taken   []uint64
			stepped bool
			want    string
		}{
			{name: "address taken", rip: fnFactorial + 4, taken: []uint64{fnFactorial}, want: "factorial"},
			{name: "stepped", rip: fnFactorial + 4, stepped: true, want: "factorial"},
			{name: "neither", rip: fnFactorial + 4},
			{name: "label at the same depth", rip: lblSpin, taken: []uint64{fnLeaf}, want: "leaf"},
			{name: "label at the same depth when stepped", rip: lblSpin, stepped: true},
			{name: "label and function both taken", rip: lblSpin, taken: []uint64{fnLeaf, lblSpin}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p := newFrameProgram(t)
				p.put(argcAt-16, 9, p.ret["pointer"])
				rsp := uint64(argcAt - 16)
				if tc.rip == lblSpin {
					rsp += 8
				}
				p.addressTaken = taken(tc.taken...)
				p.stepped = func(slot, ret uint64) bool {
					return tc.stepped && slot == argcAt-8 && ret == p.ret["pointer"]
				}
				frames, reason := unwindFrames(p.frameReader, tc.rip, rsp, 0, nil)
				assert.Empty(t, reason)
				require.Equal(t, []string{tc.want, "_start"}, frameNames(frames))
				f := frames[0]
				assert.Equal(t, uint64(argcAt-8), f.ReturnSlot)
				assert.Equal(t, SlotReturn, f.Slots[len(f.Slots)-1].Kind)
				assert.Equal(t, tc.want == "", f.Entry == 0)
				if tc.rip != lblSpin {
					kind := map[bool]SlotKind{true: SlotUnknown, false: SlotSaved}[tc.want == ""]
					assert.Equal(t, kind, f.Slots[0].Kind)
				}
			})
		}
	})

	t.Run("name is kept while the return address is", func(t *testing.T) {
		p := newFrameProgram(t)
		p.put(argcAt-16, 9, p.ret["pointer"])
		p.stepped = func(uint64, uint64) bool { return true }
		last, _ := unwindFrames(p.frameReader, fnFactorial+4, argcAt-16, 0, nil)
		p.stepped = func(uint64, uint64) bool { return false }
		frames, _ := unwindFrames(p.frameReader, fnFactorial+4, argcAt-16, 0, last)
		assert.Equal(t, []string{"factorial", "_start"}, frameNames(frames))
	})

	t.Run("direct call, then one through a pointer", func(t *testing.T) {
		p := newFrameProgram(t)
		rsp := p.recurse(1)
		last, _ := unwindFrames(p.frameReader, lblAgain, rsp, 0, nil)
		p.put(argcAt-8, p.ret["pointer"])
		frames, _ := unwindFrames(p.frameReader, lblAgain, rsp, 0, last)
		require.Equal(t, []string{"", "_start"}, frameNames(frames))
		assert.False(t, frames[0].Overwritten)
	})

	t.Run("reached by a jump from a function further up", func(t *testing.T) {
		p := newFrameProgram(t)
		p.put(argcAt-8, p.ret["tail"])
		last := []CallFrame{{Func: "leaf", Entry: fnLeaf, ReturnSlot: argcAt - 8, ReturnAddr: p.ret["aligned"]}}
		frames, reason := unwindFrames(p.frameReader, fnLeaf, argcAt-8, 0, last)
		assert.Empty(t, reason)
		require.Equal(t, []string{"tail", "_start"}, frameNames(frames))
		assert.False(t, frames[0].Overwritten)
	})

	t.Run("indirect jump", func(t *testing.T) {
		p := newFrameProgram(t)
		p.put(argcAt-16, 9, p.ret["jumpy"])
		frames, reason := unwindFrames(p.frameReader, fnJumpy+1, argcAt-16, 0, nil)
		assert.Empty(t, reason)
		require.Equal(t, []string{"jumpy", "_start"}, frameNames(frames))
		assert.Equal(t, []SlotLabel{
			{Addr: argcAt - 16, Value: 9},
			{Addr: argcAt - 8, Value: p.ret["jumpy"], Kind: SlotReturn},
		}, frames[0].Slots)
	})

	t.Run("main called by libc", func(t *testing.T) {
		p := newFrameProgram(t)
		p.put(0x6000, libcRet)
		p.addressTaken = taken(fnMain)
		frames, reason := unwindFrames(p.frameReader, fnMain, 0x6000, 0, nil)
		assert.Empty(t, reason)
		assert.Equal(t, []string{"main"}, frameNames(frames))

		p.put(argcAt-8, p.ret["pointer"]) // a static program has symbols further out
		frames, reason = unwindFrames(p.frameReader, fnMain, argcAt-8, 0, nil)
		assert.Empty(t, reason)
		assert.Equal(t, []string{"main"}, frameNames(frames))
	})

	t.Run("frame larger than the slots kept", func(t *testing.T) {
		p := newFrameProgram(t)
		rsp := uint64(argcAt - 8 - 0x320)
		p.put(rsp, make([]uint64, 100)...)
		p.put(argcAt-8, p.ret["big"])
		frames, _ := unwindFrames(p.frameReader, fnBig+7, rsp, 0, nil)
		require.Equal(t, []string{"big", "_start"}, frameNames(frames))
		assert.Len(t, frames[0].Slots, 64)
		assert.Equal(t, SlotLocal, frames[0].Slots[0].Kind)
		assert.Equal(t, uint64(argcAt-8), frames[0].ReturnSlot)
		assert.Equal(t, p.ret["big"], frames[0].Found)
	})

	t.Run("deep recursion", func(t *testing.T) {
		p := newFrameProgram(t)
		frames, reason := unwindFrames(p.frameReader, lblAgain, p.recurse(40), 0, nil)
		assert.Len(t, frames, 16)
		assert.Equal(t, "more calls not shown", reason)
	})

	t.Run("candidate limit", func(t *testing.T) {
		p := newFrameProgram(t)
		rsp := p.recurse(1)
		below := p.symsBelow
		p.symsBelow = func(a uint64, n int) []frameSym {
			assert.LessOrEqual(t, n, 32)
			return below(a, n)
		}
		frames, _ := unwindFrames(p.frameReader, lblAgain, rsp, 0, nil)
		assert.Len(t, frames, 2)
	})

	for _, tc := range []struct {
		name   string
		change func(p *frameProgram)
		rip    uint64
		want   int
		reason string
	}{
		{name: "unreadable stack", change: func(p *frameProgram) { clear(p.words) }, reason: "cannot read the stack"},
		{name: "no symbols", change: func(p *frameProgram) { p.syms = nil }, reason: "no symbols for this code"},
		{name: "not in any function", rip: fnEnd - 1, change: func(*frameProgram) {}, reason: "cannot tell how the stack was used here"},
		{name: "initial rsp unknown", change: func(p *frameProgram) { p.initialRSP = 0 }, want: 1, reason: noCall},
		{name: "another entry point", change: func(p *frameProgram) { p.entryPoint = fnMain }, want: 1, reason: noCall},
		{name: "entry point of another name", change: func(p *frameProgram) { p.syms[0].Name = "begin" }, want: 2},
		{
			name: "out of time",
			change: func(p *frameProgram) {
				done, below := false, p.symsBelow
				p.symsBelow = func(a uint64, n int) []frameSym { done = done || a == p.ret["factorial"]; return below(a, n) }
				p.expired = func() bool { return done }
			},
			want: 1, reason: "took too long",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newFrameProgram(t)
			rsp := p.recurse(1)
			tc.change(p)
			rip := tc.rip
			if rip == 0 {
				rip = lblAgain
			}
			frames, reason := unwindFrames(p.frameReader, rip, rsp, 0, nil)
			assert.Len(t, frames, tc.want)
			assert.Equal(t, tc.reason, reason)
		})
	}
}

// smallProgram loads functions given as an address, a name and instructions.
func smallProgram(t *testing.T, funcs ...smallFunc) *frameProgram {
	t.Helper()
	mem := map[uint64]DisasmLine{}
	var syms []frameSym
	for _, f := range funcs {
		layout(t, mem, f.addr, f.code...)
		syms = append(syms, frameSym{f.name, f.addr})
	}
	p := &frameProgram{words: map[uint64]uint64{argcAt: 1, argcAt + 8: 0x7f00}}
	p.load(mem, syms...)
	return p
}

type smallFunc struct {
	addr uint64
	name string
	code []string
}

func TestUnwindFramesEntryPoint(t *testing.T) {
	const f = 0x1100
	exit := []string{"b8 3c 00 00 00", "0f 05"}
	leaf := smallFunc{f, "f", []string{"53", "90", "5b", "c3"}}

	t.Run("argc popped", func(t *testing.T) {
		p := smallProgram(t, smallFunc{fnStart, "_start", append([]string{"5f", rel32("e8", 0x1001, f)}, exit...)}, leaf)
		frames, reason := unwindFrames(p.frameReader, 0x1001, argcAt+8, 0, nil)
		assert.Empty(t, reason)
		assert.Equal(t, []CallFrame{{
			Func: "_start", Entry: fnStart, RIP: 0x1001, Low: argcAt + 8, ReturnSlot: argcAt, Outermost: true, Found: 1,
		}}, frames)

		p.put(argcAt-8, 9, 0x1006) // the return address replaces argc
		frames, reason = unwindFrames(p.frameReader, f+1, argcAt-8, 0, nil)
		assert.Empty(t, reason)
		require.Equal(t, []string{"f", "_start"}, frameNames(frames))
		assert.Equal(t, uint64(argcAt), frames[0].ReturnSlot)
		assert.True(t, frames[1].Outermost)
		assert.Equal(t, uint64(argcAt+8), frames[1].Low)
		assert.Empty(t, frames[1].Slots)
	})

	t.Run("damaged function right after the exit", func(t *testing.T) {
		p := smallProgram(t,
			smallFunc{fnStart, "_start", append([]string{rel32("e8", fnStart, 0x100d), "50"}, exit...)},
			smallFunc{0x100d, "f", leaf.code})
		p.put(argcAt-16, 9, 0x4141414141414141)
		frames, reason := unwindFrames(p.frameReader, 0x100e, argcAt-16, 0, nil)
		assert.Empty(t, frames)
		assert.Equal(t, "the value where the return address should be does not follow a call", reason)
	})

	for _, tc := range []struct {
		name  string
		funcs []smallFunc
		rip   uint64
	}{
		{
			name: "jump to a function that is also called",
			funcs: []smallFunc{
				{fnStart, "_start", []string{"74 05", rel32("e8", 0x1002, f), "90", rel32("e9", 0x1008, f)}},
				{f, "exit", exit},
			},
			rip: f,
		},
		{
			name: "continues after a function in its middle",
			funcs: []smallFunc{
				{fnStart, "_start", []string{rel32("e9", fnStart, 0x100c)}},
				{0x1005, "die", exit},
				{0x100c, "go", append([]string{"90", rel32("e8", 0x100d, 0x1005)}, exit...)},
			},
			rip: 0x100c,
		},
		{
			name: "label after a write",
			funcs: []smallFunc{
				{fnStart, "_start", []string{"b8 01 00 00 00", "0f 05"}},
				{0x1007, "done", exit},
			},
			rip: 0x1007,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := smallProgram(t, tc.funcs...)
			frames, reason := unwindFrames(p.frameReader, tc.rip, argcAt, 0, nil)
			assert.Empty(t, reason)
			assert.Equal(t, []string{"_start"}, frameNames(frames))
		})
	}

	t.Run("push over argc", func(t *testing.T) {
		p := smallProgram(t, smallFunc{fnStart, "_start", append([]string{"5f", "57", "90"}, exit...)})
		frames, _ := unwindFrames(p.frameReader, 0x1002, argcAt, 0, nil)
		require.Len(t, frames, 1)
		assert.Equal(t, []SlotLabel{{Addr: argcAt, Value: 1, Kind: SlotPushed, Reg: "rdi"}}, frames[0].Slots)
	})

	t.Run("argc is not named once it was popped", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			code []string
			rip  uint64
			want SlotKind
		}{
			{"push of a constant", append([]string{"5f", "6a 3c"}, exit...), 0x1003, SlotUnknown},
			{"room made after a call", append([]string{"5f", rel32("e8", 0x1001, f), "48 83 ec 08"}, exit...), 0x100a, SlotUnknown},
			{"popped on one path", append([]string{"74 03", "5f", "6a 3c", "90"}, exit...), 0x1005, SlotUnknown},
			{"not popped", append([]string{"6a 3c", "58"}, exit...), 0x1003, SlotArgc},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p := smallProgram(t, smallFunc{fnStart, "_start", tc.code}, leaf)
				frames, reason := unwindFrames(p.frameReader, tc.rip, argcAt, 0, nil)
				assert.Empty(t, reason)
				require.Len(t, frames, 1)
				assert.True(t, frames[0].Outermost)
				assert.Equal(t, []SlotLabel{{Addr: argcAt, Value: 1, Kind: tc.want}}, frames[0].Slots)
			})
		}
	})

	t.Run("found when the time ran out", func(t *testing.T) {
		p := smallProgram(t,
			smallFunc{0xf00, "below", []string{"90", "c3"}},
			smallFunc{fnStart, "_start", append([]string{"90"}, exit...)})
		done, effect := false, p.effect
		p.effect = func(a uint64) stackEffect { done = true; return effect(a) }
		p.expired = func() bool { return done }
		frames, reason := unwindFrames(p.frameReader, 0x1001, argcAt, 0, nil)
		assert.Empty(t, frames, "another function could fit as well")
		assert.Equal(t, reasonTime, reason)
	})

	t.Run("a direct call that the entry point could have replaced", func(t *testing.T) {
		const below = 0xf00
		p := smallProgram(t,
			smallFunc{below, "below", []string{rel32("e9", below, f)}},
			smallFunc{fnStart, "_start", []string{rel32("e8", fnStart, below), "50", rel32("e9", 0x1006, f)}},
			smallFunc{f, "common", []string{"90", "c3"}})
		p.put(argcAt-8, 0x1005)
		frames, reason := unwindFrames(p.frameReader, f, argcAt-8, 0, nil)
		assert.Empty(t, frames)
		assert.Equal(t, reasonNoEffect, reason)
	})
}

// A called function that also has an indirect jump is still proven where its
// direct jump leads.
func TestUnwindFramesPartialTarget(t *testing.T) {
	p := smallProgram(t,
		smallFunc{fnStart, "_start", []string{rel32("e8", fnStart, 0x1200), "b8 3c 00 00 00", "0f 05"}},
		smallFunc{0x1100, "f", []string{"90", "c3"}},
		smallFunc{0x1200, "dispatch", []string{"74 02", "ff e0", rel32("e9", 0x1204, 0x1100)}})
	p.put(argcAt-8, 0x1005)
	frames, reason := unwindFrames(p.frameReader, 0x1100, argcAt-8, 0, nil)
	assert.Empty(t, reason)
	assert.Equal(t, []string{"dispatch", "_start"}, frameNames(frames))
}

func TestUnwindFramesDispatcher(t *testing.T) {
	const f, dispatch = 0x1100, 0x1200
	for _, tc := range []struct {
		name  string
		funcs []smallFunc
		want  string
	}{
		{name: "jumps through a register", funcs: []smallFunc{{dispatch, "dispatch", []string{"ff e0"}}}, want: reasonNoEffect},
		{name: "has no symbol", want: reasonOtherCall},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := smallProgram(t, append([]smallFunc{
				{fnStart, "_start", []string{rel32("e8", 0x1000, f), rel32("e8", 0x1005, dispatch), "b8 3c 00 00 00", "0f 05"}},
				{f, "f", []string{"53", "90", "5b", "c3"}},
			}, tc.funcs...)...)
			p.put(argcAt-16, 9, 0x1005)
			last, _ := unwindFrames(p.frameReader, f+1, argcAt-16, 0, nil)
			require.Equal(t, []string{"f", "_start"}, frameNames(last))
			p.put(argcAt-8, 0x100a)
			frames, reason := unwindFrames(p.frameReader, f+1, argcAt-16, 0, last)
			assert.Empty(t, frames)
			assert.Equal(t, tc.want, reason)
		})
	}
}

// What was not looked at because the time ran out could have fitted better.
func TestUnwindFramesOutOfTime(t *testing.T) {
	const f, g = 0xf00, 0x1100
	program := func(t *testing.T, push string) *frameProgram {
		t.Helper()
		code := []string{rel32("e9", f, g)}
		if push != "" {
			code = []string{push, rel32("e9", f+1, g)}
		}
		return smallProgram(t,
			smallFunc{f, "f", code},
			smallFunc{fnStart, "_start", []string{rel32("e8", fnStart, f), "ff d0", "b8 3c 00 00 00", "0f 05"}},
			smallFunc{g, "g", []string{"90", "c3"}})
	}
	// expireIn makes the time run out during the analysis of f, the last
	// candidate, which then says nothing.
	expireIn := func(p *frameProgram) {
		done, effect := false, p.effect
		p.effect = func(a uint64) stackEffect {
			if a == f {
				done = true
				return stackEffect{Entry: a, Indirect: true}
			}
			return effect(a)
		}
		p.expired = func() bool { return done }
	}

	t.Run("no damage", func(t *testing.T) {
		p := program(t, "53")
		p.put(argcAt-16, 7, 0x1005) // f pushed rbx and jumped into g
		last := []CallFrame{{Func: "g", Entry: g, ReturnSlot: argcAt - 16, ReturnAddr: 0x1007}}
		frames, _ := unwindFrames(p.frameReader, g, argcAt-16, 0, last)
		require.Equal(t, []string{"f", "_start"}, frameNames(frames), "with time left")
		expireIn(p)
		frames, reason := unwindFrames(p.frameReader, g, argcAt-16, 0, last)
		assert.Empty(t, frames)
		assert.Equal(t, reasonTime, reason)
	})

	t.Run("no name", func(t *testing.T) {
		p := program(t, "")
		p.put(argcAt-8, 0x1007) // follows the call through rax
		p.addressTaken = func(uint64) bool { return true }
		frames, _ := unwindFrames(p.frameReader, g, argcAt-8, 0, nil)
		require.Equal(t, []string{"", "_start"}, frameNames(frames), "with time left")
		expireIn(p)
		frames, reason := unwindFrames(p.frameReader, g, argcAt-8, 0, nil)
		assert.Empty(t, frames)
		assert.Equal(t, reasonTime, reason)
	})

	t.Run("between two searches for an address", func(t *testing.T) {
		p := program(t, "")
		p.put(argcAt-8, 0x1007)
		searches := 0
		p.addressTaken = func(uint64) bool { searches++; return true }
		p.expired = func() bool { return searches > 0 }
		frames, reason := unwindFrames(p.frameReader, g, argcAt-8, 0, nil)
		assert.Empty(t, frames)
		assert.Equal(t, reasonTime, reason)
		assert.Equal(t, 1, searches)
	})
}

func TestUnwindFramesReasonNotDamage(t *testing.T) {
	const f, block = 0x1100, 0x1180
	for _, tc := range []struct {
		name  string
		f     []string
		value uint64 // at rsp
	}{
		{"case block of a jump table", []string{"ff e0"}, 0x1005},
		{"case block after a push", []string{"53", "ff e0"}, 7},
		{"unknown depth", []string{"48 89 c4", rel32("e9", f+3, block)}, 7}, // mov rsp,rax
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := smallProgram(t,
				smallFunc{fnStart, "_start", []string{rel32("e8", fnStart, f), "b8 3c 00 00 00", "0f 05"}},
				smallFunc{f, "f", tc.f},
				smallFunc{block, "block", []string{"90", "c3"}})
			p.put(argcAt-16, tc.value, 0x1005)
			frames, reason := unwindFrames(p.frameReader, block, argcAt-16, 0, nil)
			assert.Empty(t, frames)
			assert.Equal(t, reasonNoEffect, reason)
		})
	}
}

// A return address left over from an earlier call passes the same proof as a
// live one, so a proof counts only when it is the only one.
func TestUnwindFramesOnlyExplanation(t *testing.T) {
	const f, leftover = 0x1200, 0x1005
	// bails pushes rbx and leaves through to, or returns.
	bails := func(at, to uint64) smallFunc {
		return smallFunc{at, "check", []string{"53", "74 02", "5b", "c3", rel32("e9", at+5, to)}}
	}
	exit := []string{"b8 3c 00 00 00", "0f 05"}
	for _, check := range []uint64{0xf00, 0x1100} { // on either side of the code that calls it
		t.Run("entry point also fits", func(t *testing.T) {
			const fail = 0x100e
			p := smallProgram(t, inOrder(bails(check, fail),
				smallFunc{fnStart, "_start", []string{rel32("e8", fnStart, check), "48 83 ec 10", rel32("e9", 0x1009, fail)}},
				smallFunc{fail, "fail", exit})...)
			p.put(argcAt-16, 0, leftover)
			frames, reason := unwindFrames(p.frameReader, fail, argcAt-16, 0, nil)
			assert.Empty(t, frames)
			assert.Equal(t, reasonNoEffect, reason)
		})

		t.Run("another function also fits", func(t *testing.T) {
			const fail = f + 14
			p := smallProgram(t, inOrder(bails(check, fail),
				smallFunc{fnStart, "_start", append([]string{rel32("e8", fnStart, f)}, exit...)},
				smallFunc{f, "f", []string{rel32("e8", f, check), "48 83 ec 10", rel32("e9", f+9, fail)}},
				smallFunc{fail, "fail", exit})...)
			p.put(argcAt-24, 0, f+5, leftover)
			frames, reason := unwindFrames(p.frameReader, fail, argcAt-24, 0, nil)
			assert.Empty(t, frames)
			assert.Equal(t, reasonNoEffect, reason)
		})

		t.Run("shared tail with one explanation", func(t *testing.T) {
			const tail = 0x100e
			p := smallProgram(t, inOrder(bails(check, tail),
				smallFunc{fnStart, "_start", append([]string{rel32("e8", fnStart, check)}, exit...)},
				smallFunc{tail, "tail", []string{"5b", "c3"}})...)
			p.put(argcAt-16, 9, leftover)
			frames, reason := unwindFrames(p.frameReader, tail, argcAt-16, 0, nil)
			assert.Empty(t, reason)
			require.Equal(t, []string{"check", "_start"}, frameNames(frames))
			assert.Equal(t, SlotSaved, frames[0].Slots[0].Kind)

			// It goes before damage to a function that was at this depth earlier.
			last := []CallFrame{{Func: "tail", Entry: tail, ReturnSlot: argcAt - 16, ReturnAddr: leftover}}
			frames, _ = unwindFrames(p.frameReader, tail, argcAt-16, 0, last)
			require.Equal(t, []string{"check", "_start"}, frameNames(frames))
			assert.False(t, frames[0].Overwritten)
		})
	}

	t.Run("no time to look for another", func(t *testing.T) {
		p := newFrameProgram(t)
		rsp := p.recurse(1)
		done, effect := false, p.effect
		p.effect = func(a uint64) stackEffect { done = done || a == fnFactorial; return effect(a) }
		p.expired = func() bool { return done }
		frames, reason := unwindFrames(p.frameReader, lblAgain, rsp, 0, nil)
		assert.Empty(t, frames)
		assert.Equal(t, reasonTime, reason)
	})
}

// inOrder sorts funcs by address, as smallProgram needs them.
func inOrder(funcs ...smallFunc) []smallFunc {
	slices.SortFunc(funcs, func(a, b smallFunc) int { return cmp.Compare(a.addr, b.addr) })
	return funcs
}

func TestMovesStack(t *testing.T) {
	for cmd, want := range map[string]bool{
		"run": true, "r 1 2": true, "start": true, "starti": true, "jump *0x1000": true, "j 5": true,
		"record goto begin": true, "rec g 5": true, "restart 1": true,
		"record": false, "record stop": false, "info registers": false, "step": false, "return": false,
	} {
		assert.Equal(t, want, movesStack(commandWord(cmd)), cmd)
	}
}

// The function that is really running may be out of reach of the search, or not
// say how deep the stack is.
func TestUnwindFramesHiddenRival(t *testing.T) {
	const fail = 0x1100
	exit := []string{"b8 3c 00 00 00", "0f 05"}
	check := func(at uint64) smallFunc {
		return smallFunc{at, "check", []string{"53", "74 02", "5b", "c3", rel32("e9", at+5, fail)}}
	}
	start := func(at, check uint64) smallFunc {
		return smallFunc{at, "_start", []string{rel32("e8", at, check), "48 83 ec 10", rel32("e9", at+9, fail)}}
	}
	labels := []smallFunc{start(fnStart, 0x1200)}
	for a := uint64(0x1010); a < 0x1010+maxFrameSyms+8; a++ {
		labels = append(labels, smallFunc{a, "label", []string{"90"}})
	}
	for _, tc := range []struct {
		name  string
		entry uint64
		funcs []smallFunc
		size  uint64 // of the stack in use
		rbp   uint64
		words map[uint64]uint64
	}{
		{
			name: "entry point above", entry: 0x1200, size: 16,
			funcs: []smallFunc{check(fnStart), {fail, "fail", exit}, start(0x1200, fnStart)},
			words: map[uint64]uint64{argcAt - 8: 0x1205},
		},
		{
			name: "entry point behind many labels", entry: fnStart, size: 16,
			funcs: append(labels, smallFunc{fail, "fail", exit}, check(0x1200)),
			words: map[uint64]uint64{argcAt - 8: 0x1005},
		},
		{
			name: "entry point aligned rsp", entry: fnStart, size: 16,
			funcs: []smallFunc{
				{fnStart, "_start", []string{"48 83 e4 f0", rel32("e8", 0x1004, 0x1200), "48 83 ec 10", rel32("e9", 0x100d, fail)}},
				{fail, "fail", exit}, check(0x1200),
			},
			words: map[uint64]uint64{argcAt - 8: 0x1009},
		},
		{
			name: "function with a large frame", entry: fnStart, size: 8 + 1024 + 16,
			funcs: []smallFunc{
				{fnStart, "_start", append([]string{rel32("e8", fnStart, 0x1300)}, exit...)},
				{fail, "fail", exit}, check(0x1200),
				{0x1300, "f", []string{"48 81 ec 00 04 00 00", rel32("e8", 0x1307, 0x1200), "48 83 ec 10", rel32("e9", 0x1310, fail)}},
			},
			words: map[uint64]uint64{argcAt - 8: 0x1005, argcAt - 8 - 1024 - 8: 0x130c},
		},
		{
			// _start reaches fail through the table, and the walk past quit reaches
			// it through check.
			name: "entry point with a jump table", entry: fnStart, size: 16, rbp: argcAt,
			funcs: []smallFunc{
				{fnStart, "_start", []string{
					"48 89 e5", "48 83 e4 f0", rel32("e8", 0x1007, 0x1019), "48 83 ec 10",
					"77 02", "ff 23", rel32("e8", 0x1014, 0x1200),
				}},
				check(0x1019), {fail, "fail", exit}, {0x1200, "quit", exit},
			},
			words: map[uint64]uint64{argcAt - 8: 0x100c},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := smallProgram(t, tc.funcs...)
			p.entryPoint = tc.entry
			p.put(argcAt-tc.size, make([]uint64, tc.size/8)...)
			maps.Copy(p.words, tc.words)
			frames, reason := unwindFrames(p.frameReader, fail, argcAt-tc.size, tc.rbp, nil)
			assert.Empty(t, frames)
			assert.Equal(t, reasonNoEffect, reason)
		})
	}
}

func TestUnwindFramesNoRival(t *testing.T) {
	const f, g = 0x1100, 0x1200
	start := smallFunc{fnStart, "_start", []string{rel32("e8", fnStart, f), "b8 3c 00 00 00", "0f 05"}}

	// Seen from the label alone, leave puts rsp anywhere.
	t.Run("label before leave", func(t *testing.T) {
		p := smallProgram(t, start,
			smallFunc{f, "f", []string{"55", "48 89 e5", "48 83 ec 10"}},
			smallFunc{f + 8, "done", []string{"c9", "c3"}})
		p.put(argcAt-8, 0x1005)
		frames, reason := unwindFrames(p.frameReader, f+9, argcAt-8, 0, nil)
		assert.Empty(t, reason)
		assert.Equal(t, []string{"f", "_start"}, frameNames(frames))
	})

	// As far as the code says, _start runs on into work, at an unknown depth.
	for name, quit := range map[string]uint64{"exit helper": f + 0x20, "external exit": 0x9000} {
		t.Run(name+" after an aligned rsp", func(t *testing.T) {
			p := smallProgram(t,
				smallFunc{fnStart, "_start", []string{"48 83 e4 f0", rel32("e8", 0x1004, 0x100e), rel32("e8", 0x1009, quit)}},
				smallFunc{0x100e, "work", []string{"53", "90", "5b", "c3"}},
				smallFunc{f + 0x20, "quit", []string{"b8 3c 00 00 00", "0f 05"}})
			p.put(argcAt-8, 0x1009)
			frames, _ := unwindFrames(p.frameReader, 0x100e, argcAt-8, 0, nil)
			assert.Equal(t, []string{"work"}, frameNames(frames))
			p.put(argcAt-16, 7)
			frames, _ = unwindFrames(p.frameReader, 0x100f, argcAt-16, 0, nil)
			assert.Equal(t, []string{"work"}, frameNames(frames))
		})
	}

	// The code before work runs on into it and explains the stop through rbp.
	quit := smallFunc{g, "quit", []string{"b8 3c 00 00 00", "0f 05"}}
	work := []string{"53", "90", "5b", "c3"}
	t.Run("entry point with rbp", func(t *testing.T) {
		p := smallProgram(t,
			smallFunc{fnStart, "_start", []string{"48 89 e5", "48 83 e4 f0", rel32("e8", 0x1007, 0x1011), rel32("e8", 0x100c, g)}},
			smallFunc{0x1011, "work", work}, quit)
		p.put(argcAt-16, 7, 0x100c)
		frames, reason := unwindFrames(p.frameReader, 0x1012, argcAt-16, argcAt, nil)
		assert.Empty(t, reason)
		assert.Equal(t, []string{"work", "_start"}, frameNames(frames))
	})
	t.Run("function with rbp", func(t *testing.T) {
		p := smallProgram(t, start,
			smallFunc{f, "f", []string{"55", "48 89 e5", "48 83 e4 f0", rel32("e8", f+8, f+18), rel32("e8", f+13, g)}},
			smallFunc{f + 18, "work", work}, quit)
		p.put(argcAt-32, 7, f+13, 0, 0x1005)
		frames, reason := unwindFrames(p.frameReader, f+19, argcAt-32, argcAt-16, nil)
		assert.Empty(t, reason)
		assert.Equal(t, []string{"work", "f", "_start"}, frameNames(frames))
	})

	t.Run("mutual recursion", func(t *testing.T) {
		p := smallProgram(t, start,
			smallFunc{f, "f", []string{"53", rel32("e8", f+1, g), "5b", "c3"}},
			smallFunc{g, "g", []string{"55", rel32("e8", g+1, f), "5d", "c3"}})
		p.put(argcAt-48, 1, g+6, 2, f+6, 3, 0x1005)
		frames, reason := unwindFrames(p.frameReader, f+1, argcAt-48, 0, nil)
		assert.Empty(t, reason)
		assert.Equal(t, []string{"f", "g", "f", "_start"}, frameNames(frames))
	})
}
