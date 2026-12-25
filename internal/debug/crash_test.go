package debug

import (
	"strings"
	"testing"
)

func TestParseProcMaps(t *testing.T) {
	raw := `00400000-00401000 r--p 00000000 08:01 123 /tmp/prog
00401000-00402000 r-xp 00001000 08:01 123 /tmp/prog
00403000-00404000 rw-p 00000000 00:00 0
00600000-00621000 rw-p 00000000 00:00 0 [heap]
7ffffffde000-7ffffffff000 rw-p 00000000 00:00 0 [stack]
`
	maps := parseProcMaps(raw)
	if len(maps) != 5 {
		t.Fatalf("len(maps) = %d, want 5", len(maps))
	}
	if maps[0].Start != 0x400000 || maps[0].End != 0x401000 || maps[0].Perms != "r--p" || maps[0].Path != "/tmp/prog" {
		t.Fatalf("maps[0] = %+v", maps[0])
	}
	if maps[2].Path != "" {
		t.Fatalf("expected empty path for anonymous mapping, got %q", maps[2].Path)
	}
	if maps[3].Path != "[heap]" || maps[4].Path != "[stack]" {
		t.Fatalf("special mappings = %+v, %+v", maps[3], maps[4])
	}
}

func TestExplainCrash(t *testing.T) {
	maps := []ProcMap{
		{Start: 0x400000, End: 0x401000, Perms: "r--p", Path: "/tmp/prog"},
		{Start: 0x403000, End: 0x404000, Perms: "rw-p", Path: ""},
		{Start: 0x7ffffffde000, End: 0x7ffffffff000, Perms: "rw-p", Path: "[stack]"},
	}

	// Null dereference
	nullCrash := ExplainCrash("SIGSEGV", 1, 0, 0x401000, "mov rax, [rax]", maps)
	if nullCrash == nil || nullCrash.CodeName != "SEGV_MAPERR" || !strings.Contains(strings.ToLower(nullCrash.Summary), "null") {
		t.Fatalf("nullCrash = %+v", nullCrash)
	}

	// The CPU gives no address for a misaligned movdqa, so 0 is not a null pointer.
	misaligned := ExplainCrash("SIGSEGV", 0x80, 0, 0x401000, "movdqa xmm0, [rdi]", maps)
	if misaligned == nil || misaligned.CodeName != "SI_KERNEL" || strings.Contains(misaligned.Summary, "0x0") || !strings.Contains(misaligned.Hint, "multiple of 16") {
		t.Fatalf("misaligned = %+v", misaligned)
	}

	// Stack overflow / guard page hint (just below [stack] start)
	stackCrash := ExplainCrash("SIGSEGV", 1, 0x7ffffffddff0, 0x401000, "push rax", maps)
	if stackCrash == nil || !strings.Contains(strings.ToLower(stackCrash.Hint), "stack") {
		t.Fatalf("stackCrash = %+v", stackCrash)
	}

	// Unmapped address
	unmapped := ExplainCrash("SIGSEGV", 1, 0xdeadbeef, 0x401000, "mov al, [rdi]", maps)
	if unmapped == nil || !strings.Contains(strings.ToLower(unmapped.Summary), "unmapped") {
		t.Fatalf("unmapped = %+v", unmapped)
	}

	// Permission fault on read-only mapping
	roCrash := ExplainCrash("SIGSEGV", 2, 0x400100, 0x401000, "mov byte ptr [rax], 1", maps)
	if roCrash == nil || roCrash.CodeName != "SEGV_ACCERR" || !strings.Contains(roCrash.Summary, "r--p") {
		t.Fatalf("roCrash = %+v", roCrash)
	}

	// Non-executable rw-p mapping
	nxCrash := ExplainCrash("SIGSEGV", 2, 0x403010, 0x403010, "call rax", maps)
	if nxCrash == nil || !strings.Contains(nxCrash.Summary, "rw-p") {
		t.Fatalf("nxCrash = %+v", nxCrash)
	}

	// Jump into read-only mapping is an execute fault, not a write
	roExec := ExplainCrash("SIGSEGV", 2, 0x400100, 0x400100, "ret", maps)
	if roExec == nil || !strings.Contains(roExec.Summary, "executing") {
		t.Fatalf("roExec = %+v", roExec)
	}

	// Jump to 0 is not a data dereference
	jmp0 := ExplainCrash("SIGSEGV", 1, 0, 0, "ret", maps)
	if jmp0 == nil || !strings.Contains(strings.ToLower(jmp0.Summary), "jump") {
		t.Fatalf("jmp0 = %+v", jmp0)
	}

	// Guard page (---p) data access
	guard := append([]ProcMap{{Start: 0x500000, End: 0x501000, Perms: "---p"}}, maps...)
	g := ExplainCrash("SIGSEGV", 2, 0x500010, 0x401000, "mov al, [rdi]", guard)
	if g == nil || !strings.Contains(g.Summary, "inaccessible") {
		t.Fatalf("guard = %+v", g)
	}

	// SIGFPE integer division by zero & overflow
	div0 := ExplainCrash("SIGFPE", 1, 0, 0x401000, "div edx", maps)
	if div0 == nil || div0.CodeName != "FPE_INTDIV" || !strings.Contains(strings.ToLower(div0.Summary), "division by zero") || !strings.Contains(div0.Summary, "quotient") {
		t.Fatalf("div0 = %+v", div0)
	}
	ovf := ExplainCrash("SIGFPE", 2, 0, 0x401000, "idiv ecx", maps)
	if ovf == nil || ovf.CodeName != "FPE_INTOVF" || !strings.Contains(strings.ToLower(ovf.Summary), "overflow") {
		t.Fatalf("ovf = %+v", ovf)
	}

	// SIGILL (ud2)
	ill := ExplainCrash("SIGILL", 2, 0x401000, 0x401000, "ud2", maps)
	if ill == nil || !strings.Contains(strings.ToLower(ill.Summary), "ud2") {
		t.Fatalf("ill = %+v", ill)
	}

	// SIGBUS
	bus := ExplainCrash("SIGBUS", 1, 0x403001, 0x401000, "mov rax, [rdi]", maps)
	if bus == nil || !strings.Contains(strings.ToLower(bus.Summary), "bus") {
		t.Fatalf("bus = %+v", bus)
	}

	// SIGABRT
	abrt := ExplainCrash("SIGABRT", 0, 0, 0x401000, "syscall", maps)
	if abrt == nil || !strings.Contains(strings.ToLower(abrt.Summary), "abort") {
		t.Fatalf("abrt = %+v", abrt)
	}

	if ExplainCrash("SIGINT", 0, 0, 0, "nop", maps) != nil {
		t.Error("expected nil for non-fatal SIGINT")
	}
}
