package debug

import (
	"slices"
	"testing"
)

func TestParseSyscallEvent(t *testing.T) {
	regs := map[string]uint64{
		"rdi": 1,
		"rsi": 0x402000,
		"rdx": 14,
		"r10": 0,
		"r8":  0,
		"r9":  0,
		"rax": 14,
	}
	entryLine := `*stopped,reason="syscall-entry",disp="keep",bkptno="6",syscall-number="1",syscall-name="write",frame={addr="0x401010"}`
	ev := parseSyscallEvent(entryLine, regs)
	if ev == nil {
		t.Fatal("expected syscall-entry event, got nil")
	}
	if ev.Phase != "entry" || ev.Number != 1 || ev.Name != "write" {
		t.Fatalf("entry event = %+v", ev)
	}
	wantArgs := [6]uint64{1, 0x402000, 14, 0, 0, 0}
	if ev.Args != wantArgs {
		t.Fatalf("entry Args = %v, want %v", ev.Args, wantArgs)
	}

	retLine := `*stopped,reason="syscall-return",disp="keep",bkptno="6",syscall-number="1",syscall-name="write",frame={addr="0x401010"}`
	retEv := parseSyscallEvent(retLine, regs)
	if retEv == nil || retEv.Phase != "return" || retEv.RetVal != 14 || retEv.Errno != "" {
		t.Fatalf("return event = %+v, want return RetVal=14 Errno=\"\"", retEv)
	}

	errRegs := map[string]uint64{"rax": ^uint64(1)} // -2 (ENOENT)
	errEv := parseSyscallEvent(retLine, errRegs)
	if errEv == nil || errEv.RetVal != -2 || errEv.Errno != "ENOENT" {
		t.Fatalf("error return event = %+v, want RetVal=-2 Errno=ENOENT", errEv)
	}

	if parseSyscallEvent(`*stopped,reason="end-stepping-range"`, regs) != nil {
		t.Error("expected nil for non-syscall stop reason")
	}
}

func TestCollectCallTargets(t *testing.T) {
	lines := []DisasmLine{
		{Address: 0x401000, Text: "call 0x401050"},
		{Address: 0x401005, Text: "mov eax, 1"},
		{Address: 0x40100a, Text: "callq *%rax"},
		{Address: 0x40100d, Text: "call 0x401050"}, // distinct address, valid target
		{Address: 0x40100d, Text: "call 0x401050"}, // duplicate address -> deduped
	}
	got := collectCallTargets(lines, 0x401000, 32)
	want := []uint64{0x40100a, 0x40100d}
	if !slices.Equal(got, want) {
		t.Fatalf("collectCallTargets = %x, want %x", got, want)
	}

	many := make([]DisasmLine, 40)
	for i := range many {
		many[i] = DisasmLine{Address: uint64(0x402000 + i*5), Text: "call helper"}
	}
	capped := collectCallTargets(many, 0x401000, 32)
	if len(capped) != 32 {
		t.Fatalf("len(capped) = %d, want 32", len(capped))
	}
}
