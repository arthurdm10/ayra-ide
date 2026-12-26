package panels

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestCrashBannerRenders(t *testing.T) {
	ts := newTestShell(t, nil)
	startStoppedWithRichSnap(t, ts, debug.Snapshot{
		Line:   1,
		RIP:    0x401000,
		Signal: "SIGSEGV",
		Crash: &debug.CrashInfo{
			Signal:    "SIGSEGV",
			Code:      1,
			CodeName:  "SEGV_MAPERR",
			FaultAddr: 0,
			Insn:      "mov rax, [rax]",
			Summary:   "Null pointer dereference at 0x0",
			Hint:      "Check the base register.",
		},
	})
	ts.frame()
}

func TestCrashLabel(t *testing.T) {
	for name, tc := range map[string]struct {
		cr   debug.CrashInfo
		want string
	}{
		"replay, address unknown": {debug.CrashInfo{Signal: "SIGSEGV"}, "SIGSEGV"},
		"live null dereference":   {debug.CrashInfo{Signal: "SIGSEGV", Code: 1, CodeName: "SEGV_MAPERR"}, "SIGSEGV / SEGV_MAPERR @ 0x0"},
		"kernel, no address":      {debug.CrashInfo{Signal: "SIGSEGV", Code: 0x80, CodeName: "SI_KERNEL"}, "SIGSEGV / SI_KERNEL"},
		"fault address":           {debug.CrashInfo{Signal: "SIGBUS", FaultAddr: 0x10}, "SIGBUS @ 0x10"},
	} {
		assert.Equal(t, tc.want, crashLabel(&tc.cr), "%s: crashLabel", name)
	}
}
