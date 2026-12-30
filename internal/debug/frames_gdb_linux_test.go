package debug

import (
	"encoding/binary"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/pty"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const (
	framesExit = `    mov rdi, rax
    mov rax, 60
    syscall
`
	framesDamage = 0x4141414141414141
)

// frameSession is a program stopped in GDB. Its stops are named by comments.
type frameSession struct {
	t    *testing.T
	eng  *GDBEngine
	ch   <-chan Event
	src  string
	path string
}

// eachAssembler runs test with body, in the syntax that GAS and NASM share,
// built by both and stopped at its entry point. A line "@io64" includes the
// macros that Ayra bundles.
func eachAssembler(t *testing.T, body string, test func(t *testing.T, s *frameSession)) {
	t.Helper()
	for _, tc := range []struct {
		name    string
		backend toolchain.Backend
		src     string
	}{
		{"GAS", toolchain.GASBackend{}, ".intel_syntax noprefix\n.text\n.global _start\n" + strings.ReplaceAll(body, "@io64", `.include "io64.s"`)},
		{"NASM", toolchain.NASMBackend{}, "section .text\nglobal _start\n" + strings.NewReplacer("#", ";", "@io64", `%include "io64.inc"`).Replace(body)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.backend.Available() {
				t.Skipf("%s not available on PATH", tc.name)
			}
			eng := gdbEngine(t)
			br, err := tc.backend.Build(t.Context(), toolchain.BuildRequest{Source: tc.src})
			if br != nil {
				t.Cleanup(func() { _ = br.Cleanup() })
			}
			require.NoError(t, err)
			// What the program prints must not mix with GDB's answers.
			master, slave, err := pty.Open()
			require.NoError(t, err)
			t.Cleanup(func() {
				eng.Stop()
				_ = slave.Close()
				_ = master.Close()
			})
			ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, TTY: slave.Name()})
			ampleBudget(eng)
			test(t, &frameSession{t: t, eng: eng, ch: ch, src: tc.src, path: br.SourcePath})
		})
	}
}

// ampleBudget lets unwinding take its time on a slow machine. The session must
// be stopped.
func ampleBudget(eng *GDBEngine) { setBudget(eng, commandTimeout) }

func setBudget(eng *GDBEngine, d time.Duration) {
	s := eng.currentSession()
	s.gatherMu.Lock()
	s.frames.budget = d
	s.gatherMu.Unlock()
}

// line returns the line that ends with the comment name.
func (s *frameSession) line(name string) Breakpoint {
	s.t.Helper()
	for i, l := range strings.Split(s.src, "\n") {
		if strings.HasSuffix(l, "# "+name) || strings.HasSuffix(l, "; "+name) {
			return Breakpoint{File: s.path, Line: i + 1}
		}
	}
	require.FailNow(s.t, "no line named "+name)
	return Breakpoint{}
}

// to runs the program to the line named name.
func (s *frameSession) to(name string) Snapshot {
	s.t.Helper()
	bp := s.line(name)
	snap := stepWait(s.t, s.ch, func() error { return s.eng.RunToLocation(bp) })
	require.Equal(s.t, bp.Line, snap.Line, "stopped elsewhere: %s %s", snap.StopReason, snap.Signal)
	return snap
}

func noneOverwritten(t *testing.T, frames []CallFrame) {
	t.Helper()
	for _, f := range frames {
		assert.False(t, f.Overwritten, "%+v", f)
	}
}

func TestGDBFramesAfterContinue(t *testing.T) {
	eachAssembler(t, `_start:
    mov rdi, 3
    call factorial
`+framesExit+`factorial:
    push rbx
    mov rbx, rdi
    cmp rdi, 1
    jle base
    dec rdi
    call factorial
    imul rax, rbx
    pop rbx
    ret
base:
    mov rax, 1      # base
    pop rbx
    ret
`, func(t *testing.T, s *frameSession) {
		require.NoError(t, s.eng.SetBreakpoints([]Breakpoint{s.line("base")}))
		snap := stepWait(t, s.ch, s.eng.Continue)
		assert.Empty(t, snap.FramesReason)
		require.Equal(t, []string{"factorial", "factorial", "factorial", "_start"}, frameNames(snap.Frames))
		for i, f := range snap.Frames[:3] {
			require.Len(t, f.Slots, 2)
			assert.Equal(t, snap.RSP+uint64(i)*16, f.Low)
			assert.Equal(t, SlotSaved, f.Slots[0].Kind)
			assert.Equal(t, "rbx", f.Slots[0].Reg)
			assert.Equal(t, SlotReturn, f.Slots[1].Kind)
			assert.Equal(t, snap.Stack[2*i+1].Value, f.ReturnAddr)
			assert.False(t, f.Outermost)
		}
		start := snap.Frames[3]
		assert.True(t, start.Outermost)
		require.Len(t, start.Slots, 1)
		assert.Equal(t, SlotArgc, start.Slots[0].Kind)
		assert.Equal(t, uint64(1), start.Slots[0].Value)
		assert.Len(t, snap.Stack, StackPreviewSlots)
	})
}

func TestGDBFramesBelowLoopLabel(t *testing.T) {
	eachAssembler(t, `_start:
    call count
`+framesExit+`count:
    push rbp
    mov rbp, rsp
    sub rsp, 16
    mov rcx, 3
again:
    dec rcx         # loop
    jnz again
    leave
    ret
`, func(t *testing.T, s *frameSession) {
		snap := s.to("loop")
		assert.Empty(t, snap.FramesReason)
		require.Equal(t, []string{"count", "_start"}, frameNames(snap.Frames))
		var kinds []SlotKind
		for _, l := range snap.Frames[0].Slots {
			kinds = append(kinds, l.Kind)
		}
		assert.Equal(t, []SlotKind{SlotLocal, SlotLocal, SlotSaved, SlotReturn}, kinds)
	})
}

func TestGDBFramesThroughPointer(t *testing.T) {
	eachAssembler(t, `_start:
    lea rax, [f]
    call rax
`+framesExit+`f:
    push rbx
.again:
    mov rbx, 5      # inside
    pop rbx
    ret
`, func(t *testing.T, s *frameSession) {
		snap := s.to("inside")
		assert.Empty(t, snap.FramesReason)
		require.Equal(t, []string{"f", "_start"}, frameNames(snap.Frames))
		assert.Equal(t, "rbx", snap.Frames[0].Slots[0].Reg)
	})
}

// overflow is a function that writes over its return address.
const overflow = `_start:
    call f
` + framesExit + `f:
    push rbx
    sub rsp, 16
    nop             # before
    mov rax, 0x4141414141414141
    mov [rsp+16], rax
    mov [rsp+24], rax
    nop             # after
    nop             # later
    add rsp, 16
    pop rbx
    ret
`

func TestGDBFramesOverflow(t *testing.T) {
	eachAssembler(t, overflow, func(t *testing.T, s *frameSession) {
		before := s.to("before")
		require.Equal(t, []string{"f", "_start"}, frameNames(before.Frames), before.FramesReason)
		for _, stop := range []string{"after", "later"} { // the warning stays
			snap := s.to(stop)
			assert.Empty(t, snap.FramesReason)
			require.Equal(t, []string{"f", "_start"}, frameNames(snap.Frames))
			f := snap.Frames[0]
			assert.True(t, f.Overwritten)
			assert.Equal(t, before.Frames[0].ReturnAddr, f.ReturnAddr)
			assert.Equal(t, "_start+0x5", f.ReturnSym)
			assert.Equal(t, uint64(framesDamage), f.Found)
			assert.False(t, snap.Frames[1].Overwritten)
		}
		// The slots remembered are those from before the damage.
		sess := s.eng.currentSession()
		sess.gatherMu.Lock()
		defer sess.gatherMu.Unlock()
		assert.Equal(t, before.Frames[0].Slots, sess.frames.last[0].Slots)
	})
	t.Run("before the first stop", func(t *testing.T) {
		eachAssembler(t, overflow, func(t *testing.T, s *frameSession) {
			snap := s.to("after")
			assert.Empty(t, snap.Frames)
			assert.Equal(t, reasonNoCall, snap.FramesReason)
			assert.Len(t, snap.Stack, StackPreviewSlots)
		})
	})
}

func TestGDBFramesHelperOverwritesCaller(t *testing.T) {
	eachAssembler(t, `_start:
    call f
`+framesExit+`f:
    sub rsp, 8
    nop             # before
    call helper
    add rsp, 8
    ret
helper:
    mov rax, 0x4141414141414141
    mov [rsp+16], rax
    ret             # after
`, func(t *testing.T, s *frameSession) {
		before := s.to("before")
		snap := s.to("after")
		assert.Empty(t, snap.FramesReason)
		require.Equal(t, []string{"helper", "f", "_start"}, frameNames(snap.Frames))
		assert.False(t, snap.Frames[0].Overwritten)
		assert.True(t, snap.Frames[1].Overwritten)
		assert.Equal(t, before.Frames[0].ReturnAddr, snap.Frames[1].ReturnAddr)
	})
}

func TestGDBFramesTwoCallSites(t *testing.T) {
	eachAssembler(t, `_start:
    call f
    call g
    call f
`+framesExit+`f:
    push rbx
    nop             # f
    pop rbx
    ret
g:
    push rbx
    nop             # g
    pop rbx
    ret
`, func(t *testing.T, s *frameSession) {
		var rets []uint64
		for _, stop := range []string{"f", "g", "f"} {
			snap := s.to(stop)
			require.Equal(t, []string{stop, "_start"}, frameNames(snap.Frames), snap.FramesReason)
			noneOverwritten(t, snap.Frames)
			rets = append(rets, snap.Frames[0].ReturnAddr)
		}
		assert.NotEqual(t, rets[0], rets[2])
	})
}

func TestGDBFramesLargeFrame(t *testing.T) {
	eachAssembler(t, `_start:
    call medium
    call large
`+framesExit+`medium:
    sub rsp, 200
    nop             # medium
    add rsp, 200
    ret
large:
    sub rsp, 1024
    nop             # large
    add rsp, 1024
    ret
`, func(t *testing.T, s *frameSession) {
		snap := s.to("medium")
		require.Equal(t, []string{"medium", "_start"}, frameNames(snap.Frames), snap.FramesReason)
		require.Len(t, snap.Stack, 27, "up to argc")
		for i, slot := range snap.Stack {
			assert.Equal(t, i*8, slot.Offset)
			assert.Equal(t, snap.RSP+uint64(i)*8, slot.Address)
			if i >= StackPreviewSlots {
				assert.Empty(t, slot.Chain)
			}
		}
		assert.Equal(t, snap.Frames[0].ReturnAddr, snap.Stack[25].Value)
		assert.True(t, strings.HasPrefix(snap.Stack[25].Symbol, "_start+"), snap.Stack[25].Symbol)
		assert.Equal(t, "code", snap.Stack[25].Class)

		snap = s.to("large")
		require.Equal(t, []string{"large", "_start"}, frameNames(snap.Frames), snap.FramesReason)
		assert.Equal(t, snap.RSP+1024, snap.Frames[0].ReturnSlot)
		assert.Len(t, snap.Frames[0].Slots, maxFrameSlots)
		assert.Len(t, snap.Stack, maxFrameSlots)
	})
}

func TestGDBFramesArgcPopped(t *testing.T) {
	eachAssembler(t, `_start:
    pop rdi
    nop             # popped
    push 60
    nop             # pushed
    pop rax
    syscall
`, func(t *testing.T, s *frameSession) {
		snap := s.to("popped")
		require.Equal(t, []string{"_start"}, frameNames(snap.Frames), snap.FramesReason)
		assert.Empty(t, snap.Frames[0].Slots)
		assert.Less(t, snap.Frames[0].ReturnSlot, snap.RSP)
		assert.Len(t, snap.Stack, StackPreviewSlots)

		snap = s.to("pushed")
		require.Equal(t, []string{"_start"}, frameNames(snap.Frames), snap.FramesReason)
		require.Len(t, snap.Frames[0].Slots, 1)
		assert.Equal(t, SlotUnknown, snap.Frames[0].Slots[0].Kind)
	})
}

func TestGDBFramesPIE(t *testing.T) {
	bin, _ := ldFixture(t, `.intel_syntax noprefix
.global _start
_start:
    call f
    lea rax, [rip+f]
    call rax
    mov eax, 60
    syscall
f:
    push rbx
inside:
    nop
    pop rbx
    ret
`, "-pie", "--no-dynamic-linker")
	eng := gdbEngine(t)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: bin})
	ampleBudget(eng)
	inside, ok := eng.currentSession().syms.lookup("inside")
	require.True(t, ok)
	for range 2 {
		snap := stepWait(t, ch, func() error { return eng.RunToAddress(inside) })
		require.NotZero(t, snap.LoadBias)
		assert.Empty(t, snap.FramesReason)
		assert.Equal(t, []string{"f", "_start"}, frameNames(snap.Frames))
		noneOverwritten(t, snap.Frames)
	}
}

func TestGDBFramesStripped(t *testing.T) {
	bin, _ := ldFixture(t, strippedTargetSrc, "-s")
	_, snap := startSession(t, gdbEngine(t), LaunchSpec{BinaryPath: bin})
	assert.Empty(t, snap.Frames)
	assert.Equal(t, reasonNoSyms, snap.FramesReason)
	assert.Len(t, snap.Stack, StackPreviewSlots)
}

func TestGDBFramesEditedReturnAddress(t *testing.T) {
	eachAssembler(t, overflow, func(t *testing.T, s *frameSession) {
		before := s.to("before")
		require.Equal(t, []string{"f", "_start"}, frameNames(before.Frames), before.FramesReason)
		f := before.Frames[0]
		for _, tc := range []struct {
			value   uint64
			damaged bool
		}{{framesDamage, true}, {f.ReturnAddr, false}} {
			snap := stepWait(t, s.ch, func() error {
				return s.eng.WriteMemory(f.ReturnSlot, binary.LittleEndian.AppendUint64(nil, tc.value))
			})
			require.Equal(t, []string{"f", "_start"}, frameNames(snap.Frames), snap.FramesReason)
			assert.Equal(t, tc.damaged, snap.Frames[0].Overwritten)
			assert.Equal(t, f.ReturnAddr, snap.Frames[0].ReturnAddr)
			assert.Equal(t, tc.value, snap.Frames[0].Found)
		}
	})
}

func TestGDBFramesForgottenAfterSetNext(t *testing.T) {
	for _, tc := range []struct {
		name string
		move func(s *frameSession, addr uint64) error
	}{
		{"SetNextInstruction", func(s *frameSession, addr uint64) error { return s.eng.SetNextInstruction(addr) }},
		{"console", func(s *frameSession, _ uint64) error { return s.eng.EvalConsole("set $pc = $pc + 1") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachAssembler(t, overflow, func(t *testing.T, s *frameSession) {
				s.to("before")
				after := s.to("after")
				require.True(t, after.Frames[0].Overwritten)
				snap := stepWait(t, s.ch, func() error { return tc.move(s, after.RIP+1) }) // over the nop
				require.Equal(t, after.RIP+1, snap.RIP)
				assert.Empty(t, snap.Frames)
				assert.Equal(t, reasonNoCall, snap.FramesReason)
			})
		})
	}
}

func TestGDBFramesForgottenOnNewRun(t *testing.T) {
	eachAssembler(t, overflow, func(t *testing.T, s *frameSession) {
		s.to("before")
		require.True(t, s.to("after").Frames[0].Overwritten)
		after := s.line("after")
		require.NoError(t, s.eng.SetBreakpoints([]Breakpoint{after}))
		snap := stepWait(t, s.ch, func() error { return s.eng.EvalConsole("run") })
		require.Equal(t, after.Line, snap.Line)
		assert.Empty(t, snap.Frames)
		assert.Equal(t, reasonNoCall, snap.FramesReason)
	})
}

func TestGDBFramesForgottenOnReverse(t *testing.T) {
	eachAssembler(t, overflow, func(t *testing.T, s *frameSession) {
		s.to("before")
		require.True(t, s.to("after").Frames[0].Overwritten)
		stepWait(t, s.ch, func() error { return s.eng.SetRecording(true) })
		require.True(t, stepWait(t, s.ch, s.eng.StepInstruction).Frames[0].Overwritten)
		snap := stepWait(t, s.ch, s.eng.ReverseStepInstruction)
		assert.Empty(t, snap.Frames)
		assert.Equal(t, reasonNoCall, snap.FramesReason)
	})
}

// A stop is reported in full when there is no time to unwind.
func TestGDBFramesOutOfTime(t *testing.T) {
	eachAssembler(t, overflow, func(t *testing.T, s *frameSession) {
		setBudget(s.eng, 0)
		snap := s.to("before")
		assert.Empty(t, snap.Frames)
		assert.Equal(t, reasonTime, snap.FramesReason)
		assert.Len(t, snap.Stack, StackPreviewSlots)

		// Nothing half-read was kept.
		ampleBudget(s.eng)
		snap = stepWait(t, s.ch, s.eng.StepInstruction)
		assert.Equal(t, []string{"f", "_start"}, frameNames(snap.Frames), snap.FramesReason)
	})
}

// A stop without the time to unwind does not end a warning.
func TestGDBFramesKeptWhenOutOfTime(t *testing.T) {
	eachAssembler(t, overflow, func(t *testing.T, s *frameSession) {
		s.to("before")
		before := s.to("after")
		require.True(t, before.Frames[0].Overwritten)
		setBudget(s.eng, 0)
		require.Equal(t, reasonTime, s.to("later").FramesReason)
		ampleBudget(s.eng)
		snap := stepWait(t, s.ch, s.eng.StepInstruction)
		require.Equal(t, []string{"f", "_start"}, frameNames(snap.Frames), snap.FramesReason)
		assert.True(t, snap.Frames[0].Overwritten)
		assert.Equal(t, before.Frames[0].ReturnAddr, snap.Frames[0].ReturnAddr)
	})
}

// The frames kept over a stop without any must not turn a new call into damage.
func TestGDBFramesNewCallAfterNoFrames(t *testing.T) {
	eachAssembler(t, `
    nop             # outside
    ret
_start:
    call f
    call f
    jmp _start-2
f:
    push rbx
    nop             # f
    call _start-2
    pop rbx
    ret
`, func(t *testing.T, s *frameSession) {
		first := s.to("f")
		require.Equal(t, []string{"f", "_start"}, frameNames(first.Frames), first.FramesReason)
		require.Equal(t, reasonNoSyms, s.to("outside").FramesReason)
		snap := s.to("f")
		require.Equal(t, []string{"f", "_start"}, frameNames(snap.Frames), snap.FramesReason)
		noneOverwritten(t, snap.Frames)
		assert.Equal(t, first.Frames[0].ReturnSlot, snap.Frames[0].ReturnSlot)
		assert.NotEqual(t, first.Frames[0].ReturnAddr, snap.Frames[0].ReturnAddr)

		sess := s.eng.currentSession()
		for _, kept := range [][]string{{"f", "_start"}, {"_start"}} { // called by f, then after it returned
			require.Empty(t, s.to("outside").Frames)
			sess.gatherMu.Lock()
			assert.Equal(t, kept, frameNames(sess.frames.last))
			sess.gatherMu.Unlock()
		}
	})
}

// record goto can lead to an earlier pass of the same instruction.
func TestGDBFramesForgottenOnRecordGoto(t *testing.T) {
	eachAssembler(t, `_start:
    call f
`+framesExit+`f:
    mov rax, [rsp]
    mov rdx, 0x4141414141414141
    mov [rsp], rdx
    mov rcx, 2
again:
    nop             # top
    mov [rsp], rax
    dec rcx
    jnz again
    ret
`, func(t *testing.T, s *frameSession) {
		first := s.to("top")
		require.Empty(t, first.Frames)
		stepWait(t, s.ch, func() error { return s.eng.SetRecording(true) })
		second := s.to("top")
		require.Equal(t, []string{"f", "_start"}, frameNames(second.Frames), second.FramesReason)
		snap := stepWait(t, s.ch, func() error { return s.eng.EvalConsole("record goto begin") })
		require.Equal(t, second.RIP, snap.RIP)
		require.Equal(t, uint64(framesDamage), snap.Stack[0].Value)
		assert.Empty(t, snap.Frames)
		assert.Equal(t, reasonNoCall, snap.FramesReason)
	})
}

// The routines of the bundled macros jump down to an end that they share.
func TestGDBFramesInPrintDec(t *testing.T) {
	eachAssembler(t, `@io64
_start:
    call show
`+framesExit+`show:
    push rbx
    mov rbx, 42
    PRINT_DEC rbx
    pop rbx
    ret
`, func(t *testing.T, s *frameSession) {
		restore, ok := s.eng.currentSession().syms.lookup("__ayra_restore")
		require.True(t, ok)
		snap := stepWait(t, s.ch, func() error { return s.eng.RunToAddress(restore) })
		for steps := 0; !strings.HasPrefix(snap.CurrentInsn, "ret"); steps++ {
			require.Less(t, steps, 40)
			require.Equal(t, []string{"__ayra_print_dec", "show", "_start"}, frameNames(snap.Frames), "%s: %s", snap.CurrentInsn, snap.FramesReason)
			noneOverwritten(t, snap.Frames)
			snap = stepWait(t, s.ch, s.eng.StepInstruction)
		}
	})
}

// check may leave through the exit that _start uses too. Its return address is
// still there when _start gets to the exit by itself.
func TestGDBFramesLeftoverReturn(t *testing.T) {
	start := func(first string) string {
		return `_start:
    mov rdi, [rsp]
` + first + `
    call check
    sub rsp, 16
    jmp fail
`
	}
	const fail = `fail:
    mov rdi, 1      # fail
    mov rax, 60
    syscall
`
	const check = `check:
    push rbx
    mov rbx, rdi
    cmp rbx, 100
    ja fail
    pop rbx
    ret
`
	for name, body := range map[string]string{
		"check last":          start("") + fail + check,
		"check first":         check + start("") + fail,
		"_start last":         check + fail + start(""),
		"_start aligns stack": start("    and rsp, -16") + fail + check,
	} {
		t.Run(name, func(t *testing.T) {
			eachAssembler(t, body, func(t *testing.T, s *frameSession) {
				snap := s.to("fail")
				assert.Empty(t, snap.Frames)
				assert.Equal(t, reasonNoEffect, snap.FramesReason)
			})
		})
	}
}

// The code before work seems to run on into it, because nothing says that quit
// does not return.
func TestGDBFramesAfterExitHelper(t *testing.T) {
	const rest = `    and rsp, -16
    call work
    call quit
work:
    push rbx
    mov rbx, 5      # work
    pop rbx
    ret
quit:
    xor edi, edi
    mov eax, 60
    syscall
`
	for _, tc := range []struct {
		name, body string
		frames     []string
	}{
		{"_start aligns stack", "_start:\n" + rest, []string{"work"}},
		{"_start keeps rsp in rbp", "_start:\n    mov rbp, rsp\n" + rest, []string{"work", "_start"}},
		{"function keeps rsp in rbp", "_start:\n    call f\n    call quit\nf:\n    push rbp\n    mov rbp, rsp\n" + rest, []string{"work", "f", "_start"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachAssembler(t, tc.body, func(t *testing.T, s *frameSession) {
				assert.Equal(t, tc.frames, frameNames(s.to("work").Frames))
			})
		})
	}
}

// GDB can answer with every source line between two instructions, and an answer
// over miMaxLine ends the session. Unwinding does not need the lines.
func TestGDBFramesFarApartLines(t *testing.T) {
	eng, br := gdbFixture(t, ".text\nf:\n    nop\n"+strings.Repeat("\n", 40000)+"    ret\n.global _start\n_start:\n    call f\n    nop\n")
	ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	require.NotZero(t, snap.RIP)
	ampleBudget(eng)
	snap = stepWait(t, ch, func() error { return eng.EvalConsole("info registers rip") })
	assert.Equal(t, []string{"_start"}, frameNames(snap.Frames), snap.FramesReason)
}

// TestFramesInLibcMain has no GDB in its name because it needs gcc, which the
// GDB version matrix does not have.
func TestFramesInLibcMain(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("gcc not available on PATH")
	}
	for id, backend := range map[string]toolchain.Backend{
		"gas-main": toolchain.GASBackend{}, "nasm-main": toolchain.NASMBackend{},
	} {
		t.Run(id, func(t *testing.T) {
			if !backend.Available() {
				t.Skip("assembler not available on PATH")
			}
			eng := gdbEngine(t)
			tpl, ok := toolchain.TemplateByID(id)
			require.True(t, ok)
			br, err := backend.Build(t.Context(), toolchain.BuildRequest{Source: tpl.Source, LinkLibc: true})
			if br != nil {
				t.Cleanup(func() { _ = br.Cleanup() })
			}
			require.NoError(t, err)
			ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, StopAtMain: true})
			ampleBudget(eng)
			snap := stepWait(t, ch, eng.StepInstruction)
			assert.Empty(t, snap.FramesReason)
			require.Equal(t, []string{"main"}, frameNames(snap.Frames))
			assert.False(t, snap.Frames[0].Outermost)

			require.NoError(t, eng.EvalConsole("tbreak puts"))
			waitEvent(t, ch, EventStopped, 5*time.Second)
			snap = stepWait(t, ch, eng.Continue)
			assert.Empty(t, snap.Frames)
			assert.Equal(t, reasonNoSyms, snap.FramesReason)
			assert.Len(t, snap.Stack, StackPreviewSlots)
		})
	}
}
