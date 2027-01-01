package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestSyscallBannerAndToolbarButtons(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	startStoppedWithRichSnap(t, ts, debug.Snapshot{
		Line: 1,
		RIP:  0x401000,
		Syscall: &debug.SyscallEvent{
			Phase:  "entry",
			Number: 1,
			Name:   "write",
			Args:   [6]uint64{1, 0x402000, 14},
		},
	})
	ts.frame()

	ts.command(app.CmdToggleSyscallCatch)
	ts.frame()
	waitUntilTrue(t, "syscall catch toggle", func() bool { return ts.dbg.syscallCatches.Load() == 1 })

	s.btnToSyscall.Click()
	ts.frame()
	waitUntilTrue(t, "continue to syscall", func() bool { return ts.dbg.contSyscalls.Load() == 1 })

	startStoppedWithRichSnap(t, ts, debug.Snapshot{
		Line: 2,
		RIP:  0x401010,
		Syscall: &debug.SyscallEvent{
			Phase:  "return",
			Number: 2,
			Name:   "open",
			RetVal: -2,
			Errno:  "ENOENT",
		},
	})
	ts.frame()

	s.btnToCall.Click()
	ts.frame()
	waitUntilTrue(t, "continue to call", func() bool { return ts.dbg.contCalls.Load() == 1 })
}
