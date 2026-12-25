package debug

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseProcMaps(t *testing.T) {
	raw := `00400000-00401000 r--p 00000000 08:01 123 /tmp/prog
00401000-00402000 r-xp 00001000 08:01 123 /tmp/prog
00403000-00404000 rw-p 00000000 00:00 0
00600000-00621000 rw-p 00000000 00:00 0 [heap]
7ffffffde000-7ffffffff000 rw-p 00000000 00:00 0 [stack]
`
	maps := parseProcMaps(raw)
	require.Len(t, maps, 5)
	require.Equal(t, uint64(0x400000), maps[0].Start)
	require.Equal(t, uint64(0x401000), maps[0].End)
	require.Equal(t, "r--p", maps[0].Perms)
	require.Equal(t, "/tmp/prog", maps[0].Path)
	require.Empty(t, maps[2].Path, "expected empty path for anonymous mapping")
	require.Equal(t, "[heap]", maps[3].Path, "special mappings")
	require.Equal(t, "[stack]", maps[4].Path, "special mappings")
}

func TestExplainCrash(t *testing.T) {
	maps := []ProcMap{
		{Start: 0x400000, End: 0x401000, Perms: "r--p", Path: "/tmp/prog"},
		{Start: 0x403000, End: 0x404000, Perms: "rw-p", Path: ""},
		{Start: 0x7ffffffde000, End: 0x7ffffffff000, Perms: "rw-p", Path: "[stack]"},
	}

	// Null dereference
	nullCrash := ExplainCrash("SIGSEGV", 1, 0, 0x401000, "mov rax, [rax]", maps)
	require.NotNil(t, nullCrash)
	require.Equal(t, "SEGV_MAPERR", nullCrash.CodeName)
	require.Contains(t, strings.ToLower(nullCrash.Summary), "null")

	// The CPU gives no address for a misaligned movdqa, so 0 is not a null pointer.
	misaligned := ExplainCrash("SIGSEGV", 0x80, 0, 0x401000, "movdqa xmm0, [rdi]", maps)
	require.NotNil(t, misaligned)
	require.Equal(t, "SI_KERNEL", misaligned.CodeName)
	require.NotContains(t, misaligned.Summary, "0x0")
	require.Contains(t, misaligned.Hint, "multiple of 16")

	// Stack overflow / guard page hint (just below [stack] start)
	stackCrash := ExplainCrash("SIGSEGV", 1, 0x7ffffffddff0, 0x401000, "push rax", maps)
	require.NotNil(t, stackCrash)
	require.Contains(t, strings.ToLower(stackCrash.Hint), "stack")

	// Unmapped address
	unmapped := ExplainCrash("SIGSEGV", 1, 0xdeadbeef, 0x401000, "mov al, [rdi]", maps)
	require.NotNil(t, unmapped)
	require.Contains(t, strings.ToLower(unmapped.Summary), "unmapped")

	// Permission fault on read-only mapping
	roCrash := ExplainCrash("SIGSEGV", 2, 0x400100, 0x401000, "mov byte ptr [rax], 1", maps)
	require.NotNil(t, roCrash)
	require.Equal(t, "SEGV_ACCERR", roCrash.CodeName)
	require.Contains(t, roCrash.Summary, "r--p")

	// Non-executable rw-p mapping
	nxCrash := ExplainCrash("SIGSEGV", 2, 0x403010, 0x403010, "call rax", maps)
	require.NotNil(t, nxCrash)
	require.Contains(t, nxCrash.Summary, "rw-p")

	// Jump into read-only mapping is an execute fault, not a write
	roExec := ExplainCrash("SIGSEGV", 2, 0x400100, 0x400100, "ret", maps)
	require.NotNil(t, roExec)
	require.Contains(t, roExec.Summary, "executing")

	// Jump to 0 is not a data dereference
	jmp0 := ExplainCrash("SIGSEGV", 1, 0, 0, "ret", maps)
	require.NotNil(t, jmp0)
	require.Contains(t, strings.ToLower(jmp0.Summary), "jump")

	// Guard page (---p) data access
	guard := append([]ProcMap{{Start: 0x500000, End: 0x501000, Perms: "---p"}}, maps...)
	g := ExplainCrash("SIGSEGV", 2, 0x500010, 0x401000, "mov al, [rdi]", guard)
	require.NotNil(t, g)
	require.Contains(t, g.Summary, "inaccessible")

	// SIGFPE integer division by zero & overflow
	div0 := ExplainCrash("SIGFPE", 1, 0, 0x401000, "div edx", maps)
	require.NotNil(t, div0)
	require.Equal(t, "FPE_INTDIV", div0.CodeName)
	require.Contains(t, strings.ToLower(div0.Summary), "division by zero")
	require.Contains(t, div0.Summary, "quotient")
	ovf := ExplainCrash("SIGFPE", 2, 0, 0x401000, "idiv ecx", maps)
	require.NotNil(t, ovf)
	require.Equal(t, "FPE_INTOVF", ovf.CodeName)
	require.Contains(t, strings.ToLower(ovf.Summary), "overflow")

	// SIGILL (ud2)
	ill := ExplainCrash("SIGILL", 2, 0x401000, 0x401000, "ud2", maps)
	require.NotNil(t, ill)
	require.Contains(t, strings.ToLower(ill.Summary), "ud2")

	// SIGBUS
	bus := ExplainCrash("SIGBUS", 1, 0x403001, 0x401000, "mov rax, [rdi]", maps)
	require.NotNil(t, bus)
	require.Contains(t, strings.ToLower(bus.Summary), "bus")

	// SIGABRT
	abrt := ExplainCrash("SIGABRT", 0, 0, 0x401000, "syscall", maps)
	require.NotNil(t, abrt)
	require.Contains(t, strings.ToLower(abrt.Summary), "abort")

	assert.Nil(t, ExplainCrash("SIGINT", 0, 0, 0, "nop", maps), "expected nil for non-fatal SIGINT")
}
