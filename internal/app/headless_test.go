package app

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
)

func TestHex64JSON(t *testing.T) {
	for v, want := range map[Hex64]string{0: `"0x0000000000000000"`, math.MaxUint64: `"0xffffffffffffffff"`} {
		b, err := json.Marshal(v)
		if err != nil || string(b) != want {
			t.Fatalf("Marshal(%d) = %s, %v; want %s", v, b, err, want)
		}
		var got Hex64
		if err := json.Unmarshal(b, &got); err != nil || got != v {
			t.Fatalf("Unmarshal(%s) = %d, %v", b, got, err)
		}
	}
	for _, bad := range []string{`"12"`, `"0xzz"`, `17`} {
		var got Hex64
		if err := json.Unmarshal([]byte(bad), &got); err == nil {
			t.Errorf("Unmarshal(%s): want error", bad)
		}
	}
}

func TestHexBytesJSON(t *testing.T) {
	in := HexBytes{Data: []byte{0x48, 0, 0xff}, Valid: []bool{true, false, true}}
	b, err := json.Marshal(in)
	if err != nil || string(b) != `"48??ff"` {
		t.Fatalf("Marshal = %s, %v", b, err)
	}
	var out HexBytes
	if err := json.Unmarshal(b, &out); err != nil || !reflect.DeepEqual(in, out) {
		t.Fatalf("Unmarshal = %+v, %v", out, err)
	}
	if err := json.Unmarshal([]byte(`""`), &out); err != nil || len(out.Data) != 0 {
		t.Fatalf("empty = %+v, %v", out, err)
	}
	for _, bad := range []string{`"488"`, `"4?"`} {
		if err := json.Unmarshal([]byte(bad), &out); err == nil {
			t.Errorf("Unmarshal(%s): want error", bad)
		}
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
	if want.Diagnostics[0].Severity != "error" {
		t.Fatalf("severity = %q", want.Diagnostics[0].Severity)
	}
	if want.Registers[0].Name != "rax" || want.File != "prog.s" || want.Line != 3 || want.Syntax != "intel" || want.State != "stopped" {
		t.Fatalf("mapping: %+v", want)
	}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got HeadlessSnapshot
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("round trip differs:\n%+v\n%+v", want, got)
	}
	again, err := json.Marshal(got)
	if err != nil || string(again) != string(b) {
		t.Fatalf("second marshal differs: %v\n%s\n%s", err, b, again)
	}
}

func TestHeadlessSnapshotIdleHasNoNulls(t *testing.T) {
	b, err := json.Marshal(NewHeadlessSnapshot(StateSnapshot{}))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"registers":[]`, `"console":[]`, `"schema":1`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
	if strings.Contains(s, "null") {
		t.Errorf("null in %s", s)
	}
}

func TestFormatHeadlessText(t *testing.T) {
	out := FormatHeadlessText(stoppedState())
	last := -1
	for _, want := range []string{"assembler: gas\n", "syntax: intel\n", "state: stopped\n", "status: Paused @ line 3\n", "stop: prog.s:3 breakpoint-hit\n", "== registers ==\n", "== stack ==\n", "== memory rsp ==\n", "== diagnostics ==\nprog.s:2: error: bad\n", "== console ==\none\ntwo\n"} {
		i := strings.Index(out, want)
		if i <= last {
			t.Fatalf("%q missing or out of order in:\n%s", want, out)
		}
		last = i
	}
	idle := FormatHeadlessText(StateSnapshot{Diagnostics: []Diagnostic{{Row: "x.s:1: error: y"}}})
	if !strings.Contains(idle, "== diagnostics ==") || strings.Count(idle, "==") != 2 || strings.Contains(idle, "stop:") {
		t.Fatalf("idle output:\n%s", idle)
	}
	unmapped := stoppedState()
	unmapped.ActiveLine = 0
	unmapped.Debug.RIP = 0x401000
	unmappedOut := FormatHeadlessText(unmapped)
	if !strings.Contains(unmappedOut, "stop: 0x401000 breakpoint-hit\n") || strings.Contains(unmappedOut, "prog.s:0") {
		t.Fatalf("unmapped output:\n%s", unmappedOut)
	}
}

// A failed read keeps the previous region in the state; it must not be
// reported as the bytes of the failed expression.
func TestHeadlessSnapshotMemoryErrorHasNoBytes(t *testing.T) {
	s := stoppedState()
	s.MemoryExpr, s.MemoryError = "nosuch", "no symbol"
	m := NewHeadlessSnapshot(s).Memory
	if m == nil || m.Error != "no symbol" || m.Address != 0 || len(m.Bytes.Data) != 0 {
		t.Fatalf("memory = %+v", m)
	}
}
