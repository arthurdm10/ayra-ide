package panels

import (
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

const (
	greetingCard    = `<msg> [rodata] → "Hello, world!"…`
	greetingPreview = `"Hello, world!"…`
)

// pointerRegs is a stop at insn, whose RSI points at text and RDI at a number.
func pointerRegs(insn ...byte) debug.Snapshot {
	snap := debug.Snapshot{Line: 1, RIP: 0x401000, RSP: 0x7fffffffe000}
	for _, r := range placeholderRegEntries {
		snap.Registers = append(snap.Registers, debug.RegisterEntry{Name: r.Name, Value: 1})
	}
	rsi := &snap.Registers[4]
	rsi.Value, rsi.Symbol, rsi.Class = 0x402000, "msg", "rodata"
	rsi.Chain = []debug.TelescopeHop{{Address: 0x402000, Class: "rodata", Symbol: "msg", ASCII: "Hello, world!", Cut: true}}
	snap.Disasm = []debug.DisasmLine{{Address: 0x401000, Bytes: insn, Text: "insn"}}
	return snap
}

func writeCall() *debug.SyscallCall {
	return &debug.SyscallCall{Number: 1, Args: [6]uint64{1, 0x402000, 14}, Mem: [6][]byte{1: []byte("Hello, world!\nmore")}}
}

func (ts *testShell) hover(at image.Rectangle) {
	ts.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: center(at)})
	ts.settle()
}

func TestRegisterPreviewAndCard(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.w = 1920
	startStoppedWithRichSnap(t, ts, pointerRegs(0x90))
	ts.settle()
	require.Contains(t, labels(&ts.router), greetingPreview)
	assert.NotContains(t, labels(&ts.router), greetingCard)
	assert.True(t, slices.ContainsFunc(ts.router.AppendSemantics(nil), func(n input.SemanticNode) bool {
		return n.Desc.Description == greetingCard
	}), "the card is described to a screen reader")

	value := ts.lastBounds("0x0000000000402000")
	ts.hover(value)
	assert.Contains(t, labels(&ts.router), greetingCard)
	ts.hover(value.Add(image.Pt(0, 2*value.Dy()+20)))
	assert.NotContains(t, labels(&ts.router), greetingCard)

	// The keyboard opens the card too. A click does not leave it open.
	rsi := &ts.shell.regValRows[4]
	ts.focus(rsi)
	ts.settle()
	assert.Contains(t, labels(&ts.router), greetingCard)
	ts.focus(&ts.shell.regValRows[5])
	ts.settle()
	assert.NotContains(t, labels(&ts.router), greetingCard)
	ts.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: center(value)})
	ts.frame()
	ts.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: center(value)})
	ts.frame()
	ts.hover(image.Rect(0, 0, 2, 2))
	assert.NotContains(t, labels(&ts.router), greetingCard)
}

// A preview takes only the room that is left: the values stay as they are and a
// row keeps its height, whatever the size of the window.
func TestRegisterPreviewKeepsTheRows(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{1920, 1080, 1}, {1280, 800, 1}, {860, 540, 1}, {1280, 800, 1.5}, {1280, 800, 2.5}} {
		rows := func(explained bool) layout.Position {
			ts := memoryShell(t, tt.w, tt.h, tt.scale, func(snap *debug.Snapshot) {
				snap.Registers = pointerRegs().Registers
				for i := range snap.Registers {
					r := &snap.Registers[i]
					r.Name = placeholderRegEntries[i].Name
					r.Value, r.Changed, r.PrevValue = 0x402000+uint64(i), i%2 == 0, 0x7fffffffe000
					if r.Chain = nil; explained {
						r.Symbol, r.Class = strings.Repeat("long_symbol", 9), "data"
					} else {
						r.Symbol, r.Class = "", ""
					}
				}
			})
			return ts.shell.regList.Position
		}
		assert.Equal(t, rows(false), rows(true), "%dx%d@%v", tt.w, tt.h, tt.scale)
	}
}

func TestCallBanners(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.w = 1920
	show := func(change func(*debug.Snapshot), insn ...byte) []string {
		snap := pointerRegs(insn...)
		change(&snap)
		startStoppedWithRichSnap(t, ts, snap)
		waitUntilTrue(t, "the stop", func() bool {
			ts.frame()
			d := ts.ctrl.Snapshot().Debug
			return d.SyscallCall == snap.SyscallCall && (d.Syscall == nil) == (snap.Syscall == nil) && slices.Equal(d.Disasm[0].Bytes, insn)
		})
		ts.settle()
		return labels(&ts.router)
	}
	write := []string{"write (1)", "rdi fd=1 (stdout)", `rsi buf=0x402000 "Hello, world!\n"`, "rdx count=14"}

	got := show(func(d *debug.Snapshot) { d.SyscallCall = writeCall() }, 0x0f, 0x05)
	assert.Subset(t, got, append([]string{"SYSCALL"}, write...), "without a catchpoint")

	got = show(func(d *debug.Snapshot) {
		d.SyscallCall = writeCall()
		d.Syscall = &debug.SyscallEvent{Phase: "entry", Number: 1, Name: "write", Args: d.SyscallCall.Args}
	}, 0x90)
	assert.Subset(t, got, append([]string{"SYS ENTRY"}, write...), "at a catchpoint")

	call := []byte{0xe8, 0, 0, 0, 0}
	got = show(func(d *debug.Snapshot) {
		d.Syscall = &debug.SyscallEvent{Phase: "return", Number: 1, Name: "write", RetVal: 14}
	}, call...)
	assert.Contains(t, got, "SYS RETURN")
	assert.Contains(t, got, "write (1) -> 14 (0xe)")
	assert.NotContains(t, got, "CALL", "the banner of the return has the place")
	assert.False(t, slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, "(stdout)") }), "arguments at a return")

	got = show(func(d *debug.Snapshot) { d.Registers[3].Value, d.Registers[2].Value = 0x2a, ^uint64(0) }, call...)
	assert.Subset(t, got, []string{"CALL", "rdi=0x1", `rsi=0x402000 "Hello, world!"…`, "rdx=0x2a (42)", "rcx=0xffffffffffffffff (-1)", "r8=0x1", "r9=0x1"})

	got = show(func(*debug.Snapshot) {}, 0x90)
	assert.NotContains(t, got, "CALL")
	assert.NotContains(t, got, "SYSCALL")
}

// What explains a past stop comes from its snapshot.
func TestHistoryExplainsValues(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.w = 1920
	first := pointerRegs(0x0f, 0x05)
	first.SyscallCall = writeCall()
	startStoppedWithRichSnap(t, ts, first)
	next := pointerRegs(0x90)
	next.RIP, next.Disasm, next.Registers = 0x401002, nil, longRegisters()
	ts.dbg.mu.Lock()
	events := ts.dbg.events
	ts.dbg.mu.Unlock()
	events <- debug.Event{Kind: debug.EventStopped, Snapshot: next}
	waitUntilTrue(t, "the next stop", func() bool { return ts.ctrl.Snapshot().Debug.RIP == next.RIP })
	ts.settle()
	require.NotContains(t, labels(&ts.router), greetingPreview)
	require.NotContains(t, labels(&ts.router), "SYSCALL")

	ts.ctrl.HistoryStepBack()
	ts.settle()
	got := labels(&ts.router)
	assert.Contains(t, got, greetingPreview)
	assert.Contains(t, got, "rdi fd=1 (stdout)")
}

func longRegisters() []debug.RegisterEntry {
	var snap debug.Snapshot
	longRegs(&snap)
	return snap.Registers
}
