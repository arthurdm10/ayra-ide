# Clang Assembler Backend Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build, run and debug GAS-syntax sources with Clang's integrated assembler as a third, explicitly chosen assembler.

**Architecture:** `ClangBackend` reuses `buildELF64`, so linking, staging and cleanup are shared with GAS and NASM. Clang writes wrong line info for `.include`d code, so a source with includes is first expanded into one file with `# <line> "<file>"` markers. Everything outside `internal/toolchain` treats Clang as a GAS-syntax assembler.

**Tech Stack:** Go 1.27.5 (stdlib only, no new module), Clang, GNU `ld`, GDB 12–18.

**Spec:** none was written. "Design Decisions" below stands in for it.

## Design Decisions

Results marked *measured* come from Clang 23.1.5 on the development machine. `make gdb-matrix` (Task 2) runs the debugger and headless tests on each image's older Clang. The `internal/toolchain` tests, including the line-table and error-format checks, run only on the local Clang.

1. **Command:** `clang -c -x assembler --target=x86_64-linux-gnu -g`. `-x assembler` keeps `.S` files away from the C preprocessor, as GNU `as` does. Linking stays with `ld`, or `gcc` for libc.
2. **Clang is a choice, never a fallback.** It comes last in `NewLinuxBackends`, no file extension selects it, and defaults stay as they are.
3. **Includes are expanded** (*measured*). With a plain `.include`, code from the included file is credited to the main file at wrong lines: `inc.s:4` became `t.s:21`, and GDB finds no `inc.s`. All 206 line rows of the bundled `io64.s` landed in the user's file. Putting markers only around the directive still gets the include's last line wrong. Expanding gives the same lines as GAS, nested includes too, and fixes the paths in error messages.
4. **No machine-code bytes beside the source.** Clang rejects `-Wa,-aln`. Its line table can't replace the listing: `.byte`, data and alignment padding have no rows (*measured*), so their bytes would be credited to the instruction before them. `ListingPath` is `""`, which the app already handles. The GAS and NASM listing parsers stay.
5. **`extra_asm_flags` go to the Clang driver unchanged.** GAS-only flags such as `--noexecstack` fail with Clang's own error. This is documented, not translated.

## Global Constraints

- `internal/toolchain` and `internal/lang` must not import `gioui.org` or `gvcode`. `toolchain` may import `lang`, which imports only the standard library.
- Pass subprocess arguments to `exec.CommandContext`, never through `sh -c`.
- Run the `use-modern-go` skill before editing `.go` files.
- Do not write comments starting with `ponytail:`.
- Name in prose, docs and command titles: `Clang`. Identifier in config, CLI and JSON: `clang`. The toolbar, status bar and log upper-case the identifier, so they show `CLANG`, like `GAS` and `NASM`; leave that code alone.
- Clang is optional for users but required for development: `make ci` fails on skipped tests.
- User docs ship in the same task as the behavior they describe.

## Review Focus

Each has a test in Task 2:

- **An include guarded against itself, or a cycle:** a guarded file builds as it does with GAS. On an unguarded cycle Clang prints nothing and runs until its context ends (*measured*), so the caller's 10 s build timeout stops it and the build fails.
- **An include inside `/* */`, `.macro`, `.rept`, `.irp` or `.irpc`:** left as written, and the program still builds.
- **An included file with no final newline:** the next line of the main file stays separate and keeps its number.
- **A missing include:** Clang's error names the file and line the user wrote.
- **A path with a space:** builds, and breakpoints work. A path holding `"`, `\` or a newline cannot go in a marker, so that include is left as written.

---

### Task 1: Clang backend and doctor

**Files:**
- Create: `internal/toolchain/clang_linux.go`
- Modify: `internal/toolchain/toolchain.go` (kinds, `ListingPath` comment), `internal/toolchain/gas_linux.go` (`NewLinuxBackends`, `listingArgs`), `internal/toolchain/doctor.go`, `cmd/ayra-ide/main.go` (`runDoctor`)
- Test: `internal/toolchain/toolchain_linux_test.go`, `internal/toolchain/diagnostics_test.go`, `internal/toolchain/doctor_test.go`, `cmd/ayra-ide/main_test.go`

**Interfaces:**
- Produces: `KindClang Kind = "clang"`; `type ClangBackend struct{}` implementing `Backend`; `ToolStatus.OptionalFor string`, replacing `Optional bool` (`""` means required).

- [ ] **Step 1: Write the failing tests**

`TestClangBackendBuildAndRun`, skipped when `ClangBackend{}` is unavailable:

- `gas-start` and `gas-main` (with `LinkLibc`) build and run. `gas-start` exits 15 and prints `Hello from x86-64 Assembly!\n`; `gas-main` matches what the GAS test expects.
- `res.Assembler == KindClang` and `res.ListingPath == ""`.
- `SourcePath` files named `x.S`, whose first line is `# if this were C, cpp would fail`, and `x.asm`, both in GAS syntax, build and run.

`TestClangBuildError`: source `"bad eax\n"` returns an error, `WorkDir` is empty, and `ParseDiagnostic` on the log's first line gives line 1, column 1, `SeverityError`, message `invalid instruction mnemonic 'bad'`.

Add to the `ParseDiagnostic` table: `b.s:2:11: error: unknown token in expression` and `b.s:2:1: warning: w`. The rows `mov eax, [` and `          ^` are not diagnostics.

`TestNewLinuxBackends`: when Clang is available it is the last entry.

`TestDoctorOrder`: names are `as, ld, objdump, gcc, gdb, nasm, clang, rr`; those with `OptionalFor` set are `clang, rr`.

`TestDoctorOptionalToolDoesNotFail`: keep the `rr` line and add
`"opt     clang  not installed (needed only for the Clang assembler)\n"`.

- [ ] **Step 2: Run them and see them fail**

Run: `go test -tags novulkan ./internal/toolchain ./cmd/ayra-ide -run 'Clang|Doctor|NewLinuxBackends|ParseDiagnostic'`
Expected: build failure, `undefined: toolchain.ClangBackend`.

- [ ] **Step 3: Implement**

- `ClangBackend` follows `NASMBackend`; `Available` needs `clang` and `ld`. `Build` calls `buildELF64(ctx, KindClang, ".s", "clang", []string{"-c", "-x", "assembler", "--target=x86_64-linux-gnu", "-g"}, req)`.
- `listingArgs` returns nil for `KindClang`.
- `Doctor` probes `clang --version`. `OptionalFor` is `"the Clang assembler"` for clang and `"Record and Replay"` for rr. `runDoctor` prints `not installed (needed only for <OptionalFor>)`.

- [ ] **Step 4: Run the tests again**

Same command. Expected: PASS, with no Clang test skipped.

- [ ] **Step 5: Commit**

```bash
git add internal/toolchain cmd/ayra-ide
git commit -m "feat(toolchain): add a Clang assembler backend"
```

---

### Task 2: Correct line info for included files

**Files:**
- Create: `internal/toolchain/include_expand.go`, `internal/toolchain/include_expand_test.go`
- Modify: `internal/toolchain/gas_linux.go` (`buildELF64`), `scripts/gdb-matrix.sh`, `docs/tech-debt.md`
- Test: `internal/toolchain/toolchain_linux_test.go`, `internal/debug/gdb_mi_linux_test.go`

**Interfaces:**
- Consumes: `KindClang`, `ClangBackend` (Task 1); `lang.ExtractIncludes(docID, src string) []lang.IncludeRef`.
- Produces: `func expandIncludes(srcPath, src string, dirs []string) (out string, changed bool, err error)`.

- [ ] **Step 1: Write the failing unit tests**

`TestExpandIncludes`, a table over files in `t.TempDir()`. With `main.s` = `nop\n.include "a.s"\nret\n` and `a.s` = `cld\n`, the exact output is:

```
# 1 "<dir>/main.s"
nop
# 1 "<dir>/a.s"
cld
# 3 "<dir>/main.s"
ret
```

Other cases:

- No `.include`: `changed` is false and `out == src`.
- Nested include: after the inner file, a marker returns to the next line of the outer one.
- `a.s` without a final newline: same output as above.
- `a.s` in two dirs: the first in `dirs` wins.
- An include after the end of a macro or repeat block is expanded.
- Left as written: a missing file; a file already being expanded; an include inside `/* */`, `.macro`/`.endm`, `.rept`/`.endr`, `.irp`/`.endr` or `.irpc`/`.endr`; `.include "a.s"; nop`; `.include 'a.s'`, which Clang and GAS both reject; a target path containing `"`, `\` or a newline. A following `# comment` does not prevent expansion.
- Total output over 16 MiB: an error containing `included files expand to more than 16 MiB`. Build it from files that each include the next one twice.

- [ ] **Step 2: Write the failing build and debugger tests**

`TestClangIncludes` in `toolchain_linux_test.go`:

- A program including the bundled `io64.s` that does `PRINT_DEC` on -42 and `PRINT_HEX` on the same value prints `-42` and `0xFFFFFFFFFFFFFFD6`.
- Reading the binary with `debug/dwarf`, every line row's file is the main source or `io64.s`, and every main-file row's line is within the source's line count.
- `res.SourcePath` equals the request's path on a clean build.
- An error on line 3 of an included file is reported by `ParseDiagnostic` with that file's absolute path and line 3.
- A missing include on line 2 is reported at line 2 of the main file.
- A file that includes itself inside `.ifndef G` / `.set G, 1` / `.endif` builds.
- An unguarded self-include, built with a 2 s context deadline: `Build` returns an error, `WorkDir` is empty, and it returns within 5 s. Never use a bare `t.Context()` here, or a regression hangs until the `go test` timeout.
- The `io64.s` program from the first bullet also builds and runs from a directory named `my dir`.

In `TestGDBEngineBreakpointInIncludeFile`, add a `Clang` flavor with the GAS sources. Add a sibling, `TestGDBEngineClangBreakpointAroundInclude`: main-file code before and after the `.include`, one breakpoint on each side and one inside, for clean and dirty builds, with the sources in a directory named `my dir`. Each stop reports the expected file and line.

- [ ] **Step 3: Run them and see them fail**

Run: `go test -tags novulkan ./internal/toolchain ./internal/debug -run 'ExpandIncludes|ClangIncludes|IncludeFile|AroundInclude'`
Expected: `undefined: expandIncludes`; the debugger tests can't resolve the breakpoint in the included file.

- [ ] **Step 4: Implement `expandIncludes`**

- Find directives with `lang.ExtractIncludes`. Always pass `"main.s"` as the document ID, or an `.asm` name would select NASM quoting. It is looser than Clang, so check the raw line too: it cuts the line at `;` as if a comment started there, and it accepts `'...'`. Expand only a double-quoted target followed by nothing, a `#` comment or a `//` comment.
- Track `/* */` and macro/repeat nesting while walking the lines, ignoring `/*` inside strings and line comments.
- Resolve a target against `dirs` in order, absolute targets as they are. The expander doesn't search the process's working directory; Clang still does for directives left as written.
- Keep the stack of open files to detect a cycle. Emit a return marker after a directive left as written, too.

- [ ] **Step 5: Use it in `buildELF64`**

For `KindClang` only, call it with the source text (read from `srcPath` on a clean build) and `incDirs`. When `changed`, write the result with mode `0o600` to `ayra-ide-expanded.s` in `workDir` and pass that file to Clang. Keep `-I` for directives left as written. `BuildResult.SourcePath` stays `srcPath`: it is the name in the markers, and the debugger and diagnostics match against it.

- [ ] **Step 6: Add Clang to the GDB matrix**

Add `clang` to `APT`, `DNF`, `APK`, `PACMAN` and `APT_NASM216` in `scripts/gdb-matrix.sh`. A skipped test fails a row, so without this every row fails.

- [ ] **Step 7: Record the ceilings in `docs/tech-debt.md`**

- "Clang includes are expanded as text". Ceiling: includes inside macros, or followed by another statement, keep Clang's wrong line info; expansion stops at 16 MiB. Upgrade path: drop it when Clang tracks included files itself.
- In "Machine-code bytes cover the built file only": Clang builds show no bytes. Upgrade path: a Clang listing, if LLVM adds one.

- [ ] **Step 8: Run the tests and the matrix**

Run the command from Step 3, then `make gdb-matrix`.
Expected: PASS, and every row passes. If an older Clang fails, stop and report the version and output before changing the design.

- [ ] **Step 9: Commit**

```bash
git add internal/toolchain internal/debug scripts/gdb-matrix.sh docs/tech-debt.md
git commit -m "fix(toolchain): give Clang builds correct lines for included files"
```

---

### Task 3: Select Clang everywhere

**Files:**
- Modify: `internal/config/config.go:353`, `internal/workspace/project.go:121`, `internal/lang/dialect.go`, `internal/lang/index.go:399`, `internal/app/commands.go:186`, `cmd/ayra-ide/cli.go:44`
- Modify comments that say "gas or nasm": `internal/app/headless.go:95`, `internal/headless/size.go:15`, `disasm.go:19`, `snapshot.go:26`
- Docs: `docs/configuration.md`, `docs/headless.md`, `docs/shortcuts.md`, `README.md`, `AGENTS.md`, `CHANGELOG.md`, `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`
- Test: `internal/config/config_test.go`, `internal/workspace/workspace_test.go`, `internal/lang/dialect_test.go`, `internal/lang/outline_test.go`, `internal/app/app_test.go`, `internal/headless/snapshot_linux_test.go`

**Interfaces:**
- Consumes: `KindClang` (Task 1).
- Produces: `func usesGASSyntax(assembler string) bool` in `internal/lang/dialect.go`: true for `gas` and `clang`, ignoring case and surrounding space.

- [ ] **Step 1: Write the failing tests**

- Config: `DefaultAssembler: " Clang "` normalizes to `clang`. `unknown` still becomes `gas`.
- Workspace: `"assembler": "CLANG"` normalizes to `clang` with no warning. `fasm` still warns.
- Dialect: with `clang`, `mov rax, 1` alone is `SyntaxATT`, and the same after `.intel_syntax noprefix` is `SyntaxIntel`.
- Completion: Intel-syntax source with assembler `clang` offers `.globl` and not `%macro`.
- App: with GAS, NASM and Clang fakes, `CycleAssembler` goes GAS → NASM → Clang → GAS. On Clang, an unmodified scratch tab is `main.s` with the `gas-start` source.
- Headless: a snapshot with `Assembler: "clang"` on a `.s` program reports `"assembler": "clang"`. With `Assembler: ""` the same file still uses `gas`.

- [ ] **Step 2: Run them and see them fail**

Run: `go test -tags novulkan ./internal/config ./internal/workspace ./internal/lang ./internal/app ./internal/headless -run 'Normalize|Project|Dialect|Syntax|Complete|Assembler|Snapshot'`
Expected: FAIL in the config, workspace, dialect and completion cases.

- [ ] **Step 3: Implement**

- Accept `clang` in both validators.
- Use `usesGASSyntax` in `defaultFlavor` and for the directive choice in `Complete`.
- Command title: `Switch Assembler (GAS/NASM/Clang)`. CLI help: `gas, nasm or clang (default: by file extension)`.
- Tutorials need no change: each lesson's `.ayra.json` selects its own assembler.

- [ ] **Step 4: Update the docs**

- `configuration.md`: `"clang"` in both assembler rows; `* **Clang (clang):**` with the command from Design Decision 1 under build defaults; under `extra_asm_flags`, that the flags must be ones Clang accepts; that Clang builds show no machine-code bytes.
- `headless.md`: `--assembler gas|nasm|clang`, the JSON `assembler` values, and that Clang is used only when asked for.
- `shortcuts.md`: the new command title. `README.md`: `clang` as an optional tool and in the `--doctor` list.
- `AGENTS.md`: Clang in the V1 target line (`GAS/NASM`) and the `--doctor` tool list, and a note that `make ci` needs `clang` installed.
- `CHANGELOG.md`: one entry under `[Unreleased]` / Added.
- Roadmap: **Milestone 16: Clang Backend**, linking to this plan. Note that it prepares the macOS half of Milestone 12, where Clang is the system assembler.

- [ ] **Step 5: Run the tests again**

Same command. Expected: PASS.

- [ ] **Step 6: Check it in the real app**

Run `make build`, then:

- Switch to Clang from the toolbar, build and debug the starter program, and break on a line inside an included file.
- Make a typo and confirm the squiggle is at the right column.
- Turn on machine-code bytes: none are shown, and nothing breaks.
- `./ayra-ide --doctor` lists clang.

- [ ] **Step 7: Run the full checks and commit**

Run: `make ci` and `make gdb-matrix`. Expected: both pass.

```bash
git add internal cmd docs README.md AGENTS.md CHANGELOG.md
git commit -m "feat: let users choose the Clang assembler"
```
