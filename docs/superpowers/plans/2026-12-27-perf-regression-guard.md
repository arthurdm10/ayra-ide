# Performance Regression Guard Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `make ci` fails when a frame of the whole IDE allocates more than its budget or a settled shell keeps asking for frames, and two on-demand targets print frame timings for comparing commits.

**Architecture:** One table of whole-shell scenarios in `internal/ui/panels` drives three runners: an allocation test (the gate), headless layout benchmarks, and a benchmark that draws in a real window. All of it is test code built on the existing `testShell` harness; no production file changes.

**Tech Stack:** Go 1.27 (`b.Loop()`, `testing.AllocsPerRun`), Gio v0.10.3 (`io/input.Router`, `app.Window`), testify, GNU Make.

**Spec:** `docs/superpowers/specs/2026-12-27-perf-regression-guard-design.md`

## Global Constraints

- No production code changes and no new `go.mod` dependency. Every new file is a `_test.go` file in `internal/ui/panels`.
- Tests use testify only: `require` where the test cannot continue, `assert` otherwise. Never `t.Error*`, `t.Fatal*`, `t.Fail*` (`make lint` rejects them, on `testing.B` and `testing.TB` too).
- Keep testify out of `testing.AllocsPerRun` closures and benchmark loops.
- Never call `Skip`: `make ci` fails on a skipped test. Where a test cannot measure, it logs `not measured: ...` and returns.
- A test that measures allocations has `Allocs` in its function name.
- Build and test with `-tags novulkan`.
- Before editing a `.go` file, use the `use-modern-go` skill as `AGENTS.md` requires.
- Commit messages follow the repo's `type(scope): summary` style.
- No `CHANGELOG.md` entry: nothing a user sees changes.
- If `go test -v` prints only a one-line summary in your shell, build the test binary (`go test -tags novulkan -c -o <tmp>/panels.test ./internal/ui/panels`) and run it from `internal/ui/panels` with `-test.v` to read logged numbers.

## Review Focus

1. **The gate is switched off without anyone noticing** (a test renamed, the `-run` pattern drifting): `make perf` must fail when no allocation test ran. Pinned in Task 3, Step 4.
2. **The race detector is on through the environment** (`GOFLAGS=-race`): `make perf` must fail, not pass unmeasured. Pinned in Task 3, Step 4.
3. **A budget fails with no code change** because a background goroutine allocated during the measurement: twenty runs in a row must pass before a budget is kept. Pinned in Task 2, Step 6.
4. **The benchmark window is never shown** (other workspace, no display): `make bench-window` must fail within seconds with a message, not hang. Pinned in Task 4, Step 5.
5. **A scenario no longer shows what its name says** (the graph did not build, a lesson id changed), so the gate measures an empty panel: every setup requires its state. Pinned in Task 1, Step 1.
6. **Counts differ on another machine** (other fonts): the failure message must print the measured count and say where the budget lives. Pinned in Task 2, Step 2.

---

### Task 1: Scenario table and layout benchmarks

**Files:**
- Create: `internal/ui/panels/shell_bench_test.go`
- Modify (signatures only, `*testing.T` → `testing.TB`): `internal/ui/panels/harness_test.go` (`testShell.t`, `newTestShell`, `newTestShellWithThemes`), `learn_test.go` (`newLearnTestShell`), `live_edit_test.go` (`startStoppedWithRichSnap`), `main_tab_test.go` (`openedBinary`, `mainDisasm`), `shortcuts_test.go` (`waitUntilTrue`), `static_disasm_test.go` (`waitAnalysis`), `cfg_view_test.go` (`buildCFGBinary`, `waitGraph`)

**Interfaces:**
- Consumes: the helpers above, `(*testShell).frame/settle/command/focus/startLesson`, `liveSnap(rip uint64) debug.Snapshot`, `raceEnabled() bool`.
- Produces:

```go
// frameScenario is one state of the whole shell whose frame cost is guarded.
type frameScenario struct {
	name         string
	setup        func(tb testing.TB) *testShell // reaches the state and requires that it was reached
	step         func(ts *testShell, i int)     // optional; runs before frame i
	headlessOnly bool                           // step needs the test router or the test window size
	atRest       bool                           // once settled, the shell must not ask for a frame
	budget       float64                        // allocations one frame may make; 0 means not gated
}

var frameScenarios []frameScenario

// run returns a func that takes the scenario's next step and lays out one frame.
func (sc frameScenario) run(ts *testShell) func()

// largeSource returns an Intel-syntax GAS source of n lines: ".intel_syntax noprefix",
// then instructions with a label every 100 lines.
func largeSource(n int) string
```

The rows, in this order:

| `name` | `setup` reaches, and requires | `step` | `headlessOnly` | `atRest` |
|---|---|---|---|---|
| `idle` | `newTestShell(tb, nil)` | none | false | true |
| `editor-large` | `largeSource(50_000)` set with `editor.SetText` and `ctrl.UpdateTabContent(shell.loadedTabID, text)`, then `settle`; requires `editor.Text()` equals the source | none | false | true |
| `editor-typing` | as `editor-large`, then `focus(shell.editor)` and the caret at the start of line 2 | queue `key.EditEvent{Range: {at, at}, Text: "a"}` with `at` = start of line 2 + `i` | true | false |
| `debug-stopped` | `startStoppedWithRichSnap` with `liveSnap(0x401005)` plus 16 registers (RAX to R15) and 32 stack slots, then `settle`; requires `DebugState == app.DebugStopped` | none | false | true |
| `disasm` | `mainDisasm(tb)` | none | false | true |
| `cfg` | `mainDisasm(tb)`, `command(app.CmdBinaryGraph)`, `waitGraph`, `settle`; requires `shell.cfg.active` | none | false | true |
| `learn` | `newLearnTestShell(tb, nil)`, `startLesson("first-program", "Your first program")` | none | false | true |
| `resize` | `newTestShell(tb, nil)` | `ts.w, ts.h` = 1280×800 for even `i`, 1100×700 for odd | true | false |

- [ ] **Step 1: Write the benchmarks and the table they need**

In `shell_bench_test.go`: the type, the table, `run`, `largeSource`, and

```go
func BenchmarkShellFrame(b *testing.B)      // b.Run per row: setup, 4 warm frames, b.ReportAllocs(), for b.Loop() { frame() }
func BenchmarkShellFirstFrame(b *testing.B) // per iteration: new controller, new font registry, NewShell, one frame
```

`BenchmarkShellFirstFrame` must not use `newTestShell`: its cleanups would pile up until the benchmark ends. It builds the controller and shell as `newTestShellWithThemes` does, with one `b.TempDir()` made before the loop, and closes both inside the loop between `b.StopTimer()` and `b.StartTimer()`.

- [ ] **Step 2: Run to see it fail to compile**

Run: `go vet -tags novulkan ./internal/ui/panels`
Expected: errors such as `cannot use b (variable of type *testing.B) as *testing.T value in argument to newTestShell`.

- [ ] **Step 3: Change the helper signatures listed under Files to `testing.TB`**

Bodies do not change. Every existing caller passes a `*testing.T`, which satisfies `testing.TB`.

- [ ] **Step 4: Run every row once**

Run: `go test -tags novulkan -run '^$' -bench 'BenchmarkShell' -benchtime 20x ./internal/ui/panels`
Expected: one result line per row (`BenchmarkShellFrame/idle-N` … `BenchmarkShellFrame/resize-N`) and `BenchmarkShellFirstFrame-N`, each with `ns/op` and `allocs/op`, and `PASS`.

- [ ] **Step 5: Run the package's tests to prove the signature change broke nothing**

Run: `go test -tags novulkan -count=1 ./internal/ui/panels`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add docs/superpowers/specs/2026-12-27-perf-regression-guard-design.md docs/superpowers/plans/2026-12-27-perf-regression-guard.md
git commit -m "docs: design and plan for the performance regression guard"
git add internal/ui/panels
git commit -m "test(panels): benchmark a frame of the whole shell per scenario"
```

---

### Task 2: The allocation and idle gate

**Files:**
- Modify: `internal/ui/panels/shell_bench_test.go`
- Modify: `internal/ui/panels/learn_test.go:759` (rename `TestProseLayoutDoesNotAllocate` → `TestProseLayoutAllocs`)
- Modify: `internal/ui/panels/coverage_inlays_test.go:91` (rename `TestPlaceInlaysDoesNotScaleWithDocument` → `TestPlaceInlaysAllocs`)

**Interfaces:**
- Consumes: `frameScenarios`, `frameScenario.run` from Task 1.
- Produces:

```go
// frameDueNow reports whether the router was asked for a frame that is already
// due. A caret blink asks for a later one and does not count. Reading clears the request.
func frameDueNow(r *input.Router) bool

func TestFrameDueNow(t *testing.T)
func TestShellFrameAllocs(t *testing.T)
```

- [ ] **Step 1: Write `TestFrameDueNow`**

Three cases on a fresh `input.Router`, each through `r.Source().Execute`:

```go
assert.False(t, frameDueNow(&r), "nothing asked")
// after op.InvalidateCmd{}:
assert.True(t, frameDueNow(&r), "a frame asked for now")
// after op.InvalidateCmd{At: time.Now().Add(time.Hour)}:
assert.False(t, frameDueNow(&r), "a frame asked for in an hour")
```

Run: `go test -tags novulkan -run TestFrameDueNow ./internal/ui/panels`. Expected: FAIL, `undefined: frameDueNow`. Then implement it with `r.WakeupTime()` and run again. Expected: PASS.

- [ ] **Step 2: Write `TestShellFrameAllocs` with every `budget` set to 1**

One subtest per row:

```go
ts := sc.setup(t)
frame := sc.run(ts)
for range 4 { frame() }                 // warm
if raceEnabled() {                      // the rows still run under the race detector
	t.Log("not measured: the race detector changes allocation counts")
	return
}
if sc.atRest {
	frameDueNow(&ts.router)             // clear
	frame()
	assert.False(t, frameDueNow(&ts.router), "%s: a settled shell asked for another frame", sc.name)
}
got := testing.AllocsPerRun(50, frame)
t.Logf("%s: %v allocations per frame, budget %v", sc.name, got, sc.budget)
if sc.budget > 0 {
	assert.LessOrEqual(t, got, sc.budget,
		"%s allocates more per frame than its budget; if the change needs it, raise the budget in frameScenarios", sc.name)
}
```

- [ ] **Step 3: Run it to see the gate fail**

Run: `go test -tags novulkan -run TestShellFrameAllocs -count=1 -v ./internal/ui/panels`
Expected: FAIL on every row whose frame allocates more than once, each message naming the row. This proves the gate can fail.

If a row marked `atRest` fails the idle assertion here, on the unchanged tree, find the `op.InvalidateCmd` that fires. If it is an animation that is meant to run in that state, set `atRest: false` with a comment naming it. If it fires unconditionally, leave the product code alone, set `atRest: false` with a comment, and add it to the tech-debt entry of Task 3 as a redraw loop to fix.

- [ ] **Step 4: Set the budgets**

Run the test five times (`-count=5 -v`) and take each row's lowest and highest logged count.
- Highest minus lowest is 2 or less: `budget` = the larger of `ceil(highest × 1.1)` and `highest + 2`.
- Otherwise: `budget: 0` with the comment `// not gated: the count varies (<lowest> to <highest>)`, and a line for the tech-debt entry of Task 3.

- [ ] **Step 5: Rename the two existing tests**

`TestProseLayoutDoesNotAllocate` → `TestProseLayoutAllocs`, `TestPlaceInlaysDoesNotScaleWithDocument` → `TestPlaceInlaysAllocs`. Nothing else refers to the names.

- [ ] **Step 6: Prove the gate does not flake, with and without the race detector**

Run: `go test -tags novulkan -run 'TestShellFrameAllocs|TestFrameDueNow' -count=20 ./internal/ui/panels`
Expected: `ok`. A failure means a budget is too tight for a count that varies: apply the "otherwise" rule of Step 4 to that row and run again.

Run: `go test -race -tags novulkan -run 'TestShellFrameAllocs|TestFrameDueNow' -count=1 -v ./internal/ui/panels`
Expected: PASS, with `not measured` logged for each row and no `SKIP`.

- [ ] **Step 7: Commit**

```bash
git add internal/ui/panels
git commit -m "test(panels): gate frame allocations and idle redraws per scenario"
```

---

### Task 3: `make perf` in the gate, and `make bench`

**Files:**
- Modify: `Makefile`
- Modify: `AGENTS.md:53-68` (build list and test rules)
- Modify: `docs/tech-debt.md` (new entry at the end)

**Interfaces:**
- Consumes: tests named `Test…Allocs…` (five after Task 2, plus `TestShellFrameAllocs`), `BenchmarkShell*` from Task 1.
- Produces: targets `perf` and `bench`; variables `PERF_RUN ?= Allocs` and `BENCH_COUNT ?= 10`.

- [ ] **Step 1: Add `perf` and make `ci` depend on it**

```make
# perf runs the allocation tests without the race detector, under which they
# cannot measure. It fails if none ran, so a rename cannot switch the gate off.
perf:
	@mkdir -p build
	set -o pipefail; $(GO) test -tags $(TAGS) -count=1 -v -run '$(PERF_RUN)' ./internal/... 2>&1 | tee build/perf-test.log
	@if grep -qE -- '--- SKIP|not measured' build/perf-test.log; then echo "make perf: a test did not measure (see above)"; exit 1; fi
	@if ! grep -qE -- '^--- PASS: Test\w*Allocs' build/perf-test.log; then echo "make perf: no allocation test ran"; exit 1; fi
```

`ci: build vet lint perf`. Add `perf bench` to `.PHONY`.

- [ ] **Step 2: Add `bench`**

```make
# bench times a frame of each scenario; compare two saved files with benchstat.
bench:
	@mkdir -p build/bench
	$(GO) test -tags $(TAGS) -run '^$$' -bench . -benchmem -count $(BENCH_COUNT) ./internal/ui/panels | tee build/bench/$$(git rev-parse --short HEAD).txt
```

- [ ] **Step 3: Run both**

Run: `make perf`
Expected: exit 0, and `build/perf-test.log` holds `--- PASS: TestShellFrameAllocs` and five more `--- PASS: Test…Allocs` lines.

Run: `make bench BENCH_COUNT=1`
Expected: exit 0, and `build/bench/<commit>.txt` holds one line per row of `BenchmarkShellFrame` and one for `BenchmarkShellFirstFrame`.

- [ ] **Step 4: Prove `perf` fails when it measures nothing**

Run: `make perf PERF_RUN=NoSuchTest`
Expected: exit 2 with `make perf: no allocation test ran`.

Run: `GOFLAGS=-race make perf`
Expected: exit 2 with `make perf: a test did not measure (see above)`.

- [ ] **Step 5: Document**

`AGENTS.md`, build list:

```
make perf           # allocation tests without -race; fails if none ran (part of make ci)
make bench          # frame timings per scenario into build/bench/<commit>.txt; BENCH_COUNT=10
```

Add `perf` to the `make ci` line's comment. Under the test rules add: name a test that measures allocations with `Allocs` in the function name, `make perf` selects them with `-run Allocs`; and that two `make bench` files compare with `go run golang.org/x/perf/cmd/benchstat@latest old.txt new.txt`.

`docs/tech-debt.md`, new entry `## Frame cost is gated by allocation counts only`, in the file's `Where / What was done / Ceilings / Upgrade path` shape:
- Where: `internal/ui/panels/shell_bench_test.go`, `make perf`.
- What was done: per-scenario allocation budgets and an idle-redraw check gate `make ci`; timings are printed by `make bench` and compared by hand.
- Ceilings: a slowdown that neither allocates nor asks for frames passes the gate; the drawing step, which costs about five times the layout, is not measured; every row left at `budget: 0` or `atRest: false` in Task 2, with its reason.
- Upgrade path: a script that runs `make bench` on `main` and on the branch and fails on a significant slowdown.

- [ ] **Step 6: Commit**

```bash
git add Makefile AGENTS.md docs/tech-debt.md
git commit -m "build: run allocation tests without the race detector in make ci"
```

---

### Task 4: The drawing step in a real window

**Files:**
- Create: `internal/ui/panels/shell_window_bench_test.go` (first line `//go:build windowbench`)
- Modify: `Makefile` (`bench-window`, and `vet` gains the tag)
- Modify: `.golangci.yml:5-6` (`build-tags` gains `windowbench`)
- Modify: `AGENTS.md` (build list), `docs/tech-debt.md` (the entry of Task 3)

**Interfaces:**
- Consumes: `frameScenarios` and its fields from Task 1.
- Produces:

```go
// benchWindow returns the one window every row draws in: titled
// "Ayra IDE — window benchmark", asked for at 1280×800 dp. It is opened once per process.
func benchWindow(b *testing.B) *gioapp.Window

// nextFrame waits for the window's next frame. It fails the benchmark when no
// frame comes within 5 seconds or the window is destroyed.
func nextFrame(b *testing.B, win *gioapp.Window) gioapp.FrameEvent

func BenchmarkWindowFrame(b *testing.B)
```

`BenchmarkWindowFrame` runs the sub-benchmark `empty` (each frame is one `paint.Fill`), then one per row of `frameScenarios` where `headlessOnly` is false. A sub-benchmark:

1. `ts := sc.setup(b)`.
2. Draws 60 warm-up frames, unrecorded.
3. `for b.Loop()`: `e := nextFrame(b, win)`; `sc.step` if set; time `ts.shell.Layout(gioapp.NewContext(&ops, e))`; `gtx.Execute(op.InvalidateCmd{})`; time `e.Frame(gtx.Ops)`.
4. Reports `b.ReportMetric(0, "ns/op")` (it is only the display's pacing), the medians as `layout-ns/frame` and `draw-ns/frame`, and the last frame's size as `px-wide` and `px-high`.

The failure message of `nextFrame` is `the benchmark window got no frame for 5 s: keep it visible on the current workspace`, followed by the `DestroyEvent`'s error when there is one. To end a blocked `win.Event()`, a timer calls `win.Perform(system.ActionClose)`. Once the window is gone, every later sub-benchmark fails at once with the same message.

Do not report frame intervals or late frames: the spec shows they measure the compositor. Do not try to force the window's size: a tiling compositor decides it, and the output states it.

If a shell that was first laid out through the test router misbehaves in the window, stop and report it. Do not work around it in product code.

- [ ] **Step 1: Write the file as specified above**

- [ ] **Step 2: Add the target, and let vet and lint see the file**

```make
WINDOW_FRAMES ?= 200x
WINDOW_COUNT  ?= 6

# bench-window times the drawing step of each scenario in a real window. It
# needs a desktop session; compare only runs at the same window size.
bench-window:
	@mkdir -p build/bench
	$(GO) test -tags "$(TAGS) windowbench" -run '^$$' -bench '^BenchmarkWindowFrame$$' -benchtime $(WINDOW_FRAMES) -count $(WINDOW_COUNT) ./internal/ui/panels | tee build/bench/window-$$(git rev-parse --short HEAD).txt
```

`vet` becomes `$(GO) vet -tags "$(TAGS) windowbench" ./...`. `.golangci.yml` `build-tags` gains `- windowbench`. Add `bench-window` to `.PHONY`.

- [ ] **Step 3: Check it compiles and lints**

Run: `make vet && make lint`
Expected: both exit 0.

- [ ] **Step 4: Run it once**

This opens a window on the desktop for about 30 seconds. Say so before running it.

Run: `make bench-window WINDOW_COUNT=1`
Expected: exit 0; lines `BenchmarkWindowFrame/empty-N`, `/idle-N`, `/editor-large-N`, `/debug-stopped-N`, `/disasm-N`, `/cfg-N`, `/learn-N`; no `editor-typing` or `resize`; each line carries `layout-ns/frame`, `draw-ns/frame`, `px-wide`, `px-high` and no `ns/op`. `draw-ns/frame` of `idle` is larger than that of `empty`. For reference, the spec measured about 750,000 for the empty window and 2,600,000 for the default shell at 3034×3338 px.

- [ ] **Step 5: Prove it fails instead of hanging without a display**

Run: `env -u WAYLAND_DISPLAY -u DISPLAY make bench-window WINDOW_COUNT=1`
Expected: a non-zero exit within 15 seconds and the message of `nextFrame`.

- [ ] **Step 6: Document**

`AGENTS.md`, build list:

```
make bench-window   # drawing time per scenario in a real window (needs a desktop session); WINDOW_COUNT=6
```

Change the `make vet` line's comment to show the added tag. In the tech-debt entry of Task 3, replace the ceiling about the drawing step with: the drawing step is timed on demand by `make bench-window` and gates nothing; its numbers compare only at one window size; GPU execution time and frame pacing are not measured.

- [ ] **Step 7: Run the whole gate and commit**

Run: `make ci`
Expected: exit 0.

```bash
git add Makefile .golangci.yml AGENTS.md docs/tech-debt.md internal/ui/panels/shell_window_bench_test.go
git commit -m "test(panels): time the drawing step of each scenario in a real window"
```
