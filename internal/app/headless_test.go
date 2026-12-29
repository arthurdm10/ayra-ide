package app

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func TestHex64JSON(t *testing.T) {
	for v, want := range map[Hex64]string{0: `"0x0000000000000000"`, math.MaxUint64: `"0xffffffffffffffff"`} {
		b, err := json.Marshal(v)
		require.NoError(t, err, "Marshal(%d) = %s", v, b)
		require.Equal(t, want, string(b), "Marshal(%d) = %s", v, b)
		var got Hex64
		require.NoError(t, json.Unmarshal(b, &got), "Unmarshal(%s)", b)
		require.Equal(t, v, got, "Unmarshal(%s)", b)
	}
	for _, bad := range []string{`"12"`, `"0xzz"`, `17`} {
		var got Hex64
		assert.Error(t, json.Unmarshal([]byte(bad), &got), "Unmarshal(%s): want error", bad)
	}
}

func TestHexBytesJSON(t *testing.T) {
	in := HexBytes{Data: []byte{0x48, 0, 0xff}, Valid: []bool{true, false, true}}
	b, err := json.Marshal(in)
	require.NoError(t, err, "Marshal = %s", b)
	require.Equal(t, `"48??ff"`, string(b), "Marshal = %s", b)
	var out HexBytes
	require.NoError(t, json.Unmarshal(b, &out))
	require.Equal(t, out, in)
	require.NoError(t, json.Unmarshal([]byte(`""`), &out))
	require.Empty(t, out.Data)
	for _, bad := range []string{`"488"`, `"4?"`} {
		assert.Error(t, json.Unmarshal([]byte(bad), &out), "Unmarshal(%s): want error", bad)
	}
}

func stoppedState() StateSnapshot {
	return StateSnapshot{
		Assembler:     toolchain.KindGAS,
		DisasmFlavor:  "intel",
		DebugState:    DebugStopped,
		StatusText:    "Paused @ line 3",
		ActiveLine:    3,
		ActiveRelPath: "prog.s",
		MemoryExpr:    "rsp",
		MemoryGroup:   1,
		MemoryRegion:  debug.MemoryRegion{Address: 0x1000, Data: []byte{1, 2, 7, 4}, Valid: []bool{true, true, false, true}},
		Diagnostics:   []Diagnostic{{DocID: "prog.s", Line: 2, Severity: toolchain.SeverityError, Message: "bad", Row: "prog.s:2: error: bad"}},
		Logs:          []string{"one", "two"},
		Debug: debug.Snapshot{
			StopReason:  "breakpoint-hit",
			CurrentInsn: "mov eax,0x3c",
			Registers:   []debug.RegisterEntry{{Name: "RAX", Value: math.MaxUint64, Changed: true}},
			Flags:       []debug.FlagEntry{{Name: "ZF", Set: true}, {Name: "CF"}},
			Stack:       []debug.StackSlot{{Address: 0x7ff0, Value: 1}, {Offset: 8, Address: 0x7ff8, Value: 2, Symbol: "_start"}},
		},
	}
}

func TestHeadlessSnapshotRoundTrip(t *testing.T) {
	want := NewHeadlessSnapshot(stoppedState())
	require.Equal(t, "error", want.Diagnostics[0].Severity)
	require.Equal(t, "rax", want.Registers[0].Name)
	require.Equal(t, "prog.s", want.File)
	require.Equal(t, 3, want.Line)
	require.Equal(t, "intel", want.Syntax)
	require.Equal(t, "stopped", want.State)
	b, err := json.Marshal(want)
	require.NoError(t, err)
	var got HeadlessSnapshot
	require.NoError(t, json.Unmarshal(b, &got))
	require.Equal(t, want, got, "round trip differs")
	again, err := json.Marshal(got)
	require.NoError(t, err, "second marshal differs: %v\n%s\n%s", err, b, again)
	require.Equal(t, string(b), string(again), "second marshal differs: %v\n%s\n%s", err, b, again)
}

func TestHeadlessSnapshotIdleHasNoNulls(t *testing.T) {
	b, err := json.Marshal(NewHeadlessSnapshot(StateSnapshot{}))
	require.NoError(t, err)
	s := string(b)
	for _, want := range []string{`"registers":[]`, `"console":[]`, `"schema":1`} {
		assert.Contains(t, s, want, "missing %s in %s", want, s)
	}
	assert.NotContains(t, s, "null", "null")
}

func TestFormatHeadlessText(t *testing.T) {
	out := FormatHeadlessText(stoppedState())
	last := -1
	for _, want := range []string{"assembler: gas\n", "syntax: intel\n", "state: stopped\n", "status: Paused @ line 3\n", "stop: prog.s:3 breakpoint-hit\n", "== registers ==\n", "== stack ==\n", "== memory rsp ==\n", "== diagnostics ==\nprog.s:2: error: bad\n", "== console ==\none\ntwo\n"} {
		i := strings.Index(out, want)
		require.Greater(t, i, last, "%q missing or out of order in:\n%s", want, out)
		last = i
	}
	idle := FormatHeadlessText(StateSnapshot{Diagnostics: []Diagnostic{{Row: "x.s:1: error: y"}}})
	require.Contains(t, idle, "== diagnostics ==", "idle output")
	require.Equal(t, 2, strings.Count(idle, "=="), "idle output")
	require.NotContains(t, idle, "stop:", "idle output")
	unmapped := stoppedState()
	unmapped.ActiveLine = 0
	unmapped.Debug.RIP = 0x401000
	unmappedOut := FormatHeadlessText(unmapped)
	require.Contains(t, unmappedOut, "stop: 0x401000 breakpoint-hit\n", "unmapped output")
	require.NotContains(t, unmappedOut, "prog.s:0", "unmapped output")
}

// A failed read keeps the previous region in the state; it must not be
// reported as the bytes of the failed expression.
func TestHeadlessSnapshotMemoryErrorHasNoBytes(t *testing.T) {
	s := stoppedState()
	s.MemoryExpr, s.MemoryError = "nosuch", "no symbol"
	m := NewHeadlessSnapshot(s).Memory
	require.NotNil(t, m)
	require.Equal(t, "no symbol", m.Error)
	require.Zero(t, m.Address)
	require.Empty(t, m.Bytes.Data)
}

// The engine reads more of the stack than these outputs have promised.
func TestHeadlessStackStaysAtSixteenSlots(t *testing.T) {
	s := stoppedState()
	s.Debug.Stack = make([]debug.StackSlot, 40)
	require.Len(t, NewHeadlessSnapshot(s).Stack, 16)
	require.Equal(t, 16, strings.Count(FormatStackText(s.Debug), "\n"))
}

func TestCloneDebugSnapshotFrames(t *testing.T) {
	in := debug.Snapshot{Frames: []debug.CallFrame{{Func: "f", Slots: []debug.SlotLabel{{Value: 1}}}}}
	out := cloneDebugSnapshot(in)
	require.Equal(t, in.Frames, out.Frames)
	out.Frames[0].Slots[0].Value = 2
	out.Frames[0].Func = "g"
	require.Equal(t, debug.CallFrame{Func: "f", Slots: []debug.SlotLabel{{Value: 1}}}, in.Frames[0])
}

func TestCloneDebugSnapshotGuards(t *testing.T) {
	in := debug.Snapshot{GuardHit: &debug.GuardHit{Insn: "mov"}, GuardsReleased: []debug.StackGuard{{Func: "f"}}}
	out := cloneDebugSnapshot(in)
	require.Equal(t, in.GuardHit, out.GuardHit)
	require.Equal(t, in.GuardsReleased, out.GuardsReleased)
	out.GuardHit.Insn = "pop"
	out.GuardsReleased[0].Func = "g"
	require.Equal(t, "mov", in.GuardHit.Insn)
	require.Equal(t, "f", in.GuardsReleased[0].Func)
}
