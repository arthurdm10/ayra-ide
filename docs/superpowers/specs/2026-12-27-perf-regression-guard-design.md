# Performance Regression Guard: Design

Date: 2026-12-27. Size: a small change (two test files, three `make` targets, a few doc lines).

## Intent

Nothing is slow today. The goal is to keep it that way: a change that makes a frame of the whole IDE cost more should fail `make ci` before it is merged.

- **Goals:** `make ci` fails when a frame of the whole shell allocates more than its budget, or when a settled shell keeps asking for frames. `make bench` prints layout timings per scenario, and `make bench-window` prints the time of the drawing step in a real window, both for comparing two commits by hand.
- **Non-goals:** GPU execution time and frame pacing, timing as a merge gate, live profiling flags (`--pprof`, `--frame-stats`), typed input into a real window, hosted CI, assembler and GDB latency.
- **Anti-goals:** a gate that fails without a code change; a gate that passes because it measured nothing; test hooks in the shipped binary.

## What was found

- `make ci` runs tests only with `-race`. `TestStaticDisasmFrameAllocs`, `TestCFGViewFrameAllocs` and `TestProseLayoutDoesNotAllocate` return early under the race detector, so the gate enforces none of them today.
- The repo has no `Benchmark*` function.
- The default shell at 1280×800 lays out in about 0.64 ms (median) and 0.9 ms (p99) on the development machine, against 8.3 ms for a frame at 120 FPS. Measured with a throwaway test over 3,000 frames.
- Gio's offscreen renderer (`gioui.org/gpu/headless`) gives no usable GPU number on that machine, so drawing is left out of the benchmarks.
  - By default NVIDIA's EGL refuses the display (`eglGetDisplay failed: 0x3000`) and Mesa's software rasterizer draws, at about 21 ms a frame.
  - With `EGL_PLATFORM=surfaceless` the NVIDIA driver draws, but every call makes the context current and releases it on a new goroutine. That costs about 27 ms even for a plain readback (0.9 ms on Mesa) and hides the draw.
- A real window is the only way to time the drawing step there. A throwaway test opened one (3034×3338 px, 2.36 px per dp, tiled by Hyprland, 60 Hz) and redrew 500 frames per case:

  | Case | Layout (median) | `e.Frame` (median) | Frames a refresh late |
  |---|---|---|---|
  | Empty window, one filled rectangle | 0 ms | 0.75 ms | 148 |
  | Default shell, nothing changes | 0.46 ms | 2.6 ms | 91 |
  | Default shell, zoom changes every frame | 0.95 ms | 4.9 ms | 96 |

  - The drawing step costs about five times the layout and is the larger part of a frame. Both together stay near 3 ms of a 16.7 ms frame.
  - Late frames and the slow tail of `e.Frame` (about 16 ms in a quarter of the calls) come from the driver and compositor: the empty window has more of them than the IDE. Only the median of `e.Frame` says something about the IDE.
  - `e.Frame` returns before the buffer swap, so it covers Gio's renderer and the hand-off to the driver, not the GPU's own time.
- Gio keeps the size of a frame's draw list internal, so the amount of drawing cannot be counted for the gate.

## Approaches

1. **Count budgets as ordinary tests (picked, the gate).** Allocations per frame and requested frames are the same on every run, so the check cannot flake. It misses a slowdown that neither allocates nor asks for frames.
2. **Timed comparison of two commits with `benchstat` (kept, on demand).** It catches plain CPU slowdowns, but takes minutes and gives false alarms on a laptop, so it does not block a merge.
3. **The same scenarios in a real window (kept, on demand).** The only one that times the drawing step, which is most of a frame. It needs a desktop session and its numbers depend on the window size, so it does not block a merge either.
4. **A committed table of absolute timings (dropped).** It goes stale with every hardware or Go upgrade.
5. **Scripted keyboard input into the shipped binary (dropped).** It puts test code in the product or takes over the keyboard, and 3 gets the drawing numbers without it.

Arthur picked 1 as the gate with 2 on demand. 3 is Claude's proposal after the measurement above.

## Design

### One scenario table

`internal/ui/panels/shell_bench_test.go` holds a table that both the budget test and the benchmarks walk, so they cannot drift apart. A row has a name, a setup that returns a `frame func()` driving the whole `Shell` through `testShell`, an allocation budget (0 means benchmark only), and whether the shell is at rest.

| Scenario | A frame is | At rest |
|---|---|---|
| `idle` | the default shell, no input | yes |
| `editor-large` | a generated source of 50,000 lines, no input | yes |
| `editor-typing` | one typed character in that source | no |
| `debug-stopped` | a stopped session with registers, stack, memory and disassembly filled | yes |
| `disasm` | the disassembly of a real binary in the main panel | yes |
| `cfg` | the control-flow graph of that binary | yes |
| `learn` | a lesson page in the Learn tab | yes |
| `resize` | the default shell, alternating between two window sizes | no |

Growth with input size (1,000 against 500,000 instructions) stays where it is tested today, in the per-panel tests. The table does not repeat it.

### Budget test (`TestShellFrameAllocs`)

For each row with a budget: run frames until warm, then require `testing.AllocsPerRun(50, frame) <= budget`. For each row at rest: after it settles, require that `router.WakeupTime()` reports no frame due now, the check `TestContentChangeRequestsFrame` already makes. Under the race detector the test logs and returns, as the existing ones do, because `make ci` fails on a skipped test.

A budget is today's count plus headroom, written in the table. A change that needs more raises the number in the same commit, where a reviewer sees it.

### Benchmarks

`BenchmarkShellFrame/<scenario>` runs each row's frame in `b.Loop()` with `b.ReportAllocs()`. `BenchmarkShellFirstFrame` builds a controller and a shell and lays out the first frame, for startup cost.

### Window benchmark

`internal/ui/panels/shell_window_bench_test.go`, behind the build tag `windowbench` so that no ordinary test run opens a window. It opens a real `gioapp.Window`, and for an empty-window control and each row of the table it redraws continuously, drops the warm-up frames, and reports the median of the layout and of `e.Frame`, with the window size in pixels. It does not report frame intervals or late frames.

A row separates reaching its state from the step taken each frame, so both runners use it. A real window owns its input, so a step that queues typed keys runs only in the headless benchmark; `editor-typing` is skipped here unless the step can call the editor directly.

Numbers compare only between runs at the same window size. A tiling compositor decides the size, so the output states it.

### Make targets

- `make perf` runs every test with `Allocs` in its name, without the race detector, and fails if none ran. `make ci` depends on it.
- `make bench` runs the benchmarks ten times and saves the output under `build/bench/<commit>.txt` (`build/` is already ignored).
- `make bench-window` runs the window benchmark and saves its output the same way. It needs a desktop session and is not part of `make ci`.
- Comparing two files is `go run golang.org/x/perf/cmd/benchstat@latest old.txt new.txt`, written in `AGENTS.md`. Nothing is added to `go.mod`.

### Harness

The `testShell` helpers the scenarios use take `*testing.T`. They change to `testing.TB` so a benchmark can call them. No production code changes.

### Documentation

- `AGENTS.md`: `make perf`, `make bench` and `make bench-window` in the build list, and the rule that a test measuring allocations has `Allocs` in its name.
- `docs/tech-debt.md`: the drawing step is measured on demand but not gated, GPU execution time and frame pacing are not measured, timing does not gate a merge, and any scenario left without a budget.
- No `CHANGELOG.md` entry: nothing a user sees changes.

## Calls Claude made

- Tests are selected by the name `Allocs`, as `make gdb-matrix` selects by `GDB`. `TestProseLayoutDoesNotAllocate` and `TestPlaceInlaysDoesNotScaleWithDocument` are renamed to fit.
- `benchstat` runs through `go run` and is not pinned in `go.mod`.
- No script compares `main` with a branch automatically. Add one when a regression gets past the budgets.

## Left to the builder

- The budget of each row: measure it, then add about 10% headroom, at least 2.
- Whether a row's count is stable. `AllocsPerRun` counts every goroutine, so a frame that starts background work (lint after typing, a new stop) may not be. Such a row gets budget 0 and a line in `docs/tech-debt.md`.
- How to type through the input router, and whether `debug-stopped` can alternate between two snapshots without waiting on a goroutine.
- Whether counts match outside the development machine. If fonts change them, budgets need more headroom.
- How `make perf` proves that tests ran.
- How the window benchmark reports: a `Benchmark*` function with `b.ReportMetric` would let `benchstat` compare two runs, with `ns/op` suppressed because it is only the display's pacing.
- Whether the window can be given a fixed size on Hyprland (a float rule), and whether a shell prepared through the test router lays out cleanly in the window.
