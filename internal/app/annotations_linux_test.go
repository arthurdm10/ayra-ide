package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

func gdbAnnotationController(t *testing.T) *Controller {
	t.Helper()
	eng := debug.NewGDBEngine()
	if !eng.Available() || !(toolchain.GASBackend{}).Available() {
		t.Skip("as or gdb not available on PATH")
	}
	return newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, eng)
}

// continueTo resumes the stopped session and waits for the stop on line.
func continueTo(t *testing.T, c *Controller, line int) {
	t.Helper()
	seq := c.Snapshot().StopSeq
	c.StepDebug("continue")
	waitUntil(t, 10*time.Second, "next stop", func() bool {
		s := c.Snapshot()
		return s.DebugState == DebugStopped && s.StopSeq > seq
	})
	require.Equal(t, line, c.Snapshot().Debug.Line, "logs %v", c.Snapshot().Logs)
}

// A user breakpoint on the line of the ASSERT's instruction is the one GDB
// names, once per pass, and the ASSERT is reported all the same.
func TestGDBAssertSharingAUserBreakpoint(t *testing.T) {
	const src = ".global _start\n_start:\n    nop\n    mov $2, %ecx\nagain:\n# ASSERT $rcx == 0\n    nop\n    loop again\n    mov $60, %eax\n    syscall\n"
	c := gdbAnnotationController(t)
	c.ToggleBreakpoint(c.Snapshot().ActiveTabID, 6) // the nop under the comment
	c.StartDebug(src, c.Snapshot().ActiveTabID)
	waitUntil(t, 20*time.Second, "entry stop", func() bool {
		s := c.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})

	for pass := 1; pass <= 2; pass++ {
		continueTo(t, c, 7)
		waitUntil(t, 5*time.Second, "one report per pass", func() bool {
			return len(logsWith(c, "[assert] FAILED line 6: $rcx == 0")) == pass
		})
	}
}

// GDB binds an ASSERT past lines that look like code in the source text.
func TestGDBAssertBeforeADirectiveSharesAStop(t *testing.T) {
	const src = ".global _start\n_start:\n    nop\n# ASSERT $rax == 1\n    .align 16\n    .macro zero r\n    xor \\r, \\r\n    .endm\n    .if 0\n    ud2\n    .endif\n    mov $60, %eax\n    zero %edi\n    syscall\n"
	c := gdbAnnotationController(t)
	c.ToggleBreakpoint(c.Snapshot().ActiveTabID, 11) // the mov
	c.StartDebug(src, c.Snapshot().ActiveTabID)
	waitUntil(t, 20*time.Second, "entry stop", func() bool {
		s := c.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})

	continueTo(t, c, 12)
	waitUntil(t, 5*time.Second, "the failed ASSERT", func() bool {
		return len(logsWith(c, "[assert] FAILED line 4: $rax == 1")) == 1
	})
}

// An ASSERT in an included file stops there, with that file in front.
func TestGDBAssertInIncludedFile(t *testing.T) {
	c := gdbAnnotationController(t)
	root := t.TempDir()
	const main = ".global _start\n_start:\n    mov $1, %eax\n.include \"lib.inc\"\n    mov $60, %eax\n    syscall\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.s"), []byte(main), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "lib.inc"), []byte("    nop\n# ASSERT $eax == 2\n    nop\n"), 0o600))
	c.OpenFolder(root)
	waitUntil(t, 2*time.Second, "folder open", func() bool { return c.Snapshot().FileTree != nil })
	require.NoError(t, c.OpenFile("main.s"))
	c.StartDebug(main, activeTab(c))
	waitUntil(t, 20*time.Second, "entry stop", func() bool {
		s := c.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})

	continueTo(t, c, 3)
	// The log and the tab follow the stop.
	waitUntil(t, 5*time.Second, "the included file in front", func() bool { return c.Snapshot().ActiveTabID == "lib.inc" })
	assert.Len(t, logsWith(c, "[assert] FAILED lib.inc line 2: $eax == 2"), 1, "logs %v", c.Snapshot().Logs)
}

// A register without its $ is the likely mistake in a trace's condition. The
// table says so instead of staying empty.
func TestGDBTraceConditionIsRefused(t *testing.T) {
	const src = ".global _start\n_start:\n    mov $3, %ecx\nagain:\n    nop\n    loop again\n    mov $60, %eax\n    syscall\n"
	c := gdbAnnotationController(t)
	id := activeTab(c)
	c.UpdateTabContent(id, src)
	trace := func(cond string) {
		t.Helper()
		require.NoError(t, c.TraceLine(src, id, TraceSpec{DocID: id, Line: 5, Columns: "rcx", Condition: cond}))
	}
	// A breakpoint on the same line must not hide whose refusal it is.
	require.NoError(t, c.SetBreakpointOptions(id, 4, BreakpointOptions{Disabled: true}))
	trace("rcx < 3")
	waitUntil(t, 20*time.Second, "the refusal", func() bool { return c.Snapshot().Trace.Err != "" })
	assert.Contains(t, c.Snapshot().Trace.Err, `No symbol "rcx" in current context`)
	c.StopDebug()
	waitUntil(t, 5*time.Second, "idle", func() bool { return !c.Snapshot().Busy })

	trace("$rcx < 3")
	waitUntil(t, 20*time.Second, "two rows", func() bool { return len(c.Snapshot().Trace.Rows) == 2 })
	assert.Equal(t, []TraceRow{{Hit: 1, Values: []uint64{2}}, {Hit: 2, Values: []uint64{1}}}, c.Snapshot().Trace.Rows)
	assert.Empty(t, c.Snapshot().Trace.Err)
}

// GDB does not stop at a breakpoint on the instruction the program starts on,
// so the ASSERT there is found by its address once it is bound.
func TestGDBAssertAtTheFirstStop(t *testing.T) {
	const src = ".global _start\n_start:\n# ASSERT $rsp == 0\n    nop\n    mov $60, %eax\n    syscall\n"
	c := gdbAnnotationController(t)
	c.StartDebug(src, activeTab(c))
	waitUntil(t, 20*time.Second, "entry stop", func() bool {
		s := c.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	// The log follows the stop.
	waitUntil(t, 5*time.Second, "the report", func() bool { return len(logsWith(c, "[assert] ")) > 0 })
	assert.Equal(t, []string{"[assert] FAILED line 3: $rsp == 0"}, logsWith(c, "[assert] "), "logs %v", c.Snapshot().Logs)
	assert.Contains(t, c.Snapshot().StatusText, "Assertion failed @ line 3")
}

// openLibc opens a link_libc project whose main starts with a failing ASSERT.
func openLibc(t *testing.T, c *Controller) {
	t.Helper()
	const src = ".global main\nmain:\n# ASSERT $rsp == 0\n    nop\n    xor %eax, %eax\n    ret\n"
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(src), 0o600))
	require.NoError(t, workspace.SaveProjectConfig(dir, workspace.ProjectConfig{Assembler: "gas", EntryFile: "main.s", LinkLibc: true}))
	c.OpenFolder(dir)
	waitUntil(t, 5*time.Second, "the folder", func() bool { return c.Snapshot().ActiveTabID == "main.s" })
}

// A libc build first stops at main, on the temporary breakpoint that runs it
// there, and the ASSERT on it is reported once.
func TestGDBAssertAtTheFirstStopOfALibcBuild(t *testing.T) {
	c := gdbAnnotationController(t)
	openLibc(t, c)
	c.StartDebug(c.Snapshot().ActiveContent, activeTab(c))
	waitUntil(t, 20*time.Second, "the stop at main", func() bool {
		s := c.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	// The log follows the stop.
	waitUntil(t, 5*time.Second, "the report", func() bool { return len(logsWith(c, "[assert] ")) > 0 })
	assert.Equal(t, []string{"[assert] FAILED line 3: $rsp == 0"}, logsWith(c, "[assert] "), "logs %v", c.Snapshot().Logs)
}

// startGDBSession debugs src and waits for the first stop.
func startGDBSession(t *testing.T, c *Controller, src string) {
	t.Helper()
	c.StartDebug(src, c.Snapshot().ActiveTabID)
	waitUntil(t, 20*time.Second, "first stop", func() bool {
		s := c.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
}

// finish runs the stopped program to its end.
func finish(t *testing.T, c *Controller) {
	t.Helper()
	c.StepDebug("continue")
	waitUntil(t, 10*time.Second, "exit", func() bool { return c.Snapshot().DebugState == DebugIdle })
}

// openProject opens a project whose file holds src.
func openProject(t *testing.T, c *Controller, file, src string, cfg workspace.ProjectConfig) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(src), 0o600))
	require.NoError(t, workspace.SaveProjectConfig(dir, cfg))
	c.OpenFolder(dir)
	waitUntil(t, 5*time.Second, "the folder", func() bool { return c.Snapshot().ActiveTabID == file })
	require.Equal(t, cfg.Assembler, string(c.Snapshot().Assembler), "logs %v", c.Snapshot().Logs)
}

// GDB prints nothing for the instruction it is stopped on when the session
// starts, unless a libc build ran to it.
func TestGDBLogAtTheFirstStopPrintsOnce(t *testing.T) {
	const body = "    mov $-1, %rax   # LOG start {$rsp != 0:d} {$rip - $rip} {255} {-1:d} {&msg:s} {{%}}\n" +
		"    nop             # LOG next\n"
	for name, tc := range map[string]struct {
		libc bool
		src  string
	}{
		"ld":   {false, ".data\nmsg: .asciz \"hi\"\n.text\n.global _start\n_start:\n" + body + "    mov $60, %eax\n    syscall\n"},
		"libc": {true, ".data\nmsg: .asciz \"hi\"\n.text\n.global main\nmain:\n" + body + "    mov $0, %eax\n    ret\n"},
	} {
		t.Run(name, func(t *testing.T) {
			c := gdbAnnotationController(t)
			if tc.libc {
				if _, err := exec.LookPath("gcc"); err != nil {
					t.Skip("gcc not available on PATH")
				}
				openProject(t, c, "main.s", tc.src, workspace.ProjectConfig{Assembler: "gas", EntryFile: "main.s", LinkLibc: true})
			}
			startGDBSession(t, c, tc.src)
			finish(t, c)

			assert.Equal(t, []string{"[gdb] start 1 0 0xff -1 hi {%}"}, logsWith(c, "[gdb] start "), "logs %v", c.Snapshot().Logs)
			assert.Len(t, logsWith(c, "[gdb] next"), 1, "logs %v", c.Snapshot().Logs)
		})
	}
}

func TestGDBLogAtTheFirstStopThatCannotBeRead(t *testing.T) {
	c := gdbAnnotationController(t)
	startGDBSession(t, c, ".global _start\n_start:\n    nop   # LOG {8:s}\n    mov $60, %eax\n    syscall\n")

	assert.Len(t, logsWith(c, "[annotation] "), 1, "logs %v", c.Snapshot().Logs)
}

func TestGDBAnnotationsInAnAbsoluteInclude(t *testing.T) {
	for name, tc := range map[string]struct {
		backend   toolchain.Backend
		file, src string // src has a %s for the included file
		inc       string
	}{
		"gas": {
			toolchain.GASBackend{}, "main.s", ".global _start\n_start:\n.include %q\n    mov $60, %%eax\n    syscall\n",
			"    mov $1, %ebx\n    nop   # LOG inside {$ebx:d}\n",
		},
		"clang": {
			toolchain.ClangBackend{}, "main.s", ".global _start\n_start:\n.include %q\n    mov $60, %%eax\n    syscall\n",
			"    mov $1, %ebx\n    nop   # LOG inside {$ebx:d}\n",
		},
		"nasm": {
			toolchain.NASMBackend{}, "main.asm", "section .text\nglobal _start\n_start:\n%%include %q\n    mov eax, 60\n    syscall\n",
			"    mov ebx, 1\n    nop   ; LOG inside {$ebx:d}\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			eng := debug.NewGDBEngine()
			if !eng.Available() || !tc.backend.Available() {
				t.Skip("assembler or gdb not available on PATH")
			}
			c := newTestController(t, config.DefaultConfig(), []toolchain.Backend{tc.backend}, eng)
			inc := filepath.Join(t.TempDir(), "outside.inc")
			require.NoError(t, os.WriteFile(inc, []byte(tc.inc), 0o600))
			src := fmt.Sprintf(tc.src, inc)
			openProject(t, c, tc.file, src, workspace.ProjectConfig{Assembler: string(tc.backend.Kind()), EntryFile: tc.file})

			startGDBSession(t, c, src)
			finish(t, c)

			assert.Len(t, logsWith(c, "[gdb] inside 1"), 1, "logs %v", c.Snapshot().Logs)
			assert.Empty(t, logsWith(c, "[annotation]"))
		})
	}
}
