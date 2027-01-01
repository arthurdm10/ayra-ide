package panels

import (
	"fmt"
	"path/filepath"
	"strings"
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

// frameScenario is one state of the whole shell whose frame cost is guarded.
// The allocation gate and the benchmarks walk the same table, so what is gated
// is what is timed. A budget is the measured count plus 10%.
type frameScenario struct {
	name         string
	setup        func(tb testing.TB) *testShell // reaches the state and requires that it was reached
	step         func(ts *testShell, i int)     // optional; runs before frame i
	headlessOnly bool                           // step needs the test router or the test window size
	atRest       bool                           // once settled, the shell must not ask for a frame
	budget       float64                        // allocations one frame may make; 0 means not gated
}

const typingLine = ".intel_syntax noprefix\n" // what precedes the typed text in largeSource

var frameScenarios = []frameScenario{
	{
		name:   "idle",
		setup:  func(tb testing.TB) *testShell { return newTestShell(tb, nil) },
		atRest: true,
		budget: 833,
	},
	{
		name:   "editor-large",
		setup:  largeEditor,
		atRest: true,
		budget: 952,
	},
	{
		name: "editor-folded",
		setup: func(tb testing.TB) *testShell {
			ts := newTestShell(tb, nil)
			text := strings.Repeat("f:\n    nop\n    ret\n", 2_000)
			ts.shell.editor.SetText(text)
			ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, text)
			ts.shell.rehighlight()
			ts.shell.foldFunctions(0)
			ts.settle()
			require.Greater(tb, ts.shell.folds.shown, 10, "folded lines on screen")
			return ts
		},
		atRest: true,
		budget: 797,
	},
	{
		name: "editor-typing",
		setup: func(tb testing.TB) *testShell {
			ts := largeEditor(tb)
			ts.focus(ts.shell.editor)
			ts.shell.editor.SetCaret(len(typingLine), len(typingLine))
			ts.settle()
			ts.router.Queue(key.EditEvent{Range: key.Range{Start: len(typingLine), End: len(typingLine)}, Text: "z"})
			ts.frame()
			require.True(tb, strings.HasPrefix(ts.shell.editor.Text(), typingLine+"z"), "typing does not reach the editor")
			return ts
		},
		step: func(ts *testShell, i int) {
			// Type over one character, so the source stays the same size and a
			// frame costs the same however long the run is.
			at, text := len(typingLine), "a"
			if i%2 == 1 {
				text = "b"
			}
			ts.router.Queue(key.EditEvent{Range: key.Range{Start: at, End: at + 1}, Text: text})
		},
		headlessOnly: true,
		budget:       1_332,
	},
	{
		name: "debug-stopped",
		setup: func(tb testing.TB) *testShell {
			ts := newTestShell(tb, nil)
			snap := liveSnap(0x401005)
			for _, name := range strings.Fields("RAX RBX RCX RDX RSI RDI RBP RSP R8 R9 R10 R11 R12 R13 R14 R15") {
				snap.Registers = append(snap.Registers, debug.RegisterEntry{Name: name, Value: 0x42})
			}
			for i := range 32 {
				snap.Stack = append(snap.Stack, debug.StackSlot{Offset: i * 8, Address: 0x7ffc0000 + uint64(i)*8, Value: uint64(i)})
			}
			snap.RSP = snap.Stack[0].Address
			for i, name := range []string{"factorial", "main"} {
				f := debug.CallFrame{Func: name, Low: snap.Stack[4*i].Address, ReturnSlot: snap.Stack[4*i+3].Address, ReturnAddr: 0x401012, ReturnSym: "main+0x12"}
				for j, kind := range []debug.SlotKind{debug.SlotLocal, debug.SlotLocal, debug.SlotLocal, debug.SlotReturn} {
					f.Slots = append(f.Slots, debug.SlotLabel{Addr: f.Low + uint64(j)*8, Kind: kind})
				}
				snap.Frames = append(snap.Frames, f)
			}
			startStoppedWithRichSnap(tb, ts, snap)
			ts.settle()
			require.Equal(tb, app.DebugStopped, ts.ctrl.Snapshot().DebugState)
			return ts
		},
		atRest: true,
		budget: 991,
	},
	{
		// A machine in 16-bit code, with its text screen.
		name: "debug-machine",
		setup: func(tb testing.TB) *testShell {
			ts := newTestShell(tb, nil)
			startStoppedWithRichSnap(tb, ts, machineSnap())
			ts.shell.activeInspectorTab = inspectorTabScreen
			ts.settle()
			require.Contains(tb, labels(&ts.router), "16-bit real")
			require.Contains(tb, labels(&ts.router), "Hello")
			return ts
		},
		atRest: true,
		budget: 999,
	},
	{
		// The banner of a syscall, a preview in every row, and a card.
		name: "debug-explained",
		setup: func(tb testing.TB) *testShell {
			ts := newTestShell(tb, nil)
			ts.w = 1920
			snap := pointerRegs(0x0f, 0x05)
			for i := range snap.Registers {
				r := &snap.Registers[i]
				name := r.Name
				*r = snap.Registers[4]
				r.Name = name
			}
			snap.SyscallCall = writeCall()
			startStoppedWithRichSnap(tb, ts, snap)
			ts.focus(&ts.shell.regValRows[4])
			ts.settle()
			require.Contains(tb, labels(&ts.router), greetingCard)
			require.Contains(tb, labels(&ts.router), greetingPreview)
			require.Contains(tb, labels(&ts.router), "SYSCALL")
			return ts
		},
		atRest: true,
		budget: 997,
	},
	{
		// A Watch tab with more values than fit.
		name: "debug-values",
		setup: func(tb testing.TB) *testShell {
			exprs := make([]string, app.MaxValues)
			for i := range exprs {
				exprs[i] = fmt.Sprintf("[rsi+%d]", i)
			}
			ts := valueShell(tb, exprs...)
			require.Contains(tb, labels(&ts.router), "VALUES")
			require.Contains(tb, labels(&ts.router), "[rsi+3]")
			return ts
		},
		atRest: true,
		budget: 993,
	},
	{
		name:   "disasm",
		setup:  mainDisasm,
		atRest: true,
		budget: 464,
	},
	{
		name: "cfg",
		setup: func(tb testing.TB) *testShell {
			ts := mainDisasm(tb)
			ts.command(app.CmdBinaryGraph)
			waitGraph(tb, ts.ctrl)
			ts.settle()
			require.True(tb, ts.shell.cfg.active, "graph not shown")
			return ts
		},
		atRest: true,
		budget: 327,
	},
	{
		name: "learn",
		setup: func(tb testing.TB) *testShell {
			ts, _ := newLearnTestShell(tb, nil)
			ts.startLesson("first-program", "Your first program")
			ts.shell.openLearn()
			ts.settle()
			tut := ts.shell.shownTutorial(ts.ctrl.Snapshot())
			require.NotNil(tb, tut, "the Learn tab is not shown")
			require.NotNil(tb, tut.Active, "no lesson shown")
			return ts
		},
		atRest: true,
		budget: 684,
	},
	{
		// A short inspector column measures the register rows.
		name: "debug-short",
		setup: func(tb testing.TB) *testShell {
			ts := memoryShell(tb, 1280, 800, 2.5, longRegs, changedReg(0))
			require.True(tb, ts.shell.regCols.compact, "the registers show every column")
			require.Greater(tb, ts.shell.inspectorSplit.Ratio, float32(0.52), "the divider did not move")
			return ts
		},
		atRest: true,
		budget: 544,
	},
	{
		name:  "resize",
		setup: func(tb testing.TB) *testShell { return newTestShell(tb, nil) },
		step: func(ts *testShell, i int) {
			ts.w, ts.h = 1280, 800
			if i%2 == 1 {
				ts.w, ts.h = 1100, 700
			}
		},
		headlessOnly: true,
		budget:       806,
	},
}

// run returns a func that takes the scenario's next step and lays out one frame.
func (sc frameScenario) run(ts *testShell) func() {
	i := 0
	return func() {
		if sc.step != nil {
			sc.step(ts, i)
			i++
		}
		ts.frame()
	}
}

// largeEditor shows a source of 50,000 lines.
func largeEditor(tb testing.TB) *testShell {
	ts := newTestShell(tb, nil)
	text := largeSource(50_000)
	ts.shell.editor.SetText(text)
	ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, text)
	ts.settle()
	require.True(tb, ts.shell.editor.Text() == text, "source not loaded") // no diff of 50,000 lines
	return ts
}

// largeSource returns an Intel-syntax GAS source of n lines, with a label every
// 100 lines.
func largeSource(n int) string {
	var b strings.Builder
	b.WriteString(typingLine)
	for i := 1; i < n; i++ {
		if i%100 == 0 {
			fmt.Fprintf(&b, "label%d:\n", i)
		} else {
			fmt.Fprintf(&b, "    mov rax, %d\n", i)
		}
	}
	return b.String()
}

// frameDueNow reports whether the router was asked for a frame that is already
// due. A caret blink asks for a later one and does not count. Reading clears
// the request.
func frameDueNow(r *input.Router) bool {
	at, ok := r.WakeupTime()
	return ok && !at.After(time.Now())
}

func TestFrameDueNow(t *testing.T) {
	var r input.Router
	assert.False(t, frameDueNow(&r), "nothing asked")
	r.Source().Execute(op.InvalidateCmd{})
	assert.True(t, frameDueNow(&r), "a frame asked for now")
	r.Source().Execute(op.InvalidateCmd{At: time.Now().Add(time.Hour)})
	assert.False(t, frameDueNow(&r), "a frame asked for in an hour")
}

func TestShellFrameAllocs(t *testing.T) {
	if raceEnabled() {
		t.Log("not measured: the race detector changes allocation counts")
		return
	}
	for _, sc := range frameScenarios {
		t.Run(sc.name, func(t *testing.T) {
			ts := sc.setup(t)
			frame := sc.run(ts)
			for range 4 {
				frame()
			}
			if sc.atRest {
				frameDueNow(&ts.router) // clears earlier requests
				before := ts.redraws.Load()
				frame()
				assert.False(t, frameDueNow(&ts.router), "%s: a settled shell asked for another frame", sc.name)
				assert.Equal(t, before, ts.redraws.Load(), "%s: a settled shell had its controller ask for another frame", sc.name)
			}
			// Whole cycles of every step. More runs give the same counts, and a
			// frame of editor-typing takes half a second.
			got := testing.AllocsPerRun(16, frame)
			t.Logf("%s: %v allocations per frame, budget %v", sc.name, got, sc.budget)
			if sc.budget > 0 {
				assert.LessOrEqual(t, got, sc.budget,
					"%s allocates more per frame than its budget; if the change needs it, raise the budget in frameScenarios", sc.name)
			}
		})
	}
}

func BenchmarkShellFrame(b *testing.B) {
	for _, sc := range frameScenarios {
		b.Run(sc.name, func(b *testing.B) {
			frame := sc.run(sc.setup(b))
			for range 4 {
				frame()
			}
			b.ReportAllocs()
			for b.Loop() {
				frame()
			}
		})
	}
}

// BenchmarkCaretMove times a frame that moves the caret one character, with the
// caret on a word or a register that nearly every line uses.
func BenchmarkCaretMove(b *testing.B) {
	for _, lines := range []int{5_000, 50_000} {
		for _, on := range []string{"mov", "rax"} {
			b.Run(fmt.Sprintf("%s-%d", on, lines), func(b *testing.B) {
				ts := newTestShell(b, nil)
				text := largeSource(lines)
				ts.shell.editor.SetText(text)
				ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, text)
				ts.settle()
				ts.moveCaretInto(on)
				keys := []key.Name{key.NameRightArrow, key.NameLeftArrow}
				b.ReportAllocs()
				for i := 0; b.Loop(); i++ {
					ts.press(keys[i%2], 0)
				}
			})
		}
	}
}

// BenchmarkInsert times a frame that inserts a character or a line at either end
// of a large source. Unlike editor-typing, it makes all below the edit move.
func BenchmarkInsert(b *testing.B) {
	for _, end := range []string{"start", "end"} {
		for _, kind := range []struct{ name, text string }{{"letter", "x"}, {"line", "\n"}, {"space", " "}} {
			b.Run(end+"-"+kind.name, func(b *testing.B) {
				ts := largeEditor(b)
				ts.focus(ts.shell.editor)
				at := len(typingLine)
				if end == "end" {
					at = ts.shell.editor.Len()
				}
				ts.shell.editor.SetCaret(at, at)
				ts.settle()
				edit := func(from, to int, text string) {
					ts.router.Queue(key.EditEvent{Range: key.Range{Start: from, End: to}, Text: text})
					ts.frame()
				}
				size := ts.shell.editor.Len()
				edit(at, at, kind.text) // the first key after a jump lays out the whole text
				require.Equal(b, size+1, ts.shell.editor.Len(), "typing does not reach the editor")
				edit(at, at+1, "")
				require.Equal(b, size, ts.shell.editor.Len(), "the character is not deleted")
				b.ReportAllocs()
				for b.Loop() {
					edit(at, at, kind.text)
					b.StopTimer()
					edit(at, at+1, "")
					b.StartTimer()
				}
			})
		}
	}
}

// BenchmarkShellFirstFrame times what the UI adds to startup: a controller, a
// shell and its first frame.
func BenchmarkShellFirstFrame(b *testing.B) {
	cfgPath := filepath.Join(b.TempDir(), "config.json")
	b.ReportAllocs()
	for b.Loop() {
		ts := &testShell{t: b, dbg: newStubDebugEngine(), cfgPath: cfgPath, w: 1280, h: 800}
		ts.ctrl = app.NewController(config.DefaultConfig(), cfgPath, "",
			[]toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, ts.dbg, nil)
		ts.shell = NewShell(ts.ctrl, uitheme.NewFontRegistry())
		ts.frame()
		b.StopTimer()
		ts.shell.Close()
		ts.ctrl.Close()
		b.StartTimer()
	}
}
