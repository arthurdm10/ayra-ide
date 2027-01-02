# AGENTS.md — Ayra IDE

Guidance for AI coding agents and contributors working on **Ayra IDE** (a lightweight, accessible, customizable native x86-64 Assembly IDE written in Go + Gio).

See [README.md](README.md) for what the IDE does and [CONTRIBUTING.md](CONTRIBUTING.md) for the package map and pull requests. Follow the boundary rules below when making structural changes. `docs/superpowers/` is ignored by git: design notes and plans there are local, so do not link to them from tracked files.

To install the IDE for a user instead of working on its code, follow [docs/install.md](docs/install.md).

---

## Go Guidelines

- When writing, modifying, fixing, or refactoring `.go` files, use the `use-modern-go` skill (if installed) to check version-appropriate idioms against `go.mod` before making edits.
- Run `list` once per module per session (re-run only if `go.mod` changes or you switch modules), and call `explain` only for guidelines you are evaluating.
- Do not override `go.mod`'s target Go version unless explicitly asked.

---

## Architecture & Boundary Rules

1. **Headless Core Stays Pure Go (Zero UI Imports):**
   - `internal/config`, `internal/workspace`, `internal/lang`, `internal/elfsafe`, `internal/toolchain`, `internal/debug`, `internal/pty`, `internal/filedialog`, `internal/app`, `internal/tutorial`, `internal/headless`, and `internal/ai` MUST NOT import `gioui.org` or `github.com/oligo/gvcode`. (`internal/headless` imports `internal/app` to run CLI modes without a display server; `internal/tutorial` also imports neither `internal/toolchain` nor `internal/debug`.)
   - Keep every backend subsystem 100% unit-testable without a display server.
2. **Thin Coordinator (`internal/app`):**
   - Owns mutex-guarded runtime state and orchestrates async goroutines (assemble/link, run, GDB steps, memory reads, folder/font scans).
   - Signals redraws only via an injected `invalidate func()` callback.
3. **Manual Wiring Only:**
   - Wire concrete backends (`toolchain.Backend`, `debug.Engine`) manually in `cmd/ayra-ide/main.go`, bundled in `headless.Deps` and shared between CLI modes and the Gio UI. Do not introduce DI frameworks.
4. **Cross-Platform Seams:**
   - V1 targets Linux x86-64 (ELF64, GAS/NASM/Clang + GDB/MI3), but OS-specific logic belongs behind interfaces in `internal/toolchain`, `internal/debug`, and `internal/pty` (using `_linux.go` / `_other.go` build/file conventions where appropriate) so Windows/macOS backends plug in without touching `internal/ui`.
5. **One Quote Scanner:**
   - Source-text features (format, rename, lint, hover, completion) must use the dialect-aware `quoteScanner` in `internal/lang/outline.go`, and find comments and statement ends with the `codeScanner` built on it (`codeLines` and `statements` walk a source by it). `dialectOf` chooses the rules by the selected assembler. NASM processes backslash escapes only inside backtick strings; GAS treats `\"` as an escaped quote.
6. **Lesson Text Serves Both Assemblers:**
   - Write GAS and NASM wording side by side, as the `internal/tutorial` package comment describes. A sentence that is only true of one assembler needs a marker; no test finds it for you. `LESSON_DUMP=<dir> go test -tags novulkan -count=1 -run TestDumpLessonText ./internal/tutorial/` writes each page as each learner sees it.

---

## UI, Accessibility & Customization Rules

- **Never block the Gio frame loop:** All subprocesses (`as`, `nasm`, `ld`, `gdb`), disk walks, and font scans run in goroutines with `context.Context` timeouts and push immutable snapshots to `internal/app`.
- **No per-frame copies:** Do not copy the document or history, or allocate slices, inside `Layout` or on every `Snapshot`; cache or share immutable data.
- **No hardcoded colors or fonts in panels:** Always read colors from `ResolvedTheme` and typography from the 8 typed sections (`menu`, `workspace`, `editor`, `registers`, `stack`, `memory`, `console`, `explain`) scaled by `accessibility.ui_scale`.
- **Accessibility first:** Maintain visible focus rings (`focus_ring_width_dp`), keyboard shortcuts for core actions, `reduce_motion` and `dim_unfocused` support, and readable contrast across all built-in themes (including `cvd-safe-dark`, `high-contrast-dark`, and `high-contrast-light`), verified by automated WCAG 2.2 contrast tests in `internal/config/contrast_test.go`.
- **Safe persistence & subprocesses:**
  - Save `config.json` and source files atomically (write temp file → sync → `os.Rename`).
  - Pass subprocess arguments directly to `exec.CommandContext` (never via `sh -c`) and validate/clean file & theme paths to prevent path traversal. Exception: the long-lived GDB and `rr replay` processes use `exec.Command` in their own process group and are killed at teardown, and debugged programs start through the quoted `/bin/sh` launcher in `internal/debug` (see `docs/tech-debt.md`).

---

## Build, Test & Verification

Linux builds on machines without Vulkan headers use `-tags novulkan` (OpenGL ES / EGL):

```bash
make build          # go build -tags novulkan -o ayra-ide ./cmd/ayra-ide
make test           # go test -tags novulkan -v ./...
make test-fast      # every test once in random order, slow packages in parallel shards; RACE=1 adds -race, NO_SKIP=1 fails on a skipped test, PART=k/n runs the k-th of n parts
make test-race      # go test -race -tags novulkan ./... (verify zero data races)
make vet            # go vet -tags "novulkan windowbench qemu" ./...
make lint           # golangci-lint run (configured in .golangci.yml)
make perf           # allocation tests without -race; fails if TestShellFrameAllocs did not run (part of make ci)
make bench          # frame timings per scenario into build/bench/<commit>.txt; BENCH_COUNT=10
make bench-compare  # fails if a frame got slower than on the merge base with main; BASE=main BENCH_THRESHOLD=10 (percent)
make bench-window   # drawing time per scenario in a real window (needs a desktop session); WINDOW_COUNT=6
make ci             # ci-static (go.mod check, build, vet, lint, perf, doctor, display-less --grade smoke check), then ci-test (test-fast with -race; skips fail, so it needs clang and 32-bit gcc libraries)
make gdb-matrix     # GDB 12–18 container suite via scripts/gdb-matrix.sh
make rr-test        # rr replay suite in containers for four rr and GDB pairs via scripts/rr-test.sh
make qemu-test      # machine debugging suite in containers for four QEMU and GDB pairs via scripts/qemu-test.sh
make qemu-race      # the same tests here, with the local QEMU and the race detector
make check-links    # fetches every lesson source and archive URL (needs network; not part of make ci)
make vuln           # govulncheck: known vulnerabilities in code we call (needs network; not part of make ci, the Security workflow runs it)
./ayra-ide --doctor  # verify as, ld, objdump, gcc, gdb, nasm (and optional clang, rr and qemu-system-x86_64) availability and versions
```

- **All tests must use `github.com/stretchr/testify`:** `require` where the test cannot continue (setup, errors, nil and length guards), `assert` for other checks. Do not call `t.Error*`, `t.Fatal*` or `t.Fail*` (`make lint` rejects them); use `require.FailNow` or `assert.Fail` for unconditional failures.
  - testify evaluates message arguments even when the check passes, so never pass one that can panic or has side effects (`err.Error()`, `xs[0]`).
  - Call `require` only from the test goroutine, and keep testify out of `testing.AllocsPerRun` closures and benchmark loops.
- Name a test that measures allocations with `Allocs` in the function name; `make perf` selects them with `-run Allocs`. When a change needs a larger frame budget, raise it in `frameScenarios` (`internal/ui/panels/shell_bench_test.go`) in the same commit.
- `make bench-compare` checks a branch for slower frames; it needs the network once for benchstat and is best run on an idle machine. Compare the timings of any two commits with `go run golang.org/x/perf/cmd/benchstat@latest old.txt new.txt` on two `make bench` files from the same machine.
- Name GDB integration tests in `internal/debug` with `GDB` in the function name; `make gdb-matrix` selects them with `-test.run GDB`. It runs all `internal/headless` tests. Leave `GDB` out of the name of an `internal/debug` test that needs gcc: the containers have none, and a skipped test fails the row.
- Run `make gdb-matrix` after changing `internal/debug` or `internal/headless`: GDB 12–18 differ in argument quoting and `record full` behavior, so passing on the local GDB is not enough. The GDB matrix workflow runs it for a pull request that touches either.
- The CI workflow runs `make ci` as separate jobs: one with `--assume-old=ci-test`, which is all of it but the tests, and one `make ci-test PART=k/n` for each number in its `part` list, whose length is n. A check added to `make ci` runs there without a change to the workflow; keep the tests in `ci-test`.

---

## Documentation Rules

Follow the `golang-documentation` skill (concision, intent over paraphrase, single source of truth):

- **In-Code (GoDoc):** Every `internal/*` package must have a `// Package <name> ...` comment describing its ownership and boundaries. Every exported type, interface, and function must have a doc comment explaining *why*, constraints, and error cases (never restating the signature).
- **User Docs (`docs/`):** Ship user-facing docs in the same milestone as the code:
  - `docs/install.md` — installing from source, written for AI agents to follow; its command blocks must work when run one by one
  - `docs/configuration.md` — `config.json`, per-section fonts, accessibility, and `.ayra.json`
  - `docs/theming.md` — custom JSON themes and all color token keys
  - `docs/shortcuts.md` — keyboard shortcuts and navigation
  - `docs/binary-analysis.md` — static disassembly, navigation, cross-references, search, control-flow graph and Debug Binary
  - `docs/debugging.md` — program arguments and input, the GDB console, live disassembly, trace table, recording with Rec, Record and Replay (rr), FP control decoders, and source annotations
  - `docs/bare-metal.md` — boot sectors and kernels in QEMU: the `machine` setting, example programs (built and booted by tests), the Screen tab and limits
  - `docs/headless.md` — `--headless`, `--grade`, `--size`, `--disasm`, `--doctor`, JSON schemas, and limits
  - `docs/tutorials.md` — Learn tab, interactive lessons, predictions, Run Through This Line, and scratchpad
  - `docs/ai-explain.md` — Explain with AI: providers, what is sent, the preview, the mnemonic check, and the locks
  - `docs/credits.md` — every source of the lessons; add a row for each new entry in a lesson's `sources` (`TestCreditsListEverySource` checks it)
- **Tech Debt (`docs/tech-debt.md`):** Record known shortcuts, ceilings, and upgrade paths when introduced, and remove entries once paid off.
- **Changelog (`CHANGELOG.md`):** Record user-visible changes under `[Unreleased]` using Keep a Changelog format.
- **No duplicate schemas:** Keep `README.md` concise and link to the canonical file in `docs/` rather than duplicating reference tables.

---

## Relevant Go Skills (Installed Locally)

Consult these installed skills when working on the corresponding areas of `ayra-ide`:

| Skill | When to Use in This Project |
|---|---|
| `use-modern-go` | Always before writing/modifying `.go` files (version-aware idioms for `go.mod`). |
| `golang-project-layout` | Structuring `cmd/ayra-ide/`, `internal/`, `Makefile`, `.gitignore`, `.golangci.yml`. |
| `golang-structs-interfaces` | Designing small interfaces at boundaries (`toolchain.Backend`, `debug.Engine`). |
| `golang-concurrency` | Async build/run/GDB goroutines, state locks, avoiding deadlocks & goroutine leaks. |
| `golang-context` | Cancellation and timeouts for `as`/`nasm`/`ld`/`gdb` and background scans. |
| `golang-error-handling` | Wrapping errors (`%w`), typed/sentinel errors, clean diagnostics propagation. |
| `golang-testing` | Table-driven tests, `testdata/` fixtures, `-race` testing, goroutine leak checks. |
| `golang-stretchr-testify` | Writing or changing any test: `assert` vs `require`, argument order, common misuse. |
| `golang-lint` | Configuring `.golangci.yml` and interpreting `golangci-lint` warnings. |
| `golang-code-style` & `golang-naming` | Idiomatic Go naming, package clarity, and clean control flow. |
| `golang-safety` & `golang-security` | Safe `os/exec` invocation, path sanitization in workspace/themes, atomic file saves. |
| `golang-data-structures` & `golang-performance` | Keeping the x86-64 tokenizer, hex dumps, and 120 FPS Gio frame loop allocation-light. |
| `golang-documentation` | Writing GoDoc package/API comments, `README.md`, `CHANGELOG.md`, and `docs/*.md` guides. |
