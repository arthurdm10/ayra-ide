package debug

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fault address a replay derives is checked against the one the kernel
// reports in an ordinary session.
func TestGDBFaultAddressMatchesSiginfo(t *testing.T) {
	// rbx is a page the program can use, followed by one it cannot.
	const pages = `mov eax, 9
xor edi, edi
mov esi, 8192
mov edx, 3
mov r10d, 0x22
mov r8, -1
xor r9d, r9d
syscall
mov rbx, rax
lea rdi, [rbx+4096]
mov esi, 4096
xor edx, edx
mov eax, 10
syscall
`
	// setBase calls arch_prctl.
	setBase := func(code, base string) string {
		return "mov eax, 158\nmov edi, " + code + "\nmov esi, " + base + "\nsyscall\n"
	}
	for _, tc := range []struct {
		name, body string
		unknown    bool
	}{
		{name: "null read", body: "mov rax, [0]"},
		{name: "null write", body: "mov qword ptr [0x10], 1"},
		{name: "write to text", body: "mov byte ptr [rip], 1"},
		{name: "negative displacement", body: "mov ebx, 0x1000\nmov rax, [rbx-8]"},
		{name: "scaled index", body: "mov ebx, 0x1000\nmov ecx, 3\nmov rax, [rbx+rcx*8+4]"},
		{name: "32-bit address", body: "mov rax, 0xffffffff00000010\nmov ecx, [eax]"},
		{name: "push", body: "mov esp, 0x1000\npush rax"},
		{name: "push of a bad operand", body: "push qword ptr [0x10]"},
		{name: "pop", body: "mov esp, 8\npop rax"},
		{name: "pop to a bad operand", body: "pop qword ptr [0x10]"},
		{name: "call", body: "mov esp, 0x1000\ncall 1f\n1: nop"},
		{name: "call through a bad pointer", body: "call qword ptr [0x10]"},
		{name: "ret", body: "mov esp, 8\nret"},
		{name: "leave", body: "mov ebp, 8\nleave"},
		{name: "ret to null", body: "push 0\nret"},
		{name: "jump to unmapped", body: "mov eax, 0x1000\njmp rax"},
		{name: "rep stosb off a page", body: pages + "lea rdi, [rbx+4090]\nmov ecx, 100\nrep stosb"},
		{name: "rep movsb from null", body: pages + "xor esi, esi\nmov rdi, rbx\nmov ecx, 1\nrep movsb"},
		{name: "load across a page end", body: pages + "mov rax, [rbx+4092]"},
		{name: "read-modify-write of text", body: "add byte ptr [rip], 1"},
		{name: "non-canonical", body: "movabs rax, 0x8000000000000000\nmov rbx, [rax]"},
		{name: "misaligned movaps", body: pages + "movaps xmm0, [rbx+1]"},
		{name: "integer division by zero", body: "xor ecx, ecx\ndiv rcx"},
		{name: "illegal instruction", body: "ud2"},
		{name: "both string operands", body: "xor esi, esi\nxor edi, edi\nmovsb", unknown: true},
		{name: "bit offset in a register", body: "mov eax, 200\nbt qword ptr [0x10], rax"},
		{name: "negative bit offset", body: "mov eax, -1\nbt dword ptr [0x100], eax"},
		{name: "16-bit bit offset", body: "mov eax, 0x1fff0\nbt word ptr [0x100], ax"},
		{name: "xlatb", body: "mov ebx, 0x100\nmov eax, 0x1234\nxlatb"},
		{name: "fs segment without a base", body: "mov rax, fs:[0]"},
		{name: "fs segment", body: setBase("0x1002", "0x2000") + "mov ecx, 8\nmov rax, fs:[rcx+4]"},
		{name: "gs segment", body: setBase("0x1001", "0x2000") + "mov byte ptr gs:[0x18], 1"},
		{name: "gs base below the address", body: setBase("0x1001", "0x2000") + "mov eax, gs:[-0x1000]"},
		{name: "absolute address with the top bit of 32 set", body: "movabs eax, [0xfffff000]"},
		{name: "string source in fs", body: pages + setBase("0x1002", "0x2000") + "mov esi, 8\nmov rdi, rbx\nmovs byte ptr es:[rdi], byte ptr fs:[rsi]"},
		{name: "privileged instruction", body: "hlt", unknown: true},
		{name: "call to non-canonical", body: "movabs rax, 0x8000000000000000\ncall rax", unknown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eng, br := gdbFixture(t, recordExitProgram(tc.body))
			ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			snap := stepWait(t, ch, eng.Continue)
			require.NotNil(t, snap.Crash, "stop = %q on %q", snap.Signal, snap.CurrentInsn)

			s := eng.currentSession()
			s.gatherMu.Lock()
			regs := s.prevRegs
			s.gatherMu.Unlock()
			got := replayCrash(&snap, regs)
			require.NotNil(t, got)
			if tc.unknown {
				assert.Zero(t, got.Code, "%s", got.Summary)
				assert.Zero(t, got.FaultAddr, "%s", got.Summary)
				assert.Contains(t, got.Summary, "does not report", "%q", snap.CurrentInsn)
				return
			}
			if snap.Signal != "SIGILL" { // its si_code changes no text, and is not derived
				assert.Equal(t, snap.Crash.Code, got.Code, "si_code of %q", snap.CurrentInsn)
			}
			assert.Equal(t, snap.Crash.FaultAddr, got.FaultAddr, "si_addr of %q", snap.CurrentInsn)
			assert.Equal(t, snap.Crash.Summary, got.Summary)
			assert.Equal(t, snap.Crash.Hint, got.Hint)
		})
	}
}
