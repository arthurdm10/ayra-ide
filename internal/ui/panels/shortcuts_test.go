package panels

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubDebugEngine counts the debugger calls the shortcuts trigger. Steps and
// the entry stop answer with EventStopped; Continue leaves the target running.
type stubDebugEngine struct {
	starts, steps, nexts, stepOuts, runToLocs, continues, interrupts, stops atomic.Int32
	writeRegs, toggleFlags, writeMems, setPCs, writeSIMDs                   atomic.Int32
	syscallCatches, contSyscalls, contCalls                                 atomic.Int32
	evalAddr                                                                atomic.Uint64 // address every EvalAddress resolves to
	evalFail                                                                atomic.Bool   // EvalAddress reports an unknown symbol
	ranTo, setPC                                                            atomic.Uint64
	startSnap                                                               debug.Snapshot // the entry stop, when set before Start

	mu          sync.Mutex
	events      chan debug.Event // the current session's channel; nil when none
	watchpoints []debug.Watchpoint
	nextWatchID int
}

func newStubDebugEngine() *stubDebugEngine { return &stubDebugEngine{} }

func (e *stubDebugEngine) stopped() {
	e.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 1}})
}

func (e *stubDebugEngine) sendEvent(ev debug.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.events != nil {
		e.events <- ev
	}
}

func (e *stubDebugEngine) Available() bool { return true }
func (e *stubDebugEngine) Start(context.Context, debug.LaunchSpec) (<-chan debug.Event, error) {
	e.starts.Add(1)
	e.mu.Lock()
	e.events = make(chan debug.Event, 16)
	ch := e.events
	snap := e.startSnap
	e.mu.Unlock()
	if snap.RIP == 0 {
		snap.Line = 1
	}
	e.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: snap})
	return ch, nil
}
func (e *stubDebugEngine) StepInstruction() error { e.steps.Add(1); e.stopped(); return nil }
func (e *stubDebugEngine) NextInstruction() error { e.nexts.Add(1); e.stopped(); return nil }
func (e *stubDebugEngine) Continue() error        { e.continues.Add(1); return nil }
func (e *stubDebugEngine) Interrupt() error       { e.interrupts.Add(1); return nil }
func (e *stubDebugEngine) ReadMemory(uint64, int) ([]byte, error) {
	return nil, nil
}
func (e *stubDebugEngine) ReadMemoryRange(addr uint64, length int) (debug.MemoryRegion, error) {
	return debug.MemoryRegion{Address: addr, Data: make([]byte, length), Valid: make([]bool, length)}, nil
}
func (e *stubDebugEngine) EvalAddress(string) (uint64, error) {
	if e.evalFail.Load() {
		return 0, errors.New(`No symbol "nosuch" in current context.`)
	}
	return e.evalAddr.Load(), nil
}
func (e *stubDebugEngine) CheckExpr(expr string) error {
	if strings.Contains(expr, "f()") {
		return debug.ErrMayCall
	}
	_, err := e.EvalAddress(expr)
	return err
}
func (e *stubDebugEngine) SetBreakpoints([]debug.Breakpoint) error { return nil }
func (e *stubDebugEngine) BreakpointsAt(uint64) []debug.Breakpoint { return nil }
func (e *stubDebugEngine) SetAddressBreakpoints([]uint64) error    { return nil }
func (e *stubDebugEngine) SetDisassemblyFlavor(string) error       { return nil }
func (e *stubDebugEngine) WriteRegister(string, uint64) error {
	e.writeRegs.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) ToggleFlag(string) error {
	e.toggleFlags.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) WriteMemory(uint64, []byte) error {
	e.writeMems.Add(1)
	return nil
}
func (e *stubDebugEngine) SetNextInstruction(a uint64) error {
	e.setPC.Store(a)
	e.setPCs.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) WriteSIMDLane(string, string, int, string) error {
	e.writeSIMDs.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) AddWatchpoint(spec debug.WatchpointSpec) (debug.Watchpoint, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.watchpoints) >= debug.MaxHardwareWatchpoints {
		return debug.Watchpoint{}, debug.ErrWatchpointLimit
	}
	e.nextWatchID++
	wp := debug.Watchpoint{ID: e.nextWatchID, Spec: spec, Wrapped: "*(unsigned long*)&(" + spec.Expr + ")"}
	e.watchpoints = append(e.watchpoints, wp)
	return wp, nil
}
func (e *stubDebugEngine) RemoveWatchpoint(id int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, w := range e.watchpoints {
		if w.ID == id {
			e.watchpoints = append(e.watchpoints[:i], e.watchpoints[i+1:]...)
			return nil
		}
	}
	return nil
}
func (e *stubDebugEngine) Watchpoints() []debug.Watchpoint {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]debug.Watchpoint, len(e.watchpoints))
	copy(out, e.watchpoints)
	return out
}
func (e *stubDebugEngine) SetSyscallCatch(bool) error {
	e.syscallCatches.Add(1)
	return nil
}
func (e *stubDebugEngine) ContinueUntilSyscall() error {
	e.contSyscalls.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) ContinueUntilExit() error { e.stopped(); return nil }
func (e *stubDebugEngine) ContinueUntilCall() error {
	e.contCalls.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) SetRecording(bool) error { return nil }
func (e *stubDebugEngine) ReverseStepInstruction() error {
	e.steps.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) ReverseNextInstruction() error {
	e.nexts.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) ReverseContinue() error {
	e.continues.Add(1)
	return nil
}
func (e *stubDebugEngine) StepOut() error {
	e.stepOuts.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) RunToLocation(debug.Breakpoint) error {
	e.runToLocs.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) RunToAddress(a uint64) error { e.ranTo.Store(a); return nil }
func (e *stubDebugEngine) EvalConsole(string) error    { return nil }
func (e *stubDebugEngine) Stop() {
	e.stops.Add(1)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.events != nil {
		close(e.events)
		e.events = nil
	}
}

// TestDebugShortcutsFireWithEditorFocused delivers the debug keys through the
// router while the code editor holds focus, the way a user presses them, and
// checks each reaches its debugger action.
func TestDebugShortcutsFireWithEditorFocused(t *testing.T) {
	dbg := newStubDebugEngine()
	ctrl := app.NewController(config.DefaultConfig(), "", "",
		[]toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, dbg, nil)
	defer ctrl.Close()
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
	press := func(name key.Name, mods key.Modifiers) {
		router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
		frame()
	}
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(hangLimit)
		for !cond() {
			require.False(t, time.Now().After(deadline), "timed out waiting for %s", what)
			time.Sleep(5 * time.Millisecond)
			frame()
		}
	}
	inState := func(s app.DebugState) func() bool {
		return func() bool { return ctrl.Snapshot().DebugState == s }
	}

	frame()
	router.Source().Execute(key.FocusCmd{Tag: shell.editor})
	frame()
	require.True(t, router.Source().Focused(shell.editor), "code editor did not take focus")

	press("F9", 0)
	assert.True(t, ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 0), "F9 did not toggle a breakpoint on the caret line")

	press("F5", 0)
	waitFor("F5 to start a session", inState(app.DebugStopped))
	require.Equal(t, int32(1), dbg.starts.Load(), "starts")

	// Shift+F11 when StepOut is Disabled logs the reason and does not call StepOut.
	press("F11", key.ModShift)
	waitFor("Shift+F11 disabled reason logged", func() bool {
		for _, ln := range ctrl.Snapshot().Logs {
			if ln == "[debug] step out unavailable: no caller frame available" {
				return true
			}
		}
		return false
	})
	require.Zero(t, dbg.stepOuts.Load(), "stepOuts when disabled")

	// Ctrl+F10 triggers RunToLocation.
	press("F10", key.ModCtrl)
	waitFor("Ctrl+F10 RunToLocation", func() bool { return dbg.runToLocs.Load() == 1 })

	press("F11", 0)
	waitFor("F11 step", func() bool { return dbg.steps.Load() == 1 && inState(app.DebugStopped)() })
	press("F10", 0)
	waitFor("F10 next", func() bool { return dbg.nexts.Load() == 1 && inState(app.DebugStopped)() })

	press("`", key.ModCtrl)
	assert.True(t, router.Source().Focused(&shell.consoleInput), "Ctrl+` did not focus Program Input")
	router.Source().Execute(key.FocusCmd{Tag: shell.editor})
	frame()

	press("F5", 0)
	waitFor("F5 to continue", func() bool { return dbg.continues.Load() == 1 && inState(app.DebugRunning)() })
	press("F6", 0)
	waitFor("F6 interrupt", func() bool { return dbg.interrupts.Load() == 1 })

	press("F5", key.ModShift)
	waitFor("Shift+F5 stop", func() bool { return dbg.stops.Load() >= 1 && inState(app.DebugIdle)() })
}

// TestRestartShortcutRestartsSession checks Ctrl+Shift+F5 stops the live
// session and starts a new one.
func TestRestartShortcutRestartsSession(t *testing.T) {
	dbg := newStubDebugEngine()
	ctrl := app.NewController(config.DefaultConfig(), "", "",
		[]toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, dbg, nil)
	defer ctrl.Close()
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
	frame()
	router.Source().Execute(key.FocusCmd{Tag: shell.editor})
	frame()

	router.Queue(key.Event{Name: "F5", State: key.Press})
	frame()
	waitUntilTrue(t, "session stopped", func() bool {
		frame()
		return ctrl.Snapshot().DebugState == app.DebugStopped
	})

	router.Queue(key.Event{Name: "F5", Modifiers: key.ModCtrl | key.ModShift, State: key.Press})
	frame()
	waitUntilTrue(t, "restart", func() bool { return dbg.starts.Load() == 2 && dbg.stops.Load() >= 1 })
}

// hangLimit ends a wait that will never succeed. Only a hang takes this long, even
// with the race detector on a busy machine, and a shard has time for many of them
// before its own timeout hides which tests failed.
const hangLimit = 10 * time.Second

func waitUntilTrue(t testing.TB, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(hangLimit)
	for !cond() {
		require.False(t, time.Now().After(deadline), "timed out waiting for %s", what)
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFormatDocumentCommandFormatsLoadedTab(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte("_start:\nmov rax,1\n"), 0o600))
	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "main.s opened", func() bool { return ctrl.Snapshot().ActiveTabID == "main.s" })
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	t.Cleanup(shell.Close)

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
	frame()

	gtx := newTestLayoutContext(&ops, &router, 1280, 800)
	require.True(t, shell.dispatch(gtx, app.CmdFormatDocument, ctrl.Snapshot()), "dispatch(CmdFormatDocument) = false, want true after changing text")
	frame()
	want := "_start:\nmov     rax, 1\n"
	require.Equal(t, want, ctrl.Snapshot().ActiveContent, "controller content")
	got := shell.editor.Text()
	require.Equal(t, want, got, "editor text = %q, want %q (the editor must reload)", got, want)
}

func TestToggleMachineCodeCommandTogglesListing(t *testing.T) {
	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	t.Cleanup(shell.Close)

	var router input.Router
	var ops op.Ops
	gtx := newTestLayoutContext(&ops, &router, 1280, 800)
	shell.dispatch(gtx, app.CmdToggleListing, ctrl.Snapshot())
	require.True(t, ctrl.Snapshot().ShowListing, "ShowListing = false after Toggle Machine-Code Bytes")
	shell.dispatch(gtx, app.CmdToggleListing, ctrl.Snapshot())
	require.False(t, ctrl.Snapshot().ShowListing, "ShowListing = true after toggling twice")
}

// TestWorkflowShortcutsFireWithEditorFocused sends the Milestone 9a chords
// through the router with the code editor focused: Rename Symbol, Format
// Document, Edit Breakpoint and Toggle Breakpoint Enabled.
func TestWorkflowShortcutsFireWithEditorFocused(t *testing.T) {
	dir := t.TempDir()
	src := "_start:\nmov rax,1\n    jmp _start\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(src), 0o600))
	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "main.s opened", func() bool { return ctrl.Snapshot().ActiveTabID == "main.s" })
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	t.Cleanup(shell.Close)

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
	press := func(name key.Name, mods key.Modifiers) {
		router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
		frame()
	}
	focusEditor := func(caret int) {
		router.Source().Execute(key.FocusCmd{Tag: shell.editor})
		frame()
		shell.editor.SetCaret(caret, caret)
		frame()
		require.True(t, router.Source().Focused(shell.editor), "code editor did not take focus")
	}
	frame()

	// F2 with the caret on _start (line 3) opens the rename prompt.
	focusEditor(len("_start:\nmov rax,1\n    jmp ") + 2)
	press("F2", 0)
	require.Equal(t, explorerModeRenameSymbol, shell.explorer.mode, "F2")
	require.Equal(t, "_start", shell.explorer.symbolName, "F2")
	router.Source().Execute(key.FocusCmd{Tag: &shell.regFocus}) // as in TestEscapeOrderKeepsExplorerPrompt
	frame()
	frame()
	// Escape dismisses signature help or a hover first, then the prompt.
	for range 3 {
		if press(key.NameEscape, 0); !shell.explorerPromptOpen() {
			break
		}
	}
	require.False(t, shell.explorerPromptOpen(), "Escape did not close the rename prompt")

	// Shift+Alt+F formats the document.
	focusEditor(0)
	press("F", key.ModShift|key.ModAlt)
	want := "_start:\nmov     rax, 1\n    jmp     _start\n"
	require.Equal(t, want, ctrl.Snapshot().ActiveContent, "Shift+Alt+F: content")

	// Alt+F9 opens the breakpoint dialog on the caret line; Escape closes it.
	focusEditor(len("_start:\n"))
	press("F9", key.ModAlt)
	require.True(t, shell.bpDialog.IsOpen(), "Alt+F9 did not open the breakpoint dialog")
	press(key.NameEscape, 0) // a modal dialog takes the first Escape
	require.False(t, shell.bpDialog.IsOpen(), "Escape did not close the breakpoint dialog")

	// Ctrl+F9 disables the breakpoint on the caret line.
	ctrl.ToggleBreakpoint("main.s", 1)
	focusEditor(len("_start:\n"))
	press("F9", key.ModCtrl)
	opts := ctrl.Snapshot().BreakpointOpts[2]
	require.True(t, opts.Disabled, "Ctrl+F9: options on line 2 = %+v, want Disabled", opts)
}
