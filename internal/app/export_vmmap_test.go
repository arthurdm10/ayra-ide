package app

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"asm-ide/internal/debug"
)

func TestFormatStackTextTelescopeAndVMMapText(t *testing.T) {
	plain := debug.Snapshot{Stack: []debug.StackSlot{{Offset: 0, Address: 0x7ffe1000, Value: 5, Symbol: "x"}}}
	if got, want := FormatStackText(plain), "[rsp+0x00] 0x000000007FFE1000  0x0000000000000005  <x>\n"; got != want {
		t.Fatalf("plain slot changed: %q, want %q", got, want)
	}

	rich := debug.Snapshot{Stack: []debug.StackSlot{{
		Offset: 8, Address: 0x7ffe1008, Value: 0x403000, Class: "data",
		Chain: []debug.TelescopeHop{{Address: 0x402000, Symbol: "greeting", ASCII: "hello"}},
	}}}
	got := FormatStackText(rich)
	require.Contains(t, got, `[data] → 0x402000 <greeting> "hello"`, "telescoping slot not rendered: %q", got)
	require.True(t, strings.HasSuffix(got, "\n"), "telescoping slot not rendered: %q", got)

	maps := []debug.ProcMap{
		{Start: 0x401000, End: 0x402000, Perms: "r-xp", Path: "/prog"},
		{Start: 0x7ffffffde000, End: 0x7ffffffff000, Perms: "rw-p"},
	}
	vm := FormatVMMapText(maps)
	for _, want := range []string{
		"0x0000000000401000-0x0000000000402000  r-xp  /prog\n",
		"0x00007FFFFFFDE000-0x00007FFFFFFFF000  rw-p  [anonymous]\n",
	} {
		assert.Contains(t, vm, want, "FormatVMMapText missing %q in:\n%s", want, vm)
	}
	assert.Empty(t, FormatVMMapText(nil), "FormatVMMapText(nil) should be empty")
}
