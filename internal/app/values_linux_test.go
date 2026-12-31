package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// What each spelling means, in both assemblers, beside entries that have no
// value, one of which would change the program.
func TestGDBWatchedValues(t *testing.T) {
	for name, tc := range map[string]struct {
		backend toolchain.Backend
		src     string
		stop    int // the last nop
	}{
		"gas": {toolchain.GASBackend{}, `.intel_syntax noprefix
.data
msg: .asciz "Hello"
arr: .quad 3, -1, 7
hits: .quad 0
.text
.globl _start
_start:
    lea rsi, [rip+msg]
    push rsi
    mov rax, -2
    nop
    mov rax, 5
    nop
    mov eax, 60
    syscall
f:  inc qword ptr [rip+hits]
    ret
`, 14},
		"nasm": {toolchain.NASMBackend{}, `section .data
msg: db "Hello", 0
arr: dq 3, -1, 7
hits: dq 0
section .text
global _start
_start:
    lea rsi, [rel msg]
    push rsi
    mov rax, -2
    nop
    mov rax, 5
    nop
    mov eax, 60
    syscall
f:  inc qword [rel hits]
    ret
`, 13},
	} {
		t.Run(name, func(t *testing.T) {
			eng := debug.NewGDBEngine()
			if !eng.Available() || !tc.backend.Available() {
				t.Skip("assembler or gdb not available on PATH")
			}
			c := newTestController(t, config.DefaultConfig(), []toolchain.Backend{tc.backend}, eng)
			id := activeTab(c)
			c.ToggleBreakpoint(id, tc.stop-3)
			c.ToggleBreakpoint(id, tc.stop-1)

			entries := []struct {
				v         workspace.SavedValue
				text, err string // the text at the first nop, or part of the error
			}{
				{workspace.SavedValue{Expr: "rsi", Type: ValueString}, `"Hello"`, ""},
				{workspace.SavedValue{Expr: "[rsi]", Type: ValueString}, `"Hello"`, ""},
				{workspace.SavedValue{Expr: "[msg]", Type: ValueString}, `"Hello"`, ""},
				{workspace.SavedValue{Expr: "&msg", Type: ValueString}, `"Hello"`, ""},
				{workspace.SavedValue{Expr: "msg", Type: ValueString}, `"Hello"`, ""},
				{workspace.SavedValue{Expr: "[rsi+3]", Type: ValueString}, `"lo"`, ""},
				{workspace.SavedValue{Expr: "*(char**)$rsp", Type: ValueString}, `"Hello"`, ""},
				{workspace.SavedValue{Expr: "[0x10]", Type: ValueString}, "", "cannot read memory at 0x10"},
				{workspace.SavedValue{Expr: "((long(*)())&f)($rax)", Type: ValueHex}, "", debug.ErrMayCall.Error()},
				{workspace.SavedValue{Expr: "dword [rsi]", Type: ValueHex}, "0x6C6C6548", ""},
				{workspace.SavedValue{Expr: "dword [msg]", Type: ValueHex}, "0x6C6C6548", ""},
				{workspace.SavedValue{Expr: "[0x10]", Type: ValueHex}, "", "annot access memory"},
				{workspace.SavedValue{Expr: "[nosuch]", Type: ValueHex}, "", "nosuch"},
				{workspace.SavedValue{Expr: "arr", Type: ValueArray, Count: 3, Size: 8}, "[3, -1, 7]", ""},
				{workspace.SavedValue{Expr: "[arr+8]", Type: ValueArray, Count: 2, Size: 4}, "[-1, -1]", ""},
				{workspace.SavedValue{Expr: "[hits]", Type: ValueUnsigned}, "0", ""},
				{workspace.SavedValue{Expr: "rax", Type: ValueSigned}, "-2", ""},
				{workspace.SavedValue{Expr: "eax", Type: ValueSigned}, "-2", ""},
				{workspace.SavedValue{Expr: "al", Type: ValueUnsigned}, "254", ""},
				{workspace.SavedValue{Expr: "rsi", Type: ValueHex}, "", ""},
				{workspace.SavedValue{Expr: "&msg", Type: ValueHex}, "", ""},
			}
			for _, e := range entries {
				require.NoError(t, c.SetValue(workspace.SavedValue{}, e.v), "%+v", e.v)
			}
			read := func(line int) []ValueEntry {
				continueTo(t, c, line)
				waitUntil(t, 10*time.Second, "values", func() bool { return !c.Snapshot().ValuesPending })
				return c.Snapshot().Values
			}
			startGDBSession(t, c, tc.src)

			got := read(tc.stop - 2)
			require.Len(t, got, len(entries))
			for i, e := range entries {
				if e.err != "" {
					assert.Contains(t, got[i].Err, e.err, "%+v", e.v)
					assert.Empty(t, got[i].Text, "%+v", e.v)
				} else if e.text != "" {
					assert.Equal(t, e.text, got[i].Text, "%+v: %s", e.v, got[i].Err)
				}
			}
			last := len(got) - 1
			assert.NotEmpty(t, got[last].Text)
			assert.Equal(t, got[last].Text, got[last-1].Text, "rsi holds the address of msg")

			got = read(tc.stop)
			for _, e := range got {
				changed := e.Expr == "rax" || e.Expr == "eax" || e.Expr == "al"
				assert.Equal(t, changed, e.Changed, "%+v", e)
				if e.Expr == "[hits]" {
					assert.Equal(t, "0", e.Text, "f was called")
				}
			}
		})
	}
}
