package debug

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// guardSlot guards the return address of f, or the register reg that it saved.
func guardSlot(t *testing.T, eng *GDBEngine, f CallFrame, reg string) StackGuard {
	t.Helper()
	g := StackGuard{Slot: f.ReturnSlot, Entry: f.Entry, ReturnSlot: f.ReturnSlot, Func: f.Func, What: "return address"}
	if reg != "" {
		g.Slot, g.What = 0, "saved "+reg
		for _, l := range f.Slots {
			if l.Kind == SlotSaved && l.Reg == reg {
				g.Slot = l.Addr
			}
		}
		require.NotZero(t, g.Slot, "%s is not saved in %+v", reg, f.Slots)
	}
	wp, err := eng.AddWatchpoint(WatchpointSpec{Guard: g})
	require.NoError(t, err)
	require.Equal(t, g, wp.Spec.Guard)
	return g
}

// guardAt runs to the line stop and guards a slot of the innermost frame.
func (s *frameSession) guardAt(stop, reg string) (Snapshot, StackGuard) {
	s.t.Helper()
	snap := s.to(stop)
	require.NotEmpty(s.t, snap.Frames, snap.FramesReason)
	return snap, guardSlot(s.t, s.eng, snap.Frames[0], reg)
}

// hit continues to a stop that names the line writer.
func (s *frameSession) hit(writer string) (Snapshot, GuardHit) {
	s.t.Helper()
	snap := stepWait(s.t, s.ch, s.eng.Continue)
	require.NotNil(s.t, snap.GuardHit, "%s at line %d: %+v %s", snap.StopReason, snap.Line, snap.Frames, snap.FramesReason)
	assert.Equal(s.t, "watchpoint-trigger", snap.StopReason)
	assert.Empty(s.t, snap.GuardsReleased)
	assert.False(s.t, snap.GuardHit.Unproven)
	assert.False(s.t, snap.GuardHit.FromLastStop)
	assert.Equal(s.t, s.line(writer).Line, snap.GuardHit.Line)
	assert.Equal(s.t, s.path, snap.GuardHit.File)
	return snap, *snap.GuardHit
}

// guarded writes over its saved rbx and then over its return address, each time
// just before a label.
const guarded = `_start:
    call f
` + framesExit + `f:
    push rbx
    sub rsp, 16
    lea rdi, [rsp+16]
    nop             # before
    mov rax, 0x4141414141414141
    mov [rdi], rax  # saved
one:
    mov [rdi+8], rax # return
two:
    nop             # after
    nop
    add rsp, 16
    pop rbx
    ret
`

func TestGDBGuardStopsAtWriter(t *testing.T) {
	eachAssembler(t, guarded, func(t *testing.T, s *frameSession) {
		before, saved := s.guardAt("before", "rbx")
		ret := guardSlot(t, s.eng, before.Frames[0], "")

		_, hit := s.hit("saved")
		assert.Equal(t, saved, hit.Guard)
		assert.Contains(t, hit.Insn, "mov")
		assert.Contains(t, hit.Insn, "rdi")
		assert.Zero(t, hit.Old)
		assert.Empty(t, hit.OldText)
		assert.Equal(t, uint64(framesDamage), hit.New)

		snap, hit := s.hit("return")
		assert.Equal(t, ret, hit.Guard)
		assert.Contains(t, hit.Insn, "mov")
		assert.Equal(t, before.Frames[0].ReturnAddr, hit.Old)
		assert.Equal(t, "_start+0x5", hit.OldText)
		assert.Equal(t, uint64(framesDamage), hit.New)

		// The same stop, published again, still says so.
		again := stepWait(t, s.ch, func() error { return s.eng.WriteRegister("rcx", 1) })
		assert.Equal(t, snap.GuardHit, again.GuardHit)
		assert.Nil(t, stepWait(t, s.ch, func() error { return s.eng.SetNextInstruction(snap.RIP + 1) }).GuardHit)
		assert.Nil(t, stepWait(t, s.ch, s.eng.StepInstruction).GuardHit)
	})
}

// The new value can look like the return address of another call, and the writer
// can be in a function that the guarded one called.
func TestGDBGuardOnCaller(t *testing.T) {
	eachAssembler(t, `_start:
    lea rbx, [helper]
    call f
`+framesExit+`f:
    sub rsp, 8
    nop             # before
    call rbx
other:
    add rsp, 8
    ret
helper:
    lea rax, [other]
    mov [rsp+16], rax # writer
    nop
    ret
`, func(t *testing.T, s *frameSession) {
		before, g := s.guardAt("before", "")
		_, hit := s.hit("writer")
		assert.Equal(t, g, hit.Guard)
		assert.Contains(t, hit.Insn, "mov")
		assert.Equal(t, before.Frames[0].ReturnAddr, hit.Old)
	})
}

func TestGDBGuardRepeatedStore(t *testing.T) {
	for name, tc := range map[string]struct {
		count int // qwords, of which the third is the return address
		prev  string
		named bool
	}{
		"running":  {8, "mov eax, 5", true},
		"finished": {3, "mov eax, 5", true},
		// The instruction before a rep that is still running can write too.
		"either": {8, "mov [rsp], rax", false},
		// rdi is where the rep would be had it stored to the slot.
		"undecoded": {8, "add rdi, 24\n    vmovdqu [rsp+16], ymm0", false},
	} {
		t.Run(name, func(t *testing.T) {
			eachAssembler(t, fmt.Sprintf(`_start:
    sub rsp, 256
    call f
    add rsp, 256
`+framesExit+`f:
    sub rsp, 16
    nop             # before
    mov rdi, rsp
    mov ecx, %d
    %s
    rep stosq       # writer
    nop
    ret
`, tc.count, tc.prev), func(t *testing.T, s *frameSession) {
				before, g := s.guardAt("before", "")
				if tc.named {
					_, hit := s.hit("writer")
					assert.Contains(t, hit.Insn, "stos")
					assert.Equal(t, g, hit.Guard)
					return
				}
				hit := stepWait(t, s.ch, s.eng.Continue).GuardHit
				require.NotNil(t, hit)
				assert.Equal(t, GuardHit{Guard: g, Old: before.Frames[0].ReturnAddr, OldText: "_start+0xc", New: hit.New}, *hit)
			})
		})
	}
}

func TestGDBGuardIgnoresNextCall(t *testing.T) {
	eachAssembler(t, `_start:
    call f
    call g
`+framesExit+`f:
    nop             # f
    ret
g:
    nop             # g
    nop             # later
    ret
`, func(t *testing.T, s *frameSession) {
		_, g := s.guardAt("f", "")
		snap := s.to("g")
		assert.Nil(t, snap.GuardHit)
		assert.Equal(t, []StackGuard{g}, snap.GuardsReleased)
		assert.Empty(t, s.eng.Watchpoints())
		assert.Empty(t, s.to("later").GuardsReleased)
	})
}

func TestGDBGuardReleasedInDeeperFrame(t *testing.T) {
	eachAssembler(t, `_start:
    call outer
    call big
`+framesExit+`outer:
    call f
    ret
f:
    nop             # f
    ret
big:
    sub rsp, 32
    mov rax, 7
    mov [rsp+24], rax # writer
    nop             # later
    add rsp, 32
    ret
`, func(t *testing.T, s *frameSession) {
		_, g := s.guardAt("f", "")
		snap := stepWait(t, s.ch, s.eng.Continue)
		assert.Equal(t, "watchpoint-trigger", snap.StopReason)
		assert.Equal(t, s.line("later").Line, snap.Line)
		assert.Nil(t, snap.GuardHit)
		assert.Equal(t, []StackGuard{g}, snap.GuardsReleased)
		assert.Empty(t, s.eng.Watchpoints())
	})
}

func TestGDBGuardMissesKernelWrite(t *testing.T) {
	eachAssembler(t, `_start:
    call f
`+framesExit+`f:
    sub rsp, 16
    nop             # before
    mov rax, 0x0068732f6e69622f
    mov [rsp], rax  # "/bin/sh"
    mov rdi, rsp
    xor esi, esi
    mov eax, 2
    syscall
    mov rdi, rax
    lea rsi, [rsp+16]
    mov edx, 8
    xor eax, eax
    syscall
    nop             # after
    ret
`, func(t *testing.T, s *frameSession) {
		_, g := s.guardAt("before", "")
		snap := s.to("after")
		assert.Nil(t, snap.GuardHit)
		assert.Empty(t, snap.GuardsReleased)
		require.NotEmpty(t, snap.Frames, snap.FramesReason)
		assert.True(t, snap.Frames[0].Overwritten)
		assert.Equal(t, uint32(0x464c457f), uint32(snap.Frames[0].Found), "the start of an ELF file")
		require.Len(t, s.eng.Watchpoints(), 1)
		assert.Equal(t, g, s.eng.Watchpoints()[0].Spec.Guard)
	})
}

// GDB notices what the kernel wrote only at the next store of the program, which
// then seems to have changed all of the slot.
func TestGDBGuardAfterKernelWrite(t *testing.T) {
	eachAssembler(t, `_start:
    call f
`+framesExit+`f:
    sub rsp, 16
    nop             # before
    mov rax, 0x0068732f6e69622f
    mov [rsp], rax  # "/bin/sh"
    mov rdi, rsp
    xor esi, esi
    mov eax, 2
    syscall
    mov rdi, rax
    mov rsi, rsp
    mov edx, 23
    xor eax, eax
    syscall
    mov rcx, rsp
    xor edx, edx
    mov [rcx+rax], dl
    nop
    ret
`, func(t *testing.T, s *frameSession) {
		before, g := s.guardAt("before", "")
		snap := stepWait(t, s.ch, s.eng.Continue)
		require.Equal(t, "watchpoint-trigger", snap.StopReason)
		require.NotNil(t, snap.GuardHit)
		assert.Equal(t, GuardHit{Guard: g, Old: before.Frames[0].ReturnAddr, OldText: "_start+0x5", New: snap.Stack[2].Value}, *snap.GuardHit)
	})
}

// The stop record names only the breakpoint that was set first.
func TestGDBGuardAtBreakpoint(t *testing.T) {
	eachAssembler(t, guarded, func(t *testing.T, s *frameSession) {
		require.NoError(t, s.eng.SetBreakpoints([]Breakpoint{s.line("after")}))
		before, g := s.guardAt("before", "")
		snap := stepWait(t, s.ch, s.eng.Continue)
		require.Equal(t, "breakpoint-hit", snap.StopReason)
		require.NotNil(t, snap.GuardHit)
		assert.Contains(t, snap.GuardHit.Insn, "mov")
		assert.Equal(t, GuardHit{
			Guard: g, Insn: snap.GuardHit.Insn, File: s.path, Line: s.line("return").Line,
			Old: before.Frames[0].ReturnAddr, OldText: "_start+0x5", New: framesDamage, FromLastStop: true,
		}, *snap.GuardHit)
		assert.Nil(t, stepWait(t, s.ch, s.eng.StepInstruction).GuardHit)
	})
}

func TestGDBGuardAtBreakpointInLoop(t *testing.T) {
	eachAssembler(t, `_start:
    call f
`+framesExit+`f:
    sub rsp, 16
    nop             # before
    mov eax, 0x41
    mov ecx, 14
next:
    mov [rsp+rcx], al # writer
    inc rcx         # inc
    cmp rcx, 19
    jne next
    add rsp, 16
    ret
`, func(t *testing.T, s *frameSession) {
		require.NoError(t, s.eng.SetBreakpoints([]Breakpoint{s.line("inc")}))
		before, _ := s.guardAt("before", "")
		value := before.Frames[0].ReturnAddr
		for i := range 5 {
			snap := stepWait(t, s.ch, s.eng.Continue)
			require.Equal(t, s.line("inc").Line, snap.Line)
			if i < 2 { // still in the buffer
				require.Nil(t, snap.GuardHit)
				continue
			}
			require.NotNil(t, snap.GuardHit, "byte %d", i-2)
			assert.Equal(t, s.line("writer").Line, snap.GuardHit.Line)
			assert.Equal(t, value, snap.GuardHit.Old)
			shift := 8 * (i - 2)
			value = value&^(0xff<<shift) | 0x41<<shift
			assert.Equal(t, value, snap.GuardHit.New)
			assert.True(t, snap.GuardHit.FromLastStop)
		}
	})
}

// The last stop can have been in an earlier call.
func TestGDBGuardSecondCall(t *testing.T) {
	eachAssembler(t, `_start:
    mov edx, 8
    call f
    mov edx, 16
    call f
`+framesExit+`f:
    sub rsp, 16
    mov rax, 0x4141414141414141
    mov [rsp+rdx], rax # writer
    nop             # stored
    add rsp, 16
    ret
`, func(t *testing.T, s *frameSession) {
		require.NoError(t, s.eng.SetBreakpoints([]Breakpoint{s.line("stored")}))
		first := stepWait(t, s.ch, s.eng.Continue)
		require.NotEmpty(t, first.Frames, first.FramesReason)
		g := guardSlot(t, s.eng, first.Frames[0], "")
		snap := stepWait(t, s.ch, s.eng.Continue)
		require.NotNil(t, snap.GuardHit)
		assert.Contains(t, snap.GuardHit.Insn, "mov")
		assert.Equal(t, GuardHit{
			Guard: g, Insn: snap.GuardHit.Insn, File: s.path, Line: s.line("writer").Line,
			Old: first.Frames[0].ReturnAddr, OldText: "_start+0xa", New: framesDamage, FromLastStop: true,
		}, *snap.GuardHit)
	})
}

// In the second call the kernel puts the last byte of the first call's return
// address into the slot, so only the byte that the program stores seems to differ.
// The walk of f does not always get to those system calls.
func TestGDBGuardStaleValueHidesKernelWrite(t *testing.T) {
	const kernel = `    mov [rsp+16], r12
    mov rdi, rsp
    mov eax, 22     # pipe
    syscall
    mov edi, [rsp+4]
    lea rsi, [rsp+16]
    mov edx, 1
    mov eax, 1
    syscall
    mov edi, [rsp]
    lea rsi, [rsp+24]
    mov edx, 1
    xor eax, eax
    syscall
`
	const elsewhere = "part:\n" + kernel + "    jmp back\n"
	for name, tc := range map[string]struct{ write, after string }{
		"in f":         {kernel, ""},
		"far jump":     {"    jmp part\n", strings.Repeat("    mov rax, 0x4141414141414141\n", 2000) + elsewhere},
		"push and ret": {"    lea rax, [part]\n    push rax\n    ret\n", elsewhere},
	} {
		t.Run(name, func(t *testing.T) {
			eachAssembler(t, `_start:
    xor ebx, ebx
    call f
    mov ebx, 1
    call f
`+framesExit+`f:
    sub rsp, 24
    nop             # first
    test ebx, ebx
    jnz second
    mov r12, [rsp+24]
    jmp done
second:
    cmp ebx, 7
    je back
`+tc.write+`back:
    mov eax, 0x41
    mov [rsp+25], al
    nop             # stored
done:
    add rsp, 24
    ret
`+tc.after, func(t *testing.T, s *frameSession) {
				require.NoError(t, s.eng.SetBreakpoints([]Breakpoint{s.line("stored")}))
				first, g := s.guardAt("first", "")
				old := first.Frames[0].ReturnAddr
				snap := stepWait(t, s.ch, s.eng.Continue)
				require.Equal(t, s.line("stored").Line, snap.Line)
				require.NotNil(t, snap.GuardHit)
				assert.Equal(t, GuardHit{
					Guard: g, Old: old, OldText: "_start+0x7", New: old&^0xff00 | 0x4100, FromLastStop: true,
				}, *snap.GuardHit)
			})
		})
	}
}

// Between the store at the breakpoint and the last stop the slot changed once more,
// where the condition ignores it. So the store did not make New.
func TestGDBGuardBackwardPastUnseenWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		load string // what the store writes
		hit  bool
	}{
		"other value": {"mov rax, 0x4242424242424242", true},
		"same value":  {"mov rax, [rsp]", false}, // it changed nothing
	} {
		t.Run(name, func(t *testing.T) {
			eachAssembler(t, `_start:
    call f
`+framesExit+`f:
    `+tc.load+`
    mov rdi, rsp
    sub rsp, 16
    nop             # before
    mov [rdi], rax  # store
    add rsp, 16
    mov rdx, 0x4141414141414141
    mov [rsp], rdx
    sub rsp, 16
    nop             # after
    add rsp, 16
    ret
`, func(t *testing.T, s *frameSession) {
				before := s.to("before")
				stepWait(t, s.ch, func() error { return s.eng.SetRecording(true) })
				after := s.to("after")
				require.NotEmpty(t, after.Frames, after.FramesReason)
				require.NoError(t, s.eng.SetBreakpoints([]Breakpoint{s.line("store")}))
				g := guardSlot(t, s.eng, after.Frames[0], "")
				snap := stepWait(t, s.ch, s.eng.ReverseContinue)
				require.Equal(t, s.line("store").Line, snap.Line)
				require.Equal(t, []string{"f", "_start"}, frameNames(snap.Frames), snap.FramesReason)
				if !tc.hit {
					assert.Nil(t, snap.GuardHit)
					return
				}
				require.NotNil(t, snap.GuardHit)
				assert.Equal(t, GuardHit{
					Guard: g, Old: before.Frames[0].ReturnAddr, OldText: "_start+0x5", New: framesDamage, FromLastStop: true,
				}, *snap.GuardHit)
			})
		})
	}
}

// A new call of the same function changes the slot, which is no damage.
func TestGDBGuardCalledAgain(t *testing.T) {
	eachAssembler(t, `_start:
    call f
    call f
`+framesExit+`f:
    nop             # f
    ret
`, func(t *testing.T, s *frameSession) {
		require.NoError(t, s.eng.SetBreakpoints([]Breakpoint{s.line("f")}))
		first := stepWait(t, s.ch, s.eng.Continue)
		require.NotEmpty(t, first.Frames, first.FramesReason)
		guardSlot(t, s.eng, first.Frames[0], "")
		snap := stepWait(t, s.ch, s.eng.Continue)
		require.Equal(t, "breakpoint-hit", snap.StopReason)
		require.NotEqual(t, first.Stack[0].Value, snap.Stack[0].Value)
		assert.Nil(t, snap.GuardHit)
	})
}

func TestGDBGuardAtBreakpointBackward(t *testing.T) {
	eachAssembler(t, guarded, func(t *testing.T, s *frameSession) {
		before := s.to("before")
		stepWait(t, s.ch, func() error { return s.eng.SetRecording(true) })
		_, g := s.guardAt("after", "")
		// A guard set after its breakpoint, though the breakpoint was not reached yet.
		require.NoError(t, s.eng.RemoveWatchpoint(s.eng.Watchpoints()[0].ID))
		require.NoError(t, s.eng.SetBreakpoints([]Breakpoint{s.line("return")}))
		_, err := s.eng.AddWatchpoint(WatchpointSpec{Guard: g})
		require.NoError(t, err)
		snap := stepWait(t, s.ch, s.eng.ReverseContinue)
		require.Equal(t, s.line("return").Line, snap.Line)
		require.NotNil(t, snap.GuardHit, snap.StopReason)
		assert.True(t, snap.GuardHit.FromLastStop)
		assert.Equal(t, before.Frames[0].ReturnAddr, snap.GuardHit.Old)
		assert.Equal(t, uint64(framesDamage), snap.GuardHit.New)
		assert.Equal(t, s.line("return").Line, snap.GuardHit.Line)
	})
}

func TestGDBGuardLimit(t *testing.T) {
	eachAssembler(t, guarded, func(t *testing.T, s *frameSession) {
		snap := s.to("before")
		for i := range MaxHardwareWatchpoints {
			_, err := s.eng.AddWatchpoint(WatchpointSpec{Expr: fmt.Sprintf("0x%x", snap.RSP+uint64(i)*8), Width: 8})
			require.NoError(t, err)
		}
		f := snap.Frames[0]
		_, err := s.eng.AddWatchpoint(WatchpointSpec{Guard: StackGuard{Slot: f.ReturnSlot, Entry: f.Entry, ReturnSlot: f.ReturnSlot}})
		assert.ErrorIs(t, err, ErrWatchpointLimit)
	})
}

func TestGDBGuardBackward(t *testing.T) {
	eachAssembler(t, guarded, func(t *testing.T, s *frameSession) {
		before := s.to("before")
		stepWait(t, s.ch, func() error { return s.eng.SetRecording(true) })
		_, g := s.guardAt("after", "")
		stepWait(t, s.ch, s.eng.StepInstruction) // GDB reports the end of its log before a watchpoint there
		want := GuardHit{
			Guard: g, File: s.path, Line: s.line("return").Line,
			Old: before.Frames[0].ReturnAddr, OldText: "_start+0x5", New: framesDamage,
		}
		for i, run := range []func() error{s.eng.ReverseContinue, s.eng.Continue} {
			snap := stepWait(t, s.ch, run)
			require.NotNil(t, snap.GuardHit, "%s at line %d: %s", snap.StopReason, snap.Line, snap.FramesReason)
			assert.Equal(t, i == 0, snap.Backward)
			again := stepWait(t, s.ch, func() error { return s.eng.SetDisassemblyFlavor("intel") })
			assert.Equal(t, i == 0, again.Backward, "a refresh does not change the direction")
			assert.Contains(t, snap.GuardHit.Insn, "mov")
			want.Insn = snap.GuardHit.Insn
			assert.Equal(t, want, *snap.GuardHit)
		}
		// Without a recording a software watchpoint would be slow.
		stepWait(t, s.ch, func() error { return s.eng.SetRecording(false) })
		stepWait(t, s.ch, s.eng.StepInstruction)
		assert.True(t, isHardwareWatchpoint(s.eng.currentSession(), s.eng.Watchpoints()[0].GDBNum))
	})
}

// A saved register can be popped while its function still runs. What is written
// to its slot after that damages nothing.
func TestGDBGuardAfterPop(t *testing.T) {
	eachAssembler(t, `_start:
    call f
`+framesExit+`f:
    push rbx
    nop             # before
    pop rbx
    nop             # popped
    call big
    nop             # called
    ret
big:
    sub rsp, 16
    mov rax, 7
    mov [rsp+16], rax
    nop
    add rsp, 16
    ret
`, func(t *testing.T, s *frameSession) {
		_, g := s.guardAt("before", "rbx")
		snap := s.to("popped")
		assert.Greater(t, snap.RSP, g.Slot)
		assert.Empty(t, snap.GuardsReleased)
		// The slot now holds the return address of big.
		snap = stepWait(t, s.ch, s.eng.Continue)
		require.Equal(t, "watchpoint-trigger", snap.StopReason)
		assert.Nil(t, snap.GuardHit)
		assert.Empty(t, snap.GuardsReleased)
	})
}

// Missing frames say nothing about the guarded function.
func TestGDBGuardKeptWithoutFrames(t *testing.T) {
	eachAssembler(t, guarded, func(t *testing.T, s *frameSession) {
		_, g := s.guardAt("before", "")
		setBudget(s.eng, 0)
		snap := stepWait(t, s.ch, s.eng.StepInstruction)
		require.Equal(t, reasonTime, snap.FramesReason)
		assert.Empty(t, snap.GuardsReleased)
		snap = stepWait(t, s.ch, s.eng.Continue)
		require.Equal(t, "watchpoint-trigger", snap.StopReason)
		require.NotNil(t, snap.GuardHit)
		assert.True(t, snap.GuardHit.Unproven)
		assert.Equal(t, s.line("return").Line, snap.GuardHit.Line)
		assert.Empty(t, snap.GuardsReleased)
		require.Len(t, s.eng.Watchpoints(), 1)
		assert.Equal(t, g, s.eng.Watchpoints()[0].Spec.Guard)
	})
}

// Code ahead of every symbol has no frames, like that of a library.
func TestGDBGuardUnproven(t *testing.T) {
	eachAssembler(t, `
    mov [rdi], rax
    ret
_start:
    call f
`+framesExit+`f:
    sub rsp, 16
    nop             # before
    lea rdi, [rsp+16]
    mov rax, 0x4141414141414141
    call _start-4
    nop             # after
    add rsp, 16
    ret
`, func(t *testing.T, s *frameSession) {
		before, g := s.guardAt("before", "")
		ret := before.Frames[0].ReturnAddr
		snap := stepWait(t, s.ch, s.eng.Continue)
		require.Equal(t, "watchpoint-trigger", snap.StopReason)
		require.Equal(t, reasonNoSyms, snap.FramesReason)
		assert.Empty(t, snap.GuardsReleased)
		require.NotNil(t, snap.GuardHit)
		hit := *snap.GuardHit
		assert.Equal(t, GuardHit{
			Guard: g, Unproven: true, Insn: hit.Insn, File: hit.File, Line: hit.Line,
			Old: ret, OldText: "_start+0x5", New: framesDamage,
		}, hit)

		snap = s.to("after")
		require.Equal(t, []string{"f", "_start"}, frameNames(snap.Frames), snap.FramesReason)
		assert.True(t, snap.Frames[0].Overwritten)
		assert.Equal(t, ret, snap.Frames[0].ReturnAddr)
		assert.Equal(t, uint64(framesDamage), snap.Frames[0].Found)
	})
}

// GDB reports an ordinary watchpoint that fires at the same stop first.
func TestGDBGuardBesideWatchpoint(t *testing.T) {
	eachAssembler(t, guarded, func(t *testing.T, s *frameSession) {
		snap := s.to("before")
		f := snap.Frames[0]
		_, err := s.eng.AddWatchpoint(WatchpointSpec{Expr: fmt.Sprintf("0x%x", f.ReturnSlot), Width: 4})
		require.NoError(t, err)
		g := guardSlot(t, s.eng, f, "")
		_, hit := s.hit("return")
		assert.Equal(t, g, hit.Guard)
		assert.Equal(t, f.ReturnAddr, hit.Old)
		assert.Equal(t, uint64(framesDamage), hit.New)
	})
}

// The user can delete the watchpoint in the GDB console, or start again.
func TestGDBGuardOutlivesItsRun(t *testing.T) {
	eachAssembler(t, guarded, func(t *testing.T, s *frameSession) {
		_, g := s.guardAt("before", "")
		require.NoError(t, s.eng.SetBreakpoints([]Breakpoint{s.line("before")}))
		snap := stepWait(t, s.ch, func() error { return s.eng.EvalConsole("run") })
		require.Equal(t, s.line("before").Line, snap.Line)
		assert.Empty(t, snap.GuardsReleased, "the same call of f, in a new run")
		s.hit("return")

		num := s.eng.Watchpoints()[0].GDBNum
		stepWait(t, s.ch, func() error { return s.eng.EvalConsole("delete " + num) })
		assert.Empty(t, s.eng.Watchpoints())
		stepWait(t, s.ch, func() error { return s.eng.WriteRegister("rsp", g.Slot+8) })
		snap = stepWait(t, s.ch, s.eng.StepInstruction)
		assert.Empty(t, snap.GuardsReleased, "the user removed it")
	})
}
