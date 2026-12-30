package debug

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const stackTestEntry = 0x1000

// layout places the instructions, written as hex with an optional "; text", one
// after another from addr and returns the address of each.
func layout(t *testing.T, mem map[uint64]DisasmLine, addr uint64, insns ...string) []uint64 {
	t.Helper()
	var addrs []uint64
	for _, s := range insns {
		code, text, _ := strings.Cut(s, ";")
		b, err := hex.DecodeString(strings.ReplaceAll(code, " ", ""))
		require.NoError(t, err)
		mem[addr] = DisasmLine{Address: addr, Bytes: b, Text: strings.TrimSpace(text)}
		addrs = append(addrs, addr)
		addr += uint64(len(b))
	}
	return addrs
}

func analyzeMem(mem map[uint64]DisasmLine) stackEffect {
	return analyzeStack(stackTestEntry, func(a uint64) (DisasmLine, bool) {
		l, ok := mem[a]
		return l, ok
	})
}

func TestAnalyzeStack(t *testing.T) {
	const (
		pushRBX  = "53"
		popRBX   = "5b"
		pushRBP  = "55"
		popRBP   = "5d"
		movRBPSP = "48 89 e5"
		sub32    = "48 83 ec 20"
		add8     = "48 83 c4 08"
		align16  = "48 83 e4 f0"
		movRBX   = "48 c7 c3 05 00 00 00"
		call     = "e8 00 01 00 00"
		leave    = "c9"
		ret      = "c3"
		nop      = "90"
		syscall  = "0f 05"
		int80    = "cd 80"
		eax1     = "b8 01 00 00 00"
		eax60    = "b8 3c 00 00 00"
	)
	at := func(rsp int64, pushes ...slotPush) stackPoint {
		return stackPoint{RSP: rsp, RSPKnown: true, Pushes: pushes}
	}
	framed := func(p stackPoint, rbp int64) stackPoint {
		p.RBP, p.RBPKnown = rbp, true
		return p
	}
	lost := func(pushes ...slotPush) stackPoint { return stackPoint{Pushes: pushes} }
	rbx := slotPush{Off: -8, Reg: "rbx", Saved: true}
	rbp := slotPush{Off: -8, Reg: "rbp", Saved: true}
	rbxDirty := slotPush{Off: -8, Reg: "rbx"}
	rbp0 := slotPush{Off: -8, Reg: "rbp"} // never restored

	for _, tc := range []struct {
		name      string
		code      []string
		want      map[int]stackPoint // by instruction index
		unreached []int
		indirect  bool
	}{
		{name: "entry", code: []string{ret}, want: map[int]stackPoint{0: at(0)}},
		{
			name: "push and at ret",
			code: []string{pushRBX, movRBX, popRBX, ret},
			want: map[int]stackPoint{0: at(0), 1: at(-8, rbx), 2: at(-8, rbx), 3: at(0)},
		},
		{
			name: "frame pointer",
			code: []string{pushRBP, movRBPSP, sub32, nop, leave, ret},
			want: map[int]stackPoint{3: framed(at(-40, rbp), -8), 5: at(0)},
		},
		{
			name: "realigned and leave after",
			code: []string{pushRBP, movRBPSP, sub32, align16, nop, leave, ret},
			want: map[int]stackPoint{4: framed(lost(rbp), -8), 6: at(0)},
		},
		{
			name: "pop while realigned forgets the pushes",
			code: []string{pushRBX, align16, "50", "58", nop, ret}, // push rax; pop rax
			want: map[int]stackPoint{3: lost(rbxDirty), 4: {Popped: true}},
		},
		{
			name: "pop rbp epilogue",
			code: []string{pushRBP, movRBPSP, sub32, "48 89 ec", popRBP, ret}, // mov rsp,rbp
			want: map[int]stackPoint{4: framed(at(-8, rbp), -8), 5: at(0)},
		},
		{
			name: "temporary",
			code: []string{"57", call, add8, ret},
			want: map[int]stackPoint{1: at(-8, slotPush{Off: -8, Reg: "rdi"}), 2: at(-8, slotPush{Off: -8, Reg: "rdi"}), 3: at(0)},
		},
		{name: "not restored", code: []string{pushRBX, add8, ret}, want: map[int]stackPoint{1: at(-8, rbxDirty)}},
		{name: "written first", code: []string{movRBX, pushRBX, popRBX, ret}, want: map[int]stackPoint{2: at(-8, rbxDirty)}},
		{name: "low byte written first", code: []string{"b3 01", pushRBX, popRBX, ret}, want: map[int]stackPoint{2: at(-8, rbxDirty)}},
		{name: "cpuid writes rbx", code: []string{"0f a2", pushRBX, popRBX, ret}, want: map[int]stackPoint{2: at(-8, rbxDirty)}},
		{name: "compared first", code: []string{"48 85 db", pushRBX, popRBX, ret}, want: map[int]stackPoint{2: at(-8, rbx)}},
		{
			name: "restored register is unwritten again",
			code: []string{pushRBX, movRBX, popRBX, pushRBX, popRBX, ret},
			want: map[int]stackPoint{4: at(-8, rbx)},
		},
		{
			name: "paths agree",
			code: []string{"74 04", pushRBX, popRBX, "eb 02", pushRBX, popRBX, nop, ret},
			want: map[int]stackPoint{6: at(0)},
		},
		{
			name: "paths differ",
			code: []string{"74 01", pushRBX, nop, ret},
			want: map[int]stackPoint{2: lost()},
		},
		{
			name: "written on one path",
			code: []string{"74 07", movRBX, pushRBX, popRBX, ret},
			want: map[int]stackPoint{3: at(-8, rbxDirty)},
		},
		{
			name: "early return",
			code: []string{pushRBX, "74 02", popRBX, ret, nop, popRBX, ret},
			want: map[int]stackPoint{4: at(-8, rbx), 6: at(0)},
		},
		{name: "indirect jump", code: []string{"ff e0", nop}, want: map[int]stackPoint{0: at(0)}, indirect: true},
		{name: "lea", code: []string{"48 8d 64 24 e8", nop, ret}, want: map[int]stackPoint{1: at(-24)}},
		{
			name: "wide immediates",
			code: []string{"48 81 ec 00 01 00 00", "48 83 c4 f8", "48 8d a4 24 00 ff ff ff", ret}, // sub 256; add -8; lea -256
			want: map[int]stackPoint{1: at(-256), 2: at(-264), 3: at(-520)},
		},
		{
			name: "negative 32-bit immediates",
			code: []string{pushRBX, "48 81 c4 00 ff ff ff", "48 81 e4 00 ff ff ff", ret}, // add rsp,-256; and rsp,-256
			want: map[int]stackPoint{2: at(-264, rbxDirty), 3: lost(rbxDirty)},
		},
		{
			name: "VEX before the push",
			code: []string{"c5 f8 77 ; vzeroupper", pushRBX, popRBX, ret},
			want: map[int]stackPoint{2: at(-8, rbx)},
		},
		{
			name: "VEX writes rbx",
			code: []string{"c4 e2 f1 f7 d8 ; shlx rbx,rax,rcx", pushRBX, popRBX, ret},
			want: map[int]stackPoint{2: at(-8, rbxDirty)},
		},
		{
			name: "VEX writes ebx in AT&T syntax",
			code: []string{"c4 e2 71 f7 d8 ; shlx %ecx,%eax,%ebx", pushRBX, popRBX, ret},
			want: map[int]stackPoint{2: at(-8, rbxDirty)},
		},
		{
			name: "VEX writes r12d",
			code: []string{"c4 62 71 f7 e0 ; shlx r12d,eax,ecx", "41 54", "41 5c", ret}, // push r12; pop r12
			want: map[int]stackPoint{2: at(-8, slotPush{Off: -8, Reg: "r12"})},
		},
		{
			name: "VEX names rbp",
			code: []string{pushRBP, movRBPSP, "c5 f9 6e ed ; vmovd xmm5,ebp", ret},
			want: map[int]stackPoint{3: at(-8, rbp0)},
		},
		{
			name: "VEX addresses through rbp in Intel syntax",
			code: []string{pushRBP, movRBPSP, "c5 fb 10 45 f8 ; vmovsd xmm0,QWORD PTR [rbp-0x8]", nop, leave, ret},
			want: map[int]stackPoint{3: framed(at(-8, rbp), -8), 5: at(0)},
		},
		{
			name: "VEX addresses through rbp in AT&T syntax",
			code: []string{pushRBP, movRBPSP, "c5 fb 10 45 f8 ; vmovsd -0x8(%rbp),%xmm0", nop, leave, ret},
			want: map[int]stackPoint{3: framed(at(-8, rbp), -8), 5: at(0)},
		},
		{
			name: "VEX addresses through rbx in Intel syntax",
			code: []string{"c5 fb 10 03 ; vmovsd xmm0,QWORD PTR [rbx]", pushRBX, popRBX, ret},
			want: map[int]stackPoint{2: at(-8, rbx)},
		},
		{
			name: "VEX addresses through rbx in AT&T syntax",
			code: []string{"c5 fb 10 03 ; vmovsd (%rbx),%xmm0", pushRBX, popRBX, ret},
			want: map[int]stackPoint{2: at(-8, rbx)},
		},
		{name: "VEX", code: []string{pushRBX, "c5 f8 77", popRBX, ret}, want: map[int]stackPoint{2: at(-8, rbx), 3: at(0)}},
		{name: "operand size", code: []string{"66 50", "9c", ret}, want: map[int]stackPoint{1: at(-2), 2: at(-10)}},
		{name: "unknown write to rsp", code: []string{pushRBX, "48 89 c4", ret}, want: map[int]stackPoint{2: {Popped: true}}}, // mov rsp,rax
		{
			name: "unknown opcode writes rbx",
			code: []string{"66 48 0f 38 f6 d8 ; adcx rbx,rax", pushRBX, popRBX, ret},
			want: map[int]stackPoint{2: at(-8, rbxDirty)},
		},
		{
			name: "store over a push",
			code: []string{pushRBX, "48 89 3c 24", popRBX, pushRBX, popRBX, ret},
			want: map[int]stackPoint{2: at(-8), 4: at(-8, rbxDirty)},
		},
		{
			name: "store over the saved rbp",
			code: []string{pushRBP, movRBPSP, "48 89 7d 00", popRBP, ret},
			want: map[int]stackPoint{3: framed(at(-8), -8)},
		},
		{
			name: "store over part of a push",
			code: []string{"51", "89 44 24 04", "59", ret},
			want: map[int]stackPoint{2: at(-8)},
		},
		{
			name: "stores to locals",
			code: []string{pushRBP, movRBPSP, sub32, "48 89 7d f8", "48 89 44 24 18", nop, leave, ret},
			want: map[int]stackPoint{5: framed(at(-40, rbp), -8), 7: at(0)},
		},
		{
			name: "compare reads a push",
			code: []string{pushRBX, "48 39 1c 24", popRBX, ret},
			want: map[int]stackPoint{2: at(-8, rbx)},
		},
		{
			name: "xchg with memory stores",
			code: []string{pushRBX, "48 87 04 24", ret},
			want: map[int]stackPoint{2: at(-8)},
		},
		{
			name: "pop to memory stores",
			code: []string{pushRBX, "50", "8f 04 24", ret},
			want: map[int]stackPoint{3: at(-8)},
		},
		{
			name: "bit store with a register offset",
			code: []string{pushRBX, "48 83 ec 20", "48 0f ab 04 24", ret},
			want: map[int]stackPoint{3: at(-40)},
		},
		{
			name: "VEX load from a push",
			code: []string{pushRBP, movRBPSP, "c5 fb 10 45 00 ; vmovsd xmm0,QWORD PTR [rbp+0x0]", ret},
			want: map[int]stackPoint{3: framed(at(-8, rbp0), -8)},
		},
		{
			name: "VEX store below the pushes",
			code: []string{pushRBP, movRBPSP, "c5 fb 11 45 f8 ; vmovsd QWORD PTR [rbp-0x8],xmm0", "c5 fb 11 45 f8 ; vmovsd %xmm0,-0x8(%rbp)", "c5 fa 7f 45 f0 ; vmovdqu XMMWORD PTR [rbp-0x10],xmm0", ret},
			want: map[int]stackPoint{5: framed(at(-8, rbp0), -8)},
		},
		{
			name: "VEX store over a push in Intel syntax",
			code: []string{pushRBP, movRBPSP, "c5 fb 11 45 00 ; vmovsd QWORD PTR [rbp+0x0],xmm0", ret},
			want: map[int]stackPoint{3: framed(at(-8), -8)},
		},
		{
			name: "VEX store over a push in AT&T syntax",
			code: []string{pushRBP, movRBPSP, "c5 fb 11 45 00 ; vmovsd %xmm0,(%rbp)", ret},
			want: map[int]stackPoint{3: framed(at(-8), -8)},
		},
		{
			name: "VEX store of unknown size",
			code: []string{pushRBP, movRBPSP, "c4 e1 f8 91 4d f0 ; kmovq %k1,-0x10(%rbp)", ret},
			want: map[int]stackPoint{3: framed(at(-8), -8)},
		},
		{
			name: "AT&T vector stores below the pushes",
			code: []string{pushRBP, movRBPSP, "c5 fa 7f 45 f0 ; vmovdqu %xmm0,-0x10(%rbp)", "c5 fe 7f 45 e0 ; vmovdqu %ymm0,-0x20(%rbp)", "62 f1 fe 48 7f 45 ff ; vmovdqu64 %zmm0,-0x40(%rbp)", ret},
			want: map[int]stackPoint{5: framed(at(-8, rbp0), -8)},
		},
		{
			name: "AT&T ymm store that reaches a push",
			code: []string{pushRBP, movRBPSP, "c5 fe 7f 45 f0 ; vmovdqu %ymm0,-0x10(%rbp)", ret},
			want: map[int]stackPoint{3: framed(at(-8), -8)},
		},
		{
			name: "call to the next instruction",
			code: []string{"e8 00 00 00 00", popRBX, pushRBX, popRBX, ret},
			want: map[int]stackPoint{1: at(-8), 2: at(0), 3: at(-8, rbxDirty)},
		},
		{
			name: "enter",
			code: []string{"c8 20 00 00", nop, leave, ret},
			want: map[int]stackPoint{1: framed(at(-40, rbp), -8), 3: at(0)},
		},
		{
			name: "nested enter",
			code: []string{"c8 20 00 01", ret},
			want: map[int]stackPoint{1: {Popped: true}},
		},
		{
			name: "xchg writes its source",
			code: []string{"48 87 18", pushRBX, popRBX, ret},
			want: map[int]stackPoint{2: at(-8, rbxDirty)},
		},
		{
			name: "xadd writes its source",
			code: []string{"48 0f c1 d8", pushRBX, popRBX, ret},
			want: map[int]stackPoint{2: at(-8, rbxDirty)},
		},
		{
			name: "pop rsp",
			code: []string{pushRBX, "5c", ret},
			want: map[int]stackPoint{2: {Popped: true}},
		},
		{
			name:     "runs off the code",
			code:     []string{nop},
			want:     map[int]stackPoint{0: at(0)},
			indirect: true,
		},
		{name: "exit", code: []string{eax60, syscall, nop}, unreached: []int{2}},
		{name: "exit through rax", code: []string{"48 c7 c0 3c 00 00 00", syscall, nop}, unreached: []int{2}},
		{name: "exit through a 64-bit immediate", code: []string{"48 b8 3c 00 00 00 00 00 00 00", syscall, nop}, unreached: []int{2}},
		{name: "exit_group", code: []string{"b8 e7 00 00 00", syscall, nop}, unreached: []int{2}},
		{name: "exit through al", code: []string{"31 c0", "b0 3c", syscall, nop}, unreached: []int{3}},
		{name: "exit through al after a 64-bit xor", code: []string{"48 31 c0", "b0 3c", syscall, nop}, unreached: []int{3}},
		{name: "32-bit exit", code: []string{eax1, int80, nop}, unreached: []int{2}},
		{name: "32-bit exit_group", code: []string{"b8 fc 00 00 00", int80, nop}, unreached: []int{2}},
		{name: "exit after instructions that leave rax alone", code: []string{eax60, "85 c0", "48 31 ff", "50", "c5 fb 10 00 ; vmovsd xmm0,QWORD PTR [rax]", syscall, nop}, unreached: []int{6}},
		{name: "exit on both paths", code: []string{"74 07", eax60, "eb 05", eax60, syscall, nop}, unreached: []int{5}},
		{name: "different numbers on two paths", code: []string{"74 07", eax60, "eb 05", eax1, syscall, ret}, want: map[int]stackPoint{5: at(0)}},
		{name: "different numbers on two paths, the other way round", code: []string{"74 07", eax1, "eb 05", eax60, syscall, ret}, want: map[int]stackPoint{5: at(0)}},
		{name: "write system call", code: []string{eax1, syscall, ret}, want: map[int]stackPoint{2: at(0)}},
		{name: "exit number of the other interface", code: []string{eax60, int80, eax1, syscall, ret}, want: map[int]stackPoint{4: at(0)}},
		{name: "another interrupt", code: []string{eax1, "cd 03", ret}, want: map[int]stackPoint{2: at(0)}},
		{name: "al with the rest unknown", code: []string{"b0 3c", syscall, ret}, want: map[int]stackPoint{2: at(0)}},
		{name: "ah written after the exit number", code: []string{eax60, "b4 01", syscall, ret}, want: map[int]stackPoint{3: at(0)}},
		{name: "rax added to after the exit number", code: []string{eax60, "48 83 c0 01", syscall, ret}, want: map[int]stackPoint{3: at(0)}},
		{name: "rax multiplied after the exit number", code: []string{eax60, "48 f7 e1", syscall, ret}, want: map[int]stackPoint{3: at(0)}},
		{name: "rax loaded after the exit number", code: []string{eax60, "48 ad", syscall, ret}, want: map[int]stackPoint{3: at(0)}},
		{name: "rax exchanged after the exit number", code: []string{eax60, "48 87 c8", syscall, ret}, want: map[int]stackPoint{3: at(0)}},
		{name: "rax compared and exchanged after the exit number", code: []string{eax60, "0f b1 0f", syscall, ret}, want: map[int]stackPoint{3: at(0)}},
		{name: "cpuid after the exit number", code: []string{eax60, "0f a2", syscall, ret}, want: map[int]stackPoint{3: at(0)}},
		{name: "rax written by a call after the exit number", code: []string{eax60, call, syscall, ret}, want: map[int]stackPoint{3: at(0)}},
		{name: "rax written by a system call", code: []string{"31 c0", syscall, "b0 3c", syscall, ret}, want: map[int]stackPoint{4: at(0)}},
		{name: "rax written by VEX after the exit number", code: []string{eax60, "c5 f9 7e c0 ; vmovd eax,xmm0", syscall, ret}, want: map[int]stackPoint{3: at(0)}},
		{name: "ends after a 32-bit system call", code: []string{nop, int80}, want: map[int]stackPoint{1: at(0)}},
		{name: "ends after a system call", code: []string{nop, "0f 05"}, want: map[int]stackPoint{1: at(0)}},
		{
			name: "loop",
			code: []string{pushRBX, "ff c9", "75 fb", nop, ret}, // push rbx; dec ecx; jnz push
			want: map[int]stackPoint{0: lost(), 1: lost(), 3: lost()},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mem := map[uint64]DisasmLine{}
			addrs := layout(t, mem, stackTestEntry, tc.code...)
			got := analyzeMem(mem)
			assert.Equal(t, uint64(stackTestEntry), got.Entry)
			assert.Equal(t, tc.indirect, got.Indirect, "Indirect")
			for _, i := range tc.unreached {
				assert.NotContains(t, got.Points, addrs[i], "instruction %d", i)
			}
			for i, want := range tc.want {
				p, ok := got.Points[addrs[i]]
				require.True(t, ok, "instruction %d is not reached", i)
				if len(p.Pushes) == 0 {
					p.Pushes = nil
				}
				assert.Equal(t, want, p, "instruction %d", i)
			}
		})
	}
}

func TestAnalyzeStackLimits(t *testing.T) {
	t.Run("jump out is followed", func(t *testing.T) {
		mem := map[uint64]DisasmLine{}
		layout(t, mem, stackTestEntry, "53", "e9 fa 0f 00 00") // push rbx; jmp 0x2000
		layout(t, mem, 0x2000, "90")
		got := analyzeMem(mem)
		assert.Equal(t, int64(-8), got.Points[0x2000].RSP)
		assert.True(t, got.Points[0x2000].RSPKnown)
	})
	t.Run("jump past the window ends the path", func(t *testing.T) {
		mem := map[uint64]DisasmLine{}
		layout(t, mem, stackTestEntry, "e9 fb ff 00 00") // jmp 0x11000
		layout(t, mem, 0x11000, "90")
		got := analyzeMem(mem)
		assert.Len(t, got.Points, 1)
		assert.False(t, got.Indirect)
	})
	t.Run("instruction without bytes", func(t *testing.T) {
		mem := map[uint64]DisasmLine{}
		layout(t, mem, stackTestEntry, "90", "")
		got := analyzeMem(mem)
		assert.True(t, got.Indirect)
		assert.Len(t, got.Points, 1)
	})
	for name, insn := range map[string]string{
		"instruction limit": "90",
		"byte limit":        "66 2e 0f 1f 84 00 00 00 00 00", // 10-byte nop
	} {
		t.Run(name, func(t *testing.T) {
			mem := map[uint64]DisasmLine{}
			layout(t, mem, stackTestEntry, strings.Split(strings.Repeat(insn+",", 5000), ",")[:5000]...)
			got := analyzeMem(mem)
			assert.True(t, got.Indirect)
			assert.LessOrEqual(t, len(got.Points), stackWalkInsns)
			assert.NotEmpty(t, got.Points)
		})
	}
}
