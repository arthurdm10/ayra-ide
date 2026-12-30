package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegisterHint(t *testing.T) {
	t.Parallel()
	const missing, unknown = "GDB needs a $ before a register: write ", "GDB does not know "
	for expr, want := range map[string]string{
		"rcx == 2":              missing + "$rcx",
		"%rcx == 2":             missing + "$rcx",
		"$rax == 1 && ecx < 3":  missing + "$ecx",
		"R8B == 1":              missing + "$r8l",
		"r8l == 1":              missing + "$r8l",
		`$_streq("\"", "a")+al`: missing + "$al",
		"$RCX == 2":             unknown + "$RCX: write $rcx",
		"$r8b == 1":             unknown + "$r8b: write $r8l",
		"$rflags & 1":           unknown + "$rflags: write $eflags",
		"$eip == 0x401000":      unknown + "$eip: write $rip",

		"":                      "",
		"$rcx == 2":             "",
		"$r8l":                  "",
		"$eflags":               "",
		"count == 2":            "",
		"p->si":                 "",
		"p -> si":               "",
		"regs.ax":               "",
		`$_streq($rdi, "rcx")`:  "",
		"'a' == 'rcx'":          "",
		"0xah":                  "",
		"my_rcx":                "",
		"$_exitcode == 0 || $1": "",
	} {
		assert.Equal(t, want, registerHint(expr), "%q", expr)
	}
}

func TestBreakpointCheckHint(t *testing.T) {
	t.Parallel()
	const want = "GDB needs a $ before a register: write $rcx"

	idle := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer idle.Close()
	for _, opts := range []BreakpointOptions{{Condition: "rcx == 2"}, {LogMessage: "n={$rax} {rcx:d}"}} {
		seq := idle.CheckBreakpointLive(opts)
		require.Equal(t, BreakpointCheck{Seq: seq, Hint: want}, idle.Snapshot().BreakpointCheck, "%+v", opts)
	}

	// The program can have a symbol of that name: GDB decides while it is paused.
	accepts := true
	dbg := &fakeDebugEngine{available: true, evalFn: func(expr string) (uint64, error) {
		if !accepts && strings.Contains(expr, "rcx") {
			return 0, errors.New(`No symbol "rcx" in current context.`)
		}
		return 1, nil
	}}
	ctrl, _ := startBreakpointSession(t, dbg)
	check := func() BreakpointCheck {
		seq := ctrl.CheckBreakpointLive(BreakpointOptions{Condition: "rcx == 2"})
		waitUntil(t, 2*time.Second, "live check", func() bool {
			got := ctrl.Snapshot().BreakpointCheck
			return got.Seq == seq && got.Live
		})
		return ctrl.Snapshot().BreakpointCheck
	}
	got := check()
	require.Empty(t, got.Hint, "GDB accepted it")
	require.Empty(t, got.Err)
	accepts = false
	got = check()
	require.Equal(t, want, got.Hint)
	require.NotEmpty(t, got.Err)
}
