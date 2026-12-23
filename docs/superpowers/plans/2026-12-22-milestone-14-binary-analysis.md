# Milestone 14 — Binary Analysis (objdump Disassembler) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Disassemble any ELF file, your own build or one you open, without running it; navigate it by symbol, address, branch target and cross-reference; and optionally debug it.

**Architecture:** `internal/toolchain` runs `objdump` and parses its output into an immutable `*Disassembly`; `debug/elf` supplies everything that is not an instruction. `internal/app` owns one *analysis target* (the last build or an opened binary), loads it in a goroutine, caches it by file and syntax, and publishes the pointer in `StateSnapshot`. The Disasm inspector tab shows this static listing whenever no debug session is active, and the live GDB window otherwise.

**Tech Stack:** Go 1.27, Gio, GNU objdump (binutils), `debug/elf`. No new Go dependency.

**Spec:** Milestone 14 in [the roadmap](../specs/2026-12-20-roadmap-milestones.md), plus the Requirements section below.

## Requirements

Requested (R1–R5):

| | Requirement | Task |
|---|---|---|
| R1 | Backend: `objdump -d -w` with a timeout and output limit, parsed into addresses, bytes, text, labels and branch targets; sections and entry point from `debug/elf` | 1, 2 |
| R2 | Coordinator: load in a goroutine after a build, cache by binary and syntax, publish an immutable snapshot | 3 |
| R3 | UI: static listing in the Disasm tab when no session is active, virtualized, without four widgets per line | 5 |
| R4 | Navigation: go to a symbol or address; follow a `call` or `jmp` | 6 |
| R5 | `--doctor`, parser and integration tests, docs, changelog, headless `--disasm` | 1, 4, and docs in every task |
| R6 | "Any ELF file": open a binary the IDE did not build | 3, 5 |

Nice to have (N1–N6). N1–N5 were chosen while planning; N6 was requested afterwards. Each can be dropped without touching the others; if Task 7 is dropped, Task 12 adds the view strip it would have used:

| | Feature | Task |
|---|---|---|
| N1 | Overview: type, architecture, entry, linkage, needed libraries, build ID, PIE / NX / RELRO / canary | 7 |
| N2 | Symbols, imports and strings lists that jump to the listing | 7 |
| N3 | Cross-references: who calls, jumps to or refers to this address | 8 |
| N4 | Search by instruction text or byte pattern | 8 |
| N5 | Debug the opened binary, including stripped and PIE files | 9, 10 |
| N6 | Control-flow graph of one function at a time | 11, 12 |

Left out: decompilation, whole-file recursive-descent analysis (Task 11 follows jumps, but only within one function and over instructions objdump already decoded), jump-table recovery, whole-program call graphs, reassemblable output, binary patching, C++ demangling, 32-bit or non-x86 *debugging*, and any sandbox.

## Verified Facts

Measured on 2026-12-22 with objdump 2.47 and GDB on the development machine. Do not re-derive them; do keep the tests that pin them.

- `objdump -d -w -z` on `/usr/bin/gdb` (32 MB) prints 3.1 million lines, 202 MB. `libc.so.6` prints 22 MB. The first 32 MiB of output is about 500,000 lines and takes 0.34 s. So whole-file listings need a cap, and 32 MiB covers libc.
- Without `-z`, runs of zero bytes collapse to `...` and leave address gaps.
- **No section headers** (`llvm-strip --strip-sections`): `objdump -d` prints no instructions and **exits 0**. `objdump -D -b binary -m i386:x86-64 --adjust-vma=<p_vaddr - p_offset> --start-address=<p_vaddr> --stop-address=<p_vaddr + p_filesz>` decodes the executable segment correctly.
- **Stripped files** have no `<label>` after a target: `call   0x401017`, not `call   401017 <f>`. Both forms must parse. A label may itself contain `>`.
- **Relocatable files (`.o`):** an unresolved `call` appears to target the next instruction. With `-r -w` the relocation follows on the same line after a tab: `…# c <_start+0xc>⇥8: R_X86_64_PC32⇥.data-0x4`. Every section starts at address 0, so addresses are not unique.
- **Headings are not always symbols.** objdump prints `<.text>:` for a stripped section, `<.data+0x1000>:` with `-b binary`, and `<sym+0x…>:` when `--start-address` falls inside a symbol.
- An unsupported architecture prints `can't disassemble for architecture UNKNOWN!` and exits 1; a non-ELF or truncated file prints `file format not recognized` and exits 1.
- GDB on a stripped file: `-data-disassemble -a ADDR` fails with `No function contains specified address`, and `&_start` with `No symbol table is loaded`. `internal/debug` uses the first to validate address breakpoints and the second to find the PIE load offset, so both break today.
- `starti` on a dynamically linked program stops in the loader. `AT_ENTRY` in the auxiliary vector is already the relocated entry point there, with or without symbols.
- **Labels in hand-written assembly are not distinguishable from functions.** `as` and `nasm` give `f`, `again` and `_start.loop` the same symbol: `NOTYPE`, size 0. Only GAS `.L` labels disappear. So a function cannot be "from one symbol to the next".
- Exit sequences: `mov eax,60` is `b8 3c 00 00 00`; GAS encodes `mov rax,60` as `48 c7 c0 3c 00 00 00`, NASM as the `b8` form. `exit_group` has `e7` in place of `3c`. The 32-bit forms are `b8 01 00 00 00` or `b8 fc 00 00 00` before `int 0x80` (`cd 80`).
- Returns are printed as `ret`, `repz ret`, `bnd ret`, `retf` (Intel) or `lret` (AT&T).
- In a stripped GCC program, `main` has no symbol and no direct call; only a `lea rdi,[rip+…]` in the startup code refers to it. objdump names such addresses after the nearest dynamic symbol, for example `<puts@plt+0x60>`, which says nothing about the code there.
- Indirect `jmp`s are a small minority but common enough to need a clear marker: 1,212 against 29,641 direct ones in the first 32 MiB of `gdb`'s listing, 417 against 14,412 in libc. These include PLT stubs.

## Global Constraints

- `internal/toolchain`, `internal/app`, `internal/debug` and `internal/headless` must not import Gio or gvcode.
- Subprocesses: `exec.CommandContext` with direct arguments, never a shell; the file path is absolute and follows `--`.
- objdump limits: timeout `20 * time.Second`, output `32 << 20` bytes, one line `64 << 10` bytes.
- objdump environment: the parent's plus `LC_ALL=C` (the parser reads English headings) and `DEBUGINFOD_URLS=` (opening a file must never contact the network).
- `Disassembly` and `ELFInfo` are immutable once returned. `Snapshot` shares their pointers and never copies or scans them; nothing in `Layout` loops over all instructions.
- Colors come from `ResolvedTheme`, fonts from `config.SectionEditor`. Add no color tokens.
- Opening a file only reads it. Nothing executes it except Debug Binary (Task 10), after confirmation.
- No comment starts with `ponytail:`. Record shortcuts in `docs/tech-debt.md`.
- Run the `use-modern-go` skill before editing Go files. Every task ends with `make test-race` and `make lint` clean; Tasks 4, 9 and 10 also need `make gdb-matrix`.

## Review Focus

1. **A binary larger than the output cap** (`gdb`, a Go program): opens in about a second, says it is partial, and can still reach any address. Tests in Tasks 1, 3 and 6.
2. **The file is rebuilt or deleted while shown:** the old listing stays readable, and the next load uses the new file or reports the error; never a mix of the two. Task 3.
3. **A stripped file, or one without section headers:** a listing appears, not an empty panel. Task 1.
4. **An object file with several code sections at address 0:** navigation stays in the right section and an unresolved call is not shown as a jump to the next line. Tasks 1 and 6.
5. **A corrupt, foreign or hostile file** (truncated, ARM, a FIFO, control characters in symbol names): a one-line error or sanitized text; no hang, no escape codes in the terminal. Tasks 1, 2 and 4.

## File Structure

| File | Responsibility |
|---|---|
| `internal/toolchain/disasm.go` (new) | Run objdump, parse it, look instructions up by address |
| `internal/toolchain/elfinfo.go` (new) | ELF metadata: sections, symbols, imports, strings, hardening |
| `internal/toolchain/xref.go` (new) | Cross-reference index and search over a `Disassembly` |
| `internal/toolchain/cfg.go`, `cfg_layout.go` (new) | Control-flow graph of one function, and its placement in character cells |
| `internal/app/analysis.go` (new) | Analysis target, loading, cache, navigation history |
| `internal/app/debug_binary.go` (new) | Debug the opened binary |
| `internal/headless/disasm.go` (new) | `--disasm` mode |
| `internal/ui/panels/static_disasm.go` (new) | Static listing, header, go-to field |
| `internal/ui/panels/binary_views.go` (new) | Overview, Symbols, Strings and References views |
| `internal/ui/panels/cfg_view.go` (new) | Draw, pan, zoom and select in the graph |
| `internal/debug/{debug,disasm,elfsyms,gdb_mi}.go`, `auxv_{linux,other}.go` | Load offset and instruction checks without symbols |
| `docs/binary-analysis.md` (new) | User guide |

---

## Phase 1 — Static disassembler

### Task 1: objdump backend and `--doctor`

**Files:**
- Create: `internal/toolchain/disasm.go`, `internal/toolchain/disasm_test.go`, `internal/toolchain/disasm_linux_test.go`
- Modify: `internal/toolchain/doctor.go` (`Doctor`), `internal/toolchain/doctor_test.go` (`TestDoctorOrder`), `cmd/asm-ide/main_test.go` (tool list in `TestDoctorOptionalToolDoesNotFail`)

**Interfaces — produces:**

```go
var ErrNotELF = errors.New("not an ELF file")

// DisasmOptions selects what to decode. The zero value is the whole file in AT&T syntax.
type DisasmOptions struct {
	Syntax  string // "intel" or "att" ("" = "att"); ignored for non-x86 files
	Section string // only this section; "" = all executable sections
	Start   uint64 // first address when HasStart
	HasStart bool
}

// Insn is one decoded instruction. Its strings are safe to display.
type Insn struct {
	Addr      uint64
	Size      uint8
	Section   int32  // index into Disassembly.Sections
	Label     string // ELF symbol at exactly Addr, "" otherwise
	Opcodes   string // "48 31 c0"
	Text      string // instruction without objdump's comment
	Target    uint64 // direct branch or call destination, when HasTarget
	HasTarget bool
	Ref       uint64 // address in objdump's "# addr" comment, when HasRef
	HasRef    bool
	Symbol    string // "<name+off>" operand or relocation symbol, without brackets
}

type Disassembly struct {
	Path, Syntax string
	Sections     []string
	Insns        []Insn // file order; addresses ascend within a section
	Truncated    bool   // the output cap was reached
	Anchored     bool   // decoding began at a known instruction start; see Task 6
}

func IsELF(path string) bool // regular file starting with \x7fELF; false on any error
func Disassemble(ctx context.Context, path string, opts DisasmOptions) (*Disassembly, error)
// Find returns the instruction containing addr. When sections overlap it tries
// prefer first; pass -1 for no preference.
func (d *Disassembly) Find(addr uint64, prefer int32) (int, bool)

// unexported, for tests
// isSymbol reports whether an ELF symbol called name is at exactly addr.
func parseObjdump(r io.Reader, limit int64, isSymbol func(name string, addr uint64) bool) (sections []string, insns []Insn, truncated bool, err error)
```

- [ ] **Step 1: Write the failing parser tests** in `disasm_test.go`. Inputs are literal strings, so they need no objdump.

`TestParseObjdump`, a table over single instruction lines placed under `Disassembly of section .text:` and `0000000000401000 <_start>:`. In the table `⇥` is a tab:

| Line | Expected |
|---|---|
| `  401012:⇥e8 00 00 00 00       ⇥call   401017 <f>` | Text `call   401017 <f>`, Target `0x401017`, Symbol `f` |
| `  401012:⇥e8 00 00 00 00       ⇥call   0x401017` | Target `0x401017`, Symbol empty |
| `  401000:⇥eb 01                ⇥jmp    401003 <odd name>+0x1>` | Target `0x401003`, Symbol `odd name>+0x1` |
| `  401003:⇥e2 fb                ⇥loop   401000 <_start>` | Target `0x401000` |
| `  401005:⇥48 8d 35 24 20 00 00 ⇥lea    rsi,[rip+0x2024]        # 403030 <msg>` | Text `lea    rsi,[rip+0x2024]`, Ref `0x403030`, no Target, Symbol `msg` |
| `  401000:⇥b8 3c 00 00 00       ⇥mov    eax,0x3c` | no Target, no Ref |
| `  401000:⇥68 00 10 40 00       ⇥push   0x401000` | no Target |
| `  401000:⇥3e ff e1             ⇥notrack jmp rcx` | no Target |
| `  401000:⇥ff 15 5f 30 00 00    ⇥call   QWORD PTR [rip+0x305f]        # 9f70 <memcpy@GLIBC_2.14>` | no Target, Ref `0x9f70`, Symbol `memcpy@GLIBC_2.14` |
| `  12:⇥e8 00 00 00 00       ⇥call   17 <f>⇥13: R_X86_64_PLT32⇥puts-0x4` | no Target, Symbol `puts` |
| `  401005:⇥06                   ⇥(bad)` | Text `(bad)` |

Then:
  - `TestParseObjdumpLabelsAndSections`: two sections with one label each give `Sections == []string{".text", ".text2"}`, the right `Section` index, and `Label` on the first instruction of each only.
  - `TestParseObjdumpDropsNonSymbolHeadings`: `<.text>:`, `<.data+0x1000>:` and `<_start+0x5>:` give no `Label`, while a real symbol named `odd name>` does.
  - `TestParseObjdumpLimit`: 100 instruction lines with a limit falling inside line 51 give 50 instructions and `truncated == true`; the partial line is dropped.
  - `TestParseObjdumpSkipsHugeLine`: a 100 KiB line between two valid ones is skipped and both neighbors parse.
  - `TestParseObjdumpSanitizes`: a label holding `\x1b[31m` and `U+202E` contains neither afterwards.
  - `TestFindOverlappingSections`: instructions at address 0 in sections 0 and 1; `Find(0, 1)` returns the one in section 1, `Find(0, -1)` the first. An address inside a 5-byte instruction returns that instruction; one past the end returns false.

- [ ] **Step 2:** Run `go test -tags novulkan ./internal/toolchain -run 'ParseObjdump|FindOverlapping'`. Expected: build failure, `undefined: parseObjdump`.

- [ ] **Step 3: Implement the parser and `Find`.** Read with a `bufio.Reader` through a counter that stops at `limit`. A line is an instruction only if it is spaces, hex, `:`, tab; cut the rest at tabs into opcodes, text and relocation. Rules:
  - The comment starts at the last `# ` followed by a hex address.
  - A direct branch is a mnemonic starting with `j`, or `call`, `loop*` or `xbegin`, after skipping the prefixes `notrack`, `bnd`, `data16` and `rex.W`, whose whole operand is a hex number (optional `0x`) and an optional `<…>`. The AT&T suffixed form `callq` from old binutils counts.
  - Symbol is the text between the first `<` and the **last** `>`.
  - A `<…>:` heading becomes `Label` only when `isSymbol` accepts it. `Disassemble` answers that from `debug/elf`'s `.symtab` and `.dynsym`, matching the raw name at that exact address (and section, for `.o` files); never guess from the name's shape.
  - A relocation clears Target and Ref, and its symbol, minus the `±0x…` addend, becomes Symbol.
  - Replace every rune failing `unicode.IsPrint` with `·`.
  - `Find` binary-searches within each section's contiguous range.

- [ ] **Step 4:** Run the same command. Expected: PASS.

- [ ] **Step 5: Write the failing integration tests** in `disasm_linux_test.go`, building fixtures with `as` and `ld` as the existing linux tests do:
  - `TestDisassembleBuild`, for both syntaxes: a `_start` that calls `f` and loads `msg`. The `call` has `Target` equal to the address of the instruction labelled `f`. Intel text contains `mov    eax,0x3c`; AT&T contains `$0x3c,%eax`.
  - `TestDisassembleStripped`: linked with `ld -s`; the call target is still found and no instruction has a `Label`.
  - `TestDisassembleNoSectionHeaders`: zero `e_shoff`, `e_shnum` and `e_shstrndx` in a copy of the fixture; the instructions equal those of the original, compared by address and opcodes, and `Sections == []string{"segment 0"}`.
  - `TestDisassembleObject`: a `.o` with an extern call and two code sections; the call has no Target and Symbol names the extern.
  - `TestDisassembleStart`: `HasStart` at `f` makes `f` the first instruction, with its `Label`; starting inside `_start` gives a first instruction without one.
  - `TestDisassembleRejects`: text file, truncated ELF header, directory and FIFO each return an error within 2 s; the text file satisfies `errors.Is(err, ErrNotELF)`. A copy with `e_machine` set to `0xb7` returns an error containing `EM_AARCH64`, or succeeds where a multi-architecture objdump is installed.
  - `TestDisassembleCancelled`: a cancelled context returns `context.Canceled`.
  - `TestDisassembleIgnoresLocale`: succeeds with `LC_ALL=pt_BR.UTF-8` set.

  - `TestDisassemblyHeapBudget`: parsing 32 MiB of synthetic instruction lines retains at most 160 MiB of heap, measured with `runtime.ReadMemStats` after `runtime.GC()`. This is an estimate-based ceiling; if it fails, shrink `Insn` (keep the raw line and derive `Opcodes` and `Text`) before raising it.

- [ ] **Step 6: Implement `IsELF` and `Disassemble`.** Stat first and refuse anything that is not a regular file before opening it. Arguments: `-d -w -z`, plus `-r` for `ET_REL` only, `-M intel` or `-M att` for `EM_X86_64` and `EM_386` only, `-j` and `--start-address` when set, then `--` and the absolute path. If the ELF has no section headers, use the segment command under Verified Facts once per executable `PT_LOAD`; use `-m i386` for `EM_386`, and return an error for other machines. On reaching the cap, cancel the process and treat its resulting exit error as success. Set `cmd.WaitDelay` to 1 s. Errors include objdump's first stderr line and, for an unsupported architecture, `elf.Machine.String()`. A missing objdump says `objdump not found: install binutils`.

- [ ] **Step 7: Add `objdump`** to `Doctor` after `ld`, as a required tool (it ships with `as` and `ld`). Update the expected order to `as, ld, objdump, gcc, gdb, nasm, rr` and the stub list in `main_test.go`.

- [ ] **Step 8:** Run `go test -race -tags novulkan ./internal/toolchain ./cmd/asm-ide`. Expected: PASS.

- [ ] **Step 9: Commit** `feat(toolchain): disassemble ELF files with objdump`.

### Task 2: ELF metadata

**Files:** Create `internal/toolchain/elfinfo.go`, `internal/toolchain/elfinfo_linux_test.go`.

**Interfaces — produces:**

```go
type ELFSection struct { Name string; Addr, Size uint64; Exec, Write, Alloc bool }
type ELFSymbol struct { Name string; Addr, Size uint64; Section string; Func bool }

type ELFInfo struct {
	Type, Machine string // "EXEC", "DYN" or "REL"; "EM_X86_64"
	Class         int    // 32 or 64
	Entry         uint64
	PIE           bool // DYN with an interpreter or DF_1_PIE; a shared library is false
	Dynamic       bool // has an interpreter
	Stripped      bool // no .symtab
	Sections      []ELFSection
	Symbols       []ELFSymbol // named and defined, sorted by address then name
}

func ReadELFInfo(path string) (*ELFInfo, error)
// SymbolAt returns the last symbol at or before addr in the same section.
func (e *ELFInfo) SymbolAt(addr uint64) (ELFSymbol, bool)
// Lookup finds a symbol by exact name.
func (e *ELFInfo) Lookup(name string) (ELFSymbol, bool)
```

- [ ] **Step 1: Write the failing tests:** `TestReadELFInfo` over fixtures from `as`/`ld`: static EXEC (`PIE` and `Dynamic` false, `Entry` equals the `_start` symbol), `ld -pie --no-dynamic-linker` (`PIE` true, `Dynamic` false), `ld -shared` (`PIE` false), `ld -s` (`Stripped` true, no symbols, no error), and a `.o` (`REL`). `TestReadELFInfoCorrupt`: section count set to `0xffff`, and a file cut at 100 bytes, both return errors without panicking. `TestSymbolAt`: `f+1` resolves to `f`; an address before the first symbol returns false.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/toolchain -run 'ELFInfo|SymbolAt'`. Expected: build failure.
- [ ] **Step 3: Implement.** Merge `.symtab` and `.dynsym`, dropping duplicates, `STT_FILE` and `STT_SECTION`. Treat `elf.ErrNoSymbols` as an empty list. Sanitize names with Task 1's function. Do not change `internal/debug/elfsyms.go`: it tracks a runtime load offset, a different job.
- [ ] **Step 4:** Re-run. Expected: PASS.
- [ ] **Step 5: Commit** `feat(toolchain): read ELF metadata for binary analysis`.

### Task 3: Analysis target in the coordinator

**Files:**
- Create: `internal/app/analysis.go`, `internal/app/analysis_linux_test.go`
- Modify: `internal/app/app.go` (`StateSnapshot`, `Controller`, `Snapshot`, `Close`), `internal/app/diagnostics.go` (`reportBuild`, next to `loadListing`), `internal/app/debug_actions.go` (`ToggleDisassemblyFlavor`), `internal/app/workspace_actions.go` (`OpenPath`, `OpenFile`), `cmd/asm-ide/main.go` (`run` calls `EnableBuildAnalysis`)

**Interfaces — consumes:** Tasks 1 and 2. **Produces:**

```go
// Analysis is the binary shown in the static disassembly. Its pointers are
// immutable and shared by every snapshot.
type Analysis struct {
	Name    string // file name for an opened binary, the document's name for a build
	Path    string // file to read; a private copy for a build
	Opened  bool   // opened by the user, not built here
	Info    *toolchain.ELFInfo
	Listing *toolchain.Disassembly
	Busy    bool
	Err     string // last failure; an earlier Listing stays available
	Seq     uint64 // +1 when Listing changes
}

func (c *Controller) OpenBinary(path string)
func (c *Controller) CloseBinary() // back to the last build
// EnableBuildAnalysis makes every later successful build load its disassembly.
// Only the window calls it: --headless and --grade share this controller and
// must not run objdump.
func (c *Controller) EnableBuildAnalysis()
```

`StateSnapshot` gains `Analysis Analysis`.

**Decisions:**
- `reportBuild` runs before the build directory is deleted, and the listing must be reloadable afterwards for a syntax change. So copy the built binary there, synchronously, into one `os.MkdirTemp` directory owned by the controller, then disassemble the copy in a goroutine. The copy must not delay Run by more than the file copy itself. `Close` removes the directory after `wg.Wait()`.
- Analysis after a build is off by default (see `EnableBuildAnalysis`). When it fails for a build, set `Analysis.Err` only: no log line and no status change, because the build itself succeeded.
- An opened binary wins over builds: a build then updates only the remembered build target, shown again by `CloseBinary`.
- One load at a time. A new request cancels the previous one's context, and a generation counter discards late results.
- The cache key is `{path, size, mtime, syntax, section, start}`. Keep at most two entries, for the current target only: the listing shown and the previous one (the other syntax or window). Listings can be large and a reload takes about 0.3 s. Stat before and after the load; if they differ, reload once, then report `file changed while it was read`.
- Syntax: the user's choice if set. Otherwise a build uses the flavor `lang.DetectSyntaxFlavor` finds in its source, and an opened binary uses Intel. When idle, `ToggleDisassemblyFlavor` flips from the syntax of the listing shown and reloads. `stopDebugLocked` clears `disasmFlavor` when a session ends, so keep the idle choice in its own field, `analysisSyntax`: it survives a debug session, and a toggle made during a session affects only that session. The static header reads `Listing.Syntax`, never `DisasmFlavor`, which is empty when idle.
- `OpenPath` and `OpenFile` send ELF files to `OpenBinary` instead of loading them as text. For `asm-ide /bin/ls` do not open `/bin` as the workspace.

- [ ] **Step 1: Write the failing tests** with real `as`/`ld`/objdump, waiting with `waitForCondition`:
  - `TestNoAnalysisByDefault`: a controller without `EnableBuildAnalysis` builds and leaves `Analysis` zero and no temporary copy.
  - `TestAnalysisFailureIsQuiet`: a fake backend whose output is not ELF sets `Err` and leaves status and logs as they were.
  - `TestAnalysisAfterBuild`: after `RunBuildAndExec`, `Listing` holds the program and `Analysis.Path` still exists after the build directory is gone; after `Close` it does not.
  - `TestAnalysisSyntaxToggleCached`: toggling twice returns the *same* `*Disassembly` pointer as at first.
  - `TestAnalysisSyntaxSurvivesDebug`: choose AT&T for an Intel source while idle, debug, stop; the static listing is still AT&T.
  - `TestOpenBinaryKeepsPriority`: open a binary, build, the opened one is still shown; `CloseBinary` shows the build.
  - `TestOpenBinaryLatestWins`: two `OpenBinary` calls in a row end on the second.
  - `TestAnalysisFileReplaced`: replace the file with a different program, toggle syntax, the new program is listed. Delete it, toggle again: `Err` is set and the previous `Listing` remains.
  - `TestOpenBinaryNotELF`: `Err` contains `not an ELF file`; no tab opens.
  - `TestOpenPathELF`: `OpenPath` on an ELF sets `Analysis.Opened` and leaves `WorkspaceRoot` unchanged.
  - `TestCloseDuringLoad`: `Close` right after opening a large file returns within 2 s.
  - `TestSnapshotAnalysisAllocs`: `testing.AllocsPerRun` on `Snapshot` is equal with a 500,000-instruction listing and with none.
- [ ] **Step 2:** Run `go test -race -tags novulkan ./internal/app -run 'Analysis|OpenBinary|OpenPathELF|CloseDuringLoad'`. Expected: build failure.
- [ ] **Step 3: Implement** to the decisions above. Log one line per opened binary: `[binary] ls: 21,430 instructions`, with ` (partial)` when truncated.
- [ ] **Step 4:** Re-run, then `make test-race`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(app): load a static disassembly after builds and for opened binaries`.

### Task 4: `--disasm` mode

**Files:** Create `internal/headless/disasm.go`, `internal/headless/disasm_linux_test.go`. Modify `cmd/asm-ide/cli.go`, `cmd/asm-ide/cli_test.go`, `docs/headless.md`, `CHANGELOG.md`.

**Interfaces — produces:**

```go
type DisasmOptions struct { Path, Assembler, Syntax, Symbol, Format string }
func RunDisasm(ctx context.Context, opts DisasmOptions, deps Deps, stdout, stderr io.Writer) int
```

`asm-ide --disasm [--syntax intel|att] [--symbol NAME] [--assembler gas|nasm] [--format json|text] FILE`. An ELF file is read directly; anything else is built first, as in `--size`. `--symbol` prints from that symbol up to the next one. The default syntax is `intel`. JSON:

```json
{"schema": 1, "path": "a", "machine": "EM_X86_64", "entry": 4198400, "syntax": "intel", "truncated": false,
 "insns": [{"addr": 4198418, "section": ".text", "bytes": "e8 00 00 00 00", "text": "call   401017 <f>", "target": 4198423, "symbol": "f"}]}
```

`label`, `target`, `ref` and `symbol` are left out when absent; `target` and `ref` use pointers so address 0 survives.

- [ ] **Step 1: Write the failing tests:** `TestRunDisasmELF`, `TestRunDisasmSource`, `TestRunDisasmSymbol` (only `f`'s instructions), `TestRunDisasmUnknownSymbol` (exit 2, stderr names it), `TestRunDisasmBuildError` (exit 1, empty stdout), `TestRunDisasmText` (no byte below 0x20 other than tab and newline), `TestRunDisasmTruncatedObjectTarget` (a relocated call in a `.o` has no `target` key). In `cli_test.go`: `--disasm` without a file and `--syntax masm` both exit 2.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/headless ./cmd/asm-ide -run 'Disasm|UsageErrors'`. Expected: FAIL.
- [ ] **Step 3: Implement.** Follow `RunSize`. For `--symbol`, pass its address as `Start` so symbols beyond the cap work. When truncated, print `asm-ide: listing stops at 0x…; use --symbol` to stderr and exit 0.
- [ ] **Step 4:** Re-run, then `make gdb-matrix`. Expected: PASS with no skips. The matrix runs all `internal/headless` tests, so this also checks the parser against each distribution's older binutils; everything above was measured on 2.47 only.
- [ ] **Step 5:** Document the mode and schema in `docs/headless.md` ("three modes" becomes "four modes") and add a changelog entry.
- [ ] **Step 6: Commit** `feat(headless): add --disasm`.

### Task 5: Static listing in the Disasm tab

**Files:**
- Create: `internal/ui/panels/static_disasm.go`, `internal/ui/panels/static_disasm_test.go`, `docs/binary-analysis.md`
- Modify: `internal/ui/panels/disasm.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/explorer.go`, `internal/app/commands.go`, `internal/app/export.go`, `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces — consumes:** `StateSnapshot.Analysis`. **Produces:**

```go
type staticRow struct {
	index  int // instruction this slot belongs to; -1 = free
	click  widget.Clickable // select
	follow widget.Clickable // go to Target or Ref
}
// staticRowPool must exceed the rows any window can show at once.
const staticRowPool = 512
func (s *Shell) staticRowFor(i int) *staticRow // slot i%staticRowPool, reset when it changes owner
func (s *Shell) layoutStaticDisasm(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions
```

New commands, palette-only: `CmdOpenBinary` `binary.open` "Open Binary…", `CmdCloseBinary` `binary.close` "Close Binary".

**Decisions:**
- `layoutDisasm` delegates to `layoutStaticDisasm` when `snap.DebugState == app.DebugIdle` and `Analysis` has a listing, an error or a load in progress. Otherwise the tab is unchanged, except that its empty text becomes `Build, debug or open a binary to view disassembly.`
- `material.List` already lays out only visible rows; the cost to remove is the widgets that grow with the listing, hence the pool.
- A row shows the address, instruction, symbol, and opcodes last. A label is a bold line above its instruction, inside the same list item, so indexes stay equal to instruction indexes. Selection uses the active-row background plus a `›` marker, never color alone.
- Header: name, instruction count, `partial` when truncated, the syntax button, and `✕` for an opened binary. While loading, the old listing stays with `Loading…`; `Err` shows in the error color as text.
- "Open Binary…" is a new explorer prompt mode beside `explorerModeOpenFolder`; it takes a typed path.
- Copy Panel copies at most 10,000 instructions around the selection and says so in its status message.

- [ ] **Step 1: Write the failing tests:** `TestStaticDisasmShownWhenIdle` (idle shows static, a stopped session shows live, stopping it returns to static), `TestStaticRowPoolBounded` (a 500,000-instruction listing scrolled to the end keeps 512 slots; a click on a visible row selects that instruction's index), `TestStaticRowSlotReset` (a slot moved from row 3 to row 515 delivers no stale click), `TestOpenBinaryPrompt` (submitting a path calls `OpenBinary`; empty input shows `Enter a file path.`), and a render pass over every built-in theme at 1280×800 and 900×650, as in `TestInspector…`. `TestStaticDisasmFrameAllocs`: `testing.AllocsPerRun` for a frame is the same, within 5 allocations, for 500,000 instructions as for 1,000. Skip both allocation tests under the race detector.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/ui/panels -run 'Static|OpenBinary'`. Expected: build failure.
- [ ] **Step 3: Implement.**
- [ ] **Step 4:** Re-run, then `make test-race`. Expected: PASS.
- [ ] **Step 5: Check it in the real window** (`run` skill): build a program, open `/usr/bin/gdb`, scroll to the end, toggle syntax, start and stop a debug session. Attach a screenshot to the review.
- [ ] **Step 6:** Start `docs/binary-analysis.md` (opening a file, partial listings, what linear disassembly gets wrong) and update shortcuts and changelog.
- [ ] **Step 7: Commit** `feat(ui): show a static disassembly when no session is active`.

### Task 6: Navigation

**Files:** Modify `internal/app/analysis.go`, `analysis_linux_test.go`, `commands.go`, `internal/ui/panels/static_disasm.go` and its test, `docs/binary-analysis.md`, `docs/shortcuts.md`, `CHANGELOG.md`.

**Interfaces — produces:**

```go
// Analysis gains:
//	Selected int    // index into Listing.Insns; -1 = none
//	NavSeq   uint64 // +1 when the view should scroll to Selected
//	CanBack, CanForward bool
func (c *Controller) SelectInsn(i int)
func (c *Controller) GotoBinary(expr string) error // 0x401000, 401000h, a symbol, or symbol+0x10
func (c *Controller) FollowInsn(i int)             // Target, else Ref, else Symbol
func (c *Controller) BinaryBack()
func (c *Controller) BinaryForward()
```

Commands: `CmdBinaryGoto` `binary.goto` "Go to Symbol or Address…" `Ctrl+G`; `CmdBinaryBack` `binary.back` `Alt+Left`; `CmdBinaryForward` `binary.forward` `Alt+Right`. `Enter` follows the selected row and Up/Down move the selection while the panel has focus. All three chords are free in every preset today; the existing keymap tests must stay green.

**Decisions:**
- A symbol name wins over a number; hex without `0x` is accepted only if no symbol matches. An address inside an instruction selects that instruction and logs `0x401003 is inside the instruction at 0x401000`.
- **Outside the loaded window:** if the address is in an executable section, load a new window with `Start` at the enclosing symbol when that is less than 1 MiB before it, else at the address itself. A truncated listing ends with a `Continue from 0x…` row that does the same. Going back restores the earlier window from the cache or reloads it.
- An address in a data section has no instruction. For `FollowInsn` on a Ref and for `GotoBinary`, return `0x403030 is data (.data)` to the status line.
- **Anchored windows.** A window is anchored when it starts at a section or executable-segment start, at a symbol, at the ELF entry point, or at the end of an anchored window (`Continue from`). One started at a typed address with no symbol near it is not: decoding may be out of step with the real instructions. An unanchored window shows `unverified alignment` in the header and offers no breakpoint, run-to or set-PC action.
- In a `.o`, targets resolve in the selected instruction's section, and symbols carry their section.
- History holds 100 `{section, address}` entries, not indexes, so it survives a syntax change. A new target clears it.

- [ ] **Step 1: Write the failing tests:** `TestGotoBinary` (a table over all four forms, unknown names, empty input, data addresses, mid-instruction addresses), `TestFollowAndBack` (call to `f`, back, forward), `TestSelectionSurvivesSyntaxToggle` (same address), `TestGotoOutsideWindow` (override the output cap through an unexported controller field so the fixture truncates; go to its last function, then back), `TestWindowAnchoring` (a stripped fixture: section start, entry and `Continue from` are anchored, a typed mid-instruction address is not), `TestObjectFileNavigation` (a jump in `.text2` stays in `.text2`). UI: `TestBinaryKeys` for `Ctrl+G`, `Enter`, `Alt+Left`, and Escape returning to the editor.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/app ./internal/ui/panels -run 'Goto|Follow|Selection|WindowAnchoring|ObjectFile|BinaryKeys'`. Expected: FAIL.
- [ ] **Step 3: Implement.** `Ctrl+G` focuses the Disasm tab and a single-line field in its header; errors appear beside the field.
- [ ] **Step 4:** Re-run, then `make ci`. Expected: PASS.
- [ ] **Step 5:** Update the docs, and add the linear-sweep and output-cap entries to `docs/tech-debt.md`.
- [ ] **Step 6: Commit** `feat: navigate the static disassembly`.

**Phase 1 is shippable here.**

---

## Phase 2 — Analysis views

### Task 7: Overview, Symbols and Strings

**Files:** Modify `internal/toolchain/elfinfo.go` and its test, `internal/app/analysis.go`. Create `internal/ui/panels/binary_views.go`, `binary_views_test.go`. Update docs and changelog.

**Interfaces — produces:**

```go
type Hardening struct { NX, Canary bool; RELRO string } // RELRO: "none", "partial" or "full"
type ELFString struct { Addr uint64; Section, Text string }
// ELFInfo gains: Interp, BuildID string; Needed, Imports []string; Hardening Hardening;
// Strings []ELFString; StringsTruncated bool
type binaryView uint8 // viewListing, viewOverview, viewSymbols, viewStrings, viewRefs
```

**Decisions:**
- NX: a `PT_GNU_STACK` segment without the execute flag; no such segment means off. RELRO: `PT_GNU_RELRO` is partial, and full when `DF_BIND_NOW` or `DF_1_NOW` is also set. Canary: `__stack_chk_fail` is imported or defined. Show each as words (`NX: on`), and for a program built here explain in the docs that a missing canary is normal for assembly.
- Strings: runs of at least 4 printable ASCII bytes (tab allowed) in allocated, non-executable sections with file contents. Stop at 10,000 strings or 16 MiB read; cut each at 256 bytes.
- The Disasm tab gets a view strip, `Listing · Overview · Symbols · Strings`, in the static state only. Symbols and Strings share one virtualized list with a filter field. Filtering runs when the query or `Seq` changes, never per frame.
- Clicking a symbol goes to it. Clicking a string selects the first instruction whose `Ref` is its address, or says `no direct reference found`.
- In the listing, a `Ref` that points at a known string shows its first 32 bytes as a muted `; "text"`.

- [ ] **Step 1: Write the failing tests:** `TestHardening` (`ld -z execstack`, `-z noexecstack`, `-pie -z relro -z now`), `TestStrings` (4-byte minimum, unterminated string at the section end, `.bss` ignored, both caps), `TestBinaryViewsRender` over all themes, `TestSymbolFilterRunsOnce` (100 frames, one filter pass), `TestStringJumpsToUser`.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/toolchain ./internal/ui/panels -run 'Hardening|Strings|Binary|SymbolFilter|StringJumps'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4:** Compare `/usr/bin/true` with `readelf -ld` by hand, then run `make test-race`. Expected: they agree; PASS.
- [ ] **Step 5: Commit** `feat: add overview, symbols and strings for binaries`.

### Task 8: Cross-references and search

**Files:** Create `internal/toolchain/xref.go`, `xref_test.go`. Modify `internal/app/analysis.go`, `internal/ui/panels/binary_views.go` and tests, docs, changelog.

**Interfaces — produces:**

```go
type XrefKind uint8 // XrefCall, XrefJump, XrefData
type Xref struct { From int; Kind XrefKind } // From indexes Insns
func (d *Disassembly) XrefsTo(addr uint64, section int32) []Xref // sorted by From; section matters only for .o files
// Search matches text case-insensitively with whitespace runs equal, or bytes
// when query starts with "hex:" ("hex:0f 05", "??" matches any byte).
func (d *Disassembly) Search(ctx context.Context, query string, max int) (hits []int, more bool, err error)
func (c *Controller) SearchBinary(query string) // goroutine; results in Analysis.Hits, at most 1,000
```

**Decisions:** Build the xref index inside `Disassemble`, so it stays immutable and off the UI thread. A byte pattern may start inside an instruction and span several; the hit is the instruction where it starts. References cover the loaded window only, and the view says so when the listing is partial. objdump marks only RIP-relative references, so `mov esi,0x403030` in a non-PIE file yields no data reference; state this in the docs.

- [ ] **Step 1: Write the failing tests:** `TestXrefs` (two calls, one jump and one `lea` to known addresses), `TestXrefsObjectSections`, `TestSearchText` (`call f` matches `call   401017 <f>` by mnemonic and symbol; `SYSCALL` matches), `TestSearchBytes` (across an instruction boundary, wildcard, odd digit count is an error), `TestSearchCancelled`, `TestSearchLatestQueryWins`.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/toolchain ./internal/app -run 'Xref|Search'`. Expected: FAIL.
- [ ] **Step 3: Implement.** For text, all whitespace-separated query tokens must occur in the instruction text in order. Add the `References` view for the selected instruction and command `CmdBinarySearch` `binary.search` "Search Disassembly…" (palette-only).
- [ ] **Step 4:** Re-run. Then time `Disassemble` on `/usr/bin/gdb`. Expected: PASS, and under 1.5 s on the development machine.
- [ ] **Step 5: Commit** `feat: add cross-references and search to the disassembly`.

### Task 11: Control-flow graph and layout

Tasks 11 and 12 belong to Phase 2; they are numbered last so that Tasks 9 and 10 keep their numbers.

**Files:** Create `internal/toolchain/cfg.go`, `cfg_layout.go`, `cfg_test.go`, `cfg_linux_test.go`.

**Interfaces — consumes:** Tasks 1 and 2. **Produces:**

```go
var ErrCFGUnsupported = errors.New("control-flow graphs need x86 code")

type EdgeKind uint8 // EdgeJump (unconditional), EdgeTaken, EdgeNext (fall-through)

// CFGBlock is a run of instructions entered only at First and left only after Last.
type CFGBlock struct {
	First, Last int    // inclusive indexes into Disassembly.Insns
	Exit        string // why control leaves the graph here, "" when it does not
	X, Y, W, H  int    // position and size in character cells
}

type CFGEdge struct {
	From, To int // indexes into CFG.Blocks
	Kind     EdgeKind
	Back     bool      // closes a loop
	Points   []CFGPoint // orthogonal polyline, From's bottom edge to To's top edge
}
type CFGPoint struct { X, Y int }

// CFG is immutable. Blocks[0] is the entry; the rest are in address order.
type CFG struct {
	Name    string // "f", or "0x401000" when no symbol is there
	Blocks  []CFGBlock
	Edges   []CFGEdge
	W, H    int
	Partial bool // stopped at maxCFGBlocks
}

const (
	maxCFGBlocks    = 500
	maxCFGBlockCols = 56 // longer lines are cut; blocks show every instruction
)

// ControlFlow builds and lays out the graph of the function containing Insns[insn].
func ControlFlow(ctx context.Context, d *Disassembly, info *ELFInfo, insn int) (*CFG, error)
// BlockAt returns the block containing an instruction index.
func (g *CFG) BlockAt(insn int) (int, bool)

// unexported: layout only sets X, Y, W, H, Points and Back, so tests can call it on synthetic graphs.
func layoutCFG(ctx context.Context, g *CFG) error
```

**Decisions — where a function starts:**
- Function starts are: symbols with `Func` set, the ELF entry point, targets of direct calls in the loaded window, and the start address of an ELF section (or of an executable segment when there are no sections). The first instruction of a loaded window is not one by itself. A plain label is **not** one (see Verified Facts). A call whose target is the very next instruction (`call next; next: pop rbx`) does not count either.
- The entry is the nearest function start at or before the selected instruction. If the selected instruction is not reachable from it, try the labels between the two in ascending order, skipping those already reached, and take the first that reaches the selection. That finds `g` rather than `g.loop` for an uncalled function `g`. If none does, or no start is loaded, begin at the selected instruction and name the graph `0x…`. That is how `main` in a stripped C program is graphed after following the `lea` to it.

**Decisions — following control flow:**
- Explore from the entry and split a block wherever a jump lands. A jump may go backwards or out of the address range; blocks need not be contiguous with each other.
- `call` does not end a block. Conditional jumps (including `loop*`, `jrcxz` and `xbegin`) give one `EdgeTaken` and one `EdgeNext`; direct `jmp` gives one `EdgeJump`.
- Classify by mnemonic after skipping prefixes: Task 1's list plus `rep`, `repz` and `repnz`. Accept AT&T suffixes (`retq`, `jmpq`).
- These end a path. `Exit` holds the quoted text, with `<…>` filled in:

| Case | Exit |
|---|---|
| `ret*`, `lret*`, `iret*`, `sysret*`, `sysexit*` | `returns` |
| `hlt`, `ud2`, `(bad)` | `stops` |
| exit or exit_group through `syscall` or `int 0x80` | `exits the program` |
| `call` to `exit`, `_exit`, `abort` or `__stack_chk_fail` (`@…` suffix ignored; a name with `+0x…` never matches) | `does not return` |
| jump to, or fall-through into, another function start | `continues in <name>` |
| indirect `jmp` | `indirect jump: targets unknown` |
| jump with a relocation symbol | `continues in <symbol>` |
| target not in the loaded window | `continues at 0x…, not loaded` |
| target inside an instruction | `jumps into the instruction at 0x…` |
| no next instruction because the window ends here | `continues at 0x…, not loaded` |
| no next instruction in the section, or an address gap after this one | `runs off the end` |

- When only one side of a conditional jump leaves the graph, `Exit` starts with `if taken, ` or `otherwise, `; when both do, join the two with `; `.
- Exit system calls: walk back from `syscall` or `int 0x80` within the block to the closest instruction whose text names `rax`, `eax`, `ax`, `al` or `ah`, or that is a `call`. It counts only when that instruction's opcodes are one of the sequences under Verified Facts for that kind of call: `syscall` on `EM_X86_64` only, `int 0x80` on both. The result must not depend on the order of exploration: when a later jump splits the block between the two instructions, check again, and if the call no longer qualifies, explore past it. Anything else falls through as usual; a wrong extra edge is better than a hidden one.
- Only `EM_X86_64` and `EM_386`; others return `ErrCFGUnsupported`. At `maxCFGBlocks`, stop exploring, set `Partial`, and give cut paths the Exit `not shown`.

**Decisions — layout:** character cells keep it independent of font and scale, so it runs once, off the UI thread, and needs no display to test. Mark back edges with a depth-first search from the entry; place each block on the layer after its furthest predecessor, ignoring back edges; add dummy nodes where an edge crosses layers; order each layer by the average position of its neighbors, four sweeps. Forward edges run in the gaps between layers and back edges in lanes to the right of every block they pass. Use no graph library. The search and exploration are iterative, not recursive.

- [ ] **Step 1: Write the failing graph tests** in `cfg_test.go`, over hand-built `Disassembly` values:
  - `TestControlFlowShapes`, a table: straight line (1 block, 0 edges), if/else (4 blocks, 4 edges), a loop (`Back` on exactly the closing edge), a block that jumps to itself, and a jump into the middle of an existing block (it is split and joined by an `EdgeNext`).
  - `TestControlFlowExits`: one case per row of the exit table and per spelling of a return under Verified Facts, plus `retq`, `jmpq`, `if taken, ` and `otherwise, `. A call to `<exit@plt>` ends the path; one to `<exit@plt+0x60>` does not.
  - `TestControlFlowExitSyscall`: every listed encoding ends the path, in both syntaxes; `mov eax,60` before `int 0x80` and `mov eax,1` before `syscall` do not; `mov eax,60` followed by `xor eax,eax` or by a `call` does not. A jump landing between `mov eax,60` and `syscall` gives the same graph whether it is found before or after the block it splits.
  - `TestControlFlowWindowEdges`: a window starting inside a function invents no function start there, and one ending inside a function gives `not loaded`, not `runs off the end`.
  - `TestControlFlowLocalLabels`: from any instruction of `f: … again: … jnz again`, the graph is named `f` and includes the loop.
  - `TestControlFlowGetPC`: `call next; next: pop rbx` stays in one function.
  - `TestControlFlowUnreachable`: code after an indirect jump is graphed from its own label; an uncalled `g` with `g.loop` is graphed from `g` when the selection is in the loop; without any label the graph starts at the selection and is named `0x…`.
  - `TestControlFlowObjectSections`: in a `.o`, a jump in section 1 never lands in section 0.
  - `TestControlFlowLimit`: a 2,000-block chain gives 500 blocks and `Partial`. `TestControlFlowUnsupported`: `EM_AARCH64`. `TestControlFlowCancelled`.
- [ ] **Step 2: Write the failing layout tests:** `TestCFGLayout` checks, for every shape above and for 200 random graphs with a fixed seed, that no two blocks overlap, no edge segment crosses the inside of a block, every edge starts and ends on its own blocks, everything lies within `W`×`H`, and two runs give identical results. `TestCFGLayoutIrreducible`: a loop with two entries terminates. `TestCFGLayoutTime`: the 500-block graph finishes within 1 s.
- [ ] **Step 3: Write the failing integration test** `TestControlFlowBuild` in `cfg_linux_test.go`: assemble a `_start` with a compare, a call and an exit syscall followed directly by `f` with a loop. Both syntaxes give the same blocks and edges, and `_start`'s graph contains none of `f`. Repeat with `ld -s`: `f` is still found, through the call to it.
- [ ] **Step 4:** Run `go test -tags novulkan ./internal/toolchain -run 'ControlFlow|CFG'`. Expected: build failure.
- [ ] **Step 5: Implement `ControlFlow`**, then `layoutCFG`.
- [ ] **Step 6:** Re-run with `-race`. Expected: PASS.
- [ ] **Step 7: Commit** `feat(toolchain): build and lay out control-flow graphs`.

### Task 12: Graph view

**Files:** Create `internal/ui/panels/cfg_view.go`, `cfg_view_test.go`. Modify `internal/app/analysis.go`, `analysis_linux_test.go`, `commands.go`, `internal/ui/panels/binary_views.go`, `static_disasm.go`, `shell.go`, `docs/binary-analysis.md`, `docs/shortcuts.md`, `docs/tech-debt.md`, `CHANGELOG.md`.

**Interfaces — consumes:** Task 11, `SelectInsn` and `FollowInsn` (Task 6), the view strip (Task 7). **Produces:**

```go
// Analysis gains: Graph *toolchain.CFG; GraphBusy bool; GraphErr string
func (c *Controller) SetGraphOpen(open bool) // graphs are built only while open
// binaryView gains viewGraph
```

New command, palette-only: `CmdBinaryGraph` `binary.graph` "Show Control-Flow Graph". It opens the Graph view for the selected instruction, or for the entry point when nothing is selected.

**Decisions:**
- While open, build a new graph in a goroutine when the listing changes or the selection leaves the current graph. Selecting inside the current graph keeps the same pointer. A newer request cancels the older one; until it is ready the old graph stays with `Loading…`. A new listing clears the old graph at once, because its indexes no longer apply.
- Draw only the blocks and edges that meet the viewport. The canvas has **one** click area and finds the block and line from the pointer position, so widgets do not grow with the graph. Within a visible block, shape only the lines that meet the viewport, and not at all below 50% zoom, where a block shows only its address.
- Scroll with the wheel, Shift+wheel and dragging. Zoom from 25% to 150% with `−`, `+` and `Fit`; the zoom multiplies `ui_scale` and the editor font size.
- The inspector is narrow, so an `Expand` button draws the graph in place of the editor until `Escape` or `Collapse`. The editor's text, caret and undo history are untouched.
- **Never color alone:** edges carry the word `taken`, `next` or `loop` beside their start, and back edges are also thicker. An unconditional forward jump has no word. The selected block has a thicker border, the selected line the `›` marker. Exit text is the block's last line. Colors are existing `ResolvedTheme` tokens.
- Keyboard: Up/Down move the selected instruction within a block and on to the next block in address order; Tab leaves the canvas; `Enter` follows a call or jump as in the listing; `Escape` collapses, then returns to the listing at the same instruction. The view scrolls to keep the selection visible, without animation. The listing is the text alternative.
- Following a call to another function selects it there, so its graph replaces this one, and `Alt+Left` returns.
- Header: function name, block count, and `partial` when `Partial` is set or the listing is truncated.

- [ ] **Step 1: Write the failing coordinator tests:** `TestGraphOnlyWhileOpen` (closed: `Graph` stays nil through a build and selections), `TestGraphFollowsSelection` (same pointer inside the function, a new one after following a call, the first function again after going back), `TestGraphClearedByNewListing` (toggle syntax: never a graph from the old listing), `TestGraphLatestWins`, `TestGraphError` (`GraphErr` is set and the listing stays usable).
- [ ] **Step 2: Write the failing UI tests:** `TestCFGViewHitTest` (a click on a line selects that instruction at 50%, 100% and 150% zoom and after scrolling), `TestCFGViewKeys`, `TestCFGViewExpandKeepsEditor` (text, caret and undo survive), `TestCFGViewFrameAllocs` (a 500-block graph allocates per frame like a 20-block one with the same blocks visible, and a 5,000-instruction block like a 100-instruction one, within 10 allocations; skipped under the race detector), and `TestCFGViewRender` over every built-in theme at 1280×800 and 900×650.
- [ ] **Step 3:** Run `go test -tags novulkan ./internal/app ./internal/ui/panels -run 'Graph|CFGView'`. Expected: FAIL.
- [ ] **Step 4: Implement.**
- [ ] **Step 5:** Re-run, then `make ci`. Expected: PASS.
- [ ] **Step 6: Check it in the real window** (`run` skill): your own program with a loop, a large function in `/usr/bin/gdb`, and a stripped copy; pan, zoom, expand, follow a call and go back. Attach a screenshot to the review.
- [ ] **Step 7:** Document how to read the graph and what it cannot show: indirect jumps and jump tables, calls that never return other than the four known ones, and code outside the loaded window. Add the jump-table and 500-block limits to `docs/tech-debt.md`.
- [ ] **Step 8: Commit** `feat: show the control-flow graph of a function`.

---

## Phase 3 — Debug the opened binary

### Task 9: Debug engine without symbols

**Files:** Modify `internal/debug/debug.go`, `disasm.go` (`isInstructionStart`), `elfsyms.go` (`loadELFSymbols`), `gdb_mi.go` (load offset in the stop path). Create `auxv_linux.go`, `auxv_other.go`, `auxv_test.go`; add tests to `gdb_mi_linux_test.go`.

**Interfaces — produces:**

```go
// LaunchSpec gains:
// InsnStart reports whether a file address starts an instruction. The engine
// asks it when GDB finds no function there. It may be called from any
// goroutine and must not call back into the engine.
InsnStart func(fileAddr uint64) bool

// Snapshot gains:
LoadBias      uint64 // runtime address minus file address
LoadBiasKnown bool

func readAuxvEntry(pid int) (uint64, error)  // AT_ENTRY from /proc/<pid>/auxv
func parseAuxvEntry(raw []byte) (uint64, bool)
```

- [ ] **Step 1: Write the failing tests:** `TestParseAuxvEntry` (found, missing, odd length); `TestGDBStrippedAddressBreakpoint` (static, `ld -s`; a breakpoint accepted by `InsnStart` is hit, one inside an instruction gets `ErrMidInstruction`, and with `InsnStart` nil the refusal is as today); `TestGDBStrippedRunToEntry` (`RunToAddress` accepts the relocated ELF entry even when `InsnStart` is nil or returns false); `TestGDBStrippedPIELoadBias` (`ld -pie --no-dynamic-linker -s`; `RIP - LoadBias` equals `e_entry` at the first stop). They need only binutils and GDB, so they run in every `gdb-matrix` row.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/debug -run 'Auxv|GDBStripped'`. Expected: FAIL.
- [ ] **Step 3: Implement.** `loadELFSymbols` returns a value with segments and entry even with no symbols. Get the runtime entry from auxv first, using the process ID the VMMap read already uses, and keep today's `&_start` path as the fallback (rr replays). In `isInstructionStart`, consult `InsnStart(addr - bias)` only on the `MIError` branch, only with a known bias, and only for addresses inside the binary's own segments. On that branch the ELF entry address is always accepted, without asking `InsnStart`.
- [ ] **Step 4:** Re-run, then `make test-race`, `make gdb-matrix` and `make rr-test`. Expected: PASS on GDB 12–18, no skips.
- [ ] **Step 5: Commit** `feat(debug): validate breakpoints and find the load address without symbols`.

### Task 10: Debug Binary

**Files:** Create `internal/app/debug_binary.go`, `debug_binary_linux_test.go`. Modify `internal/app/debug_actions.go`, `app.go`, `commands.go`, `internal/ui/panels/static_disasm.go`, `cfg_view.go`, `disasm.go`, `shell.go`, their tests, `docs/binary-analysis.md`, `docs/debugging.md`, `docs/tech-debt.md`, `CHANGELOG.md`.

**Interfaces — produces:**

```go
func (c *Controller) DebugBinary(confirmed bool) // CmdDebugBinary "binary.debug", palette and header button
func (c *Controller) ToggleBinaryBreakpoint(fileAddr uint64)
// StateSnapshot gains: BinaryDebug bool; BinaryConfirm string (path awaiting confirmation);
// BinaryBreakpoints []uint64 (file addresses, sorted)
```

**Decisions:**
- **Extract, do not copy.** Move the launch half of `startDebug` (console, `dbg.Start`, bookkeeping, `consumeDebugEvents`) into `launchDebugLockedOut(gen, launchPlan)`, used by both callers. Do this as a first, behavior-free commit.
- Use `&toolchain.BuildResult{BinaryPath: path}` with an empty `WorkDir`; its `Cleanup` is then a no-op, so the user's file is never deleted. A test pins this.
- **Confirmation:** the first `DebugBinary` for each path and mtime sets `BinaryConfirm`. The dialog reads: `Debugging runs this program with your permissions. ASM-IDE does not sandbox it. Run <path>?` with Cancel focused. The answer is not saved to disk.
- Only `EM_X86_64` files of type EXEC, or DYN with an entry point and `PIE`, qualify. Others get a status message that says why. A file without the execute permission is reported, never `chmod`ed. The working directory is the binary's own; there are no arguments in this version (tech-debt entry).
- **First stop:** for a dynamic program, `consumeDebugEvents` handles the loader stop itself: it records `LoadBias`, calls `dbg.RunToAddress(LoadBias + Entry)` once, and publishes nothing. That stop must not reach history, `StopSeq`, the Console or the UI; the state stays `DebugStarting`. If the hop fails, publish the loader stop as an ordinary stop and log why.
- **Order of breakpoints:** today's launch path starts `applyPending` at once, which would race with the hop. For a binary, start it only after the first *published* stop, when `LoadBias` is known. Source launches keep today's order.
- Breakpoints are stored as file addresses, may be set while idle on an *opened* binary, and are converted with `LoadBias` after the first stop. Builds keep using source breakpoints, because their addresses change on every build.
- **`InsnStart` must not depend on what is on screen.** It accepts an address that is in the breakpoint set, or that starts an instruction in the current listing when that listing is anchored. A breakpoint is checked once, when toggled in an anchored window, and stays valid through navigation and reloads. Both inputs are published as one immutable value through an `atomic.Pointer`, not read under `c.mu`, so the engine can call it from any lock state.
- During the session the static listing stays, with `▶` at `RIP - LoadBias` and the live row actions (run to, set PC). When that address is outside the binary's segments, the tab shows the live GDB window with the note `Outside <name>`. When it is inside but not in the window, load that window. Self-modified code is a documented limit.
- The Graph view (Task 12) stays available during the session: `▶` marks the current line and the view follows it, including into another function. A stop sets `Selected` and advances `NavSeq` but adds nothing to the navigation history; otherwise stepping would fill `Alt+Left`. If Task 12 was dropped, skip this and its test.
- F5 starts what it always did. While `BinaryDebug` is true, `RestartDebug` restarts the binary.

- [ ] **Step 1: Extract the launch path.** Run `make test-race`; expected: PASS with no test edited. Commit `refactor(app): share the debug launch path`.
- [ ] **Step 2: Write the failing tests:** `TestDebugBinaryNeedsConfirmation`, `TestDebugBinaryKeepsFile` (the file exists after stop, restart and `Close`), `TestDebugBinaryStrippedBreakpoint` (set while idle, hit after Continue), `TestBinaryBreakpointSurvivesNavigation` (set in one window, load another, still accepted and hit), `TestUnanchoredWindowRefusesBreakpoint`, `TestDebugBinaryDynamicStopsAtEntry` (`/usr/bin/true` with a breakpoint already set: the first user-visible stop has `RIP - LoadBias == Info.Entry`, `StopSeq == 1`, one history entry, and the breakpoint was sent after it), `TestDebugBinaryRejects` (`.o`, shared library, 32-bit, not executable), `TestRestartDebugBinary`, and in the UI `TestStaticDisasmFollowsRIP`, `TestGraphFollowsRIP` (20 steps leave `CanBack` unchanged) and `TestBinaryConfirmDefaultsToCancel`.
- [ ] **Step 3:** Run `go test -tags novulkan ./internal/app ./internal/ui/panels -run 'DebugBinary|BinaryBreakpoint|Unanchored|FollowsRIP|BinaryConfirm'`. Expected: FAIL.
- [ ] **Step 4: Implement.**
- [ ] **Step 5:** Re-run, then `make ci` and `make gdb-matrix`. Expected: PASS.
- [ ] **Step 6: Check it in the real window:** debug a stripped copy of your own program and `/usr/bin/true`; step, set a breakpoint, step into libc and return.
- [ ] **Step 7:** Finish the docs, including the advice to use a virtual machine for untrusted programs, and mark Milestone 14 complete in the roadmap.
- [ ] **Step 8: Commit** `feat: debug an opened binary`.

## Execution Order

First merge `main` into this branch: it has moved since the plan was written (Milestone 13), and changed `diagnostics.go`, `workspace_actions.go`, `explorer.go`, `keymap.go` and `shell.go`. Check again then that `Ctrl+G`, `Alt+Left` and `Alt+Right` are free.

Tasks 1 → 2 → 3 come first. Task 4 needs 1–2; Task 5 needs 3; Task 6 needs 5. Tasks 7 and 8 need 6 and are independent of each other apart from sharing `binary_views.go`. Task 11 needs only 1–2. Task 12 needs 6, 7 and 11. Task 9 needs nothing here and can run at any time. Task 10 needs 6 and 9, and comes after 12 because it marks the current line in the graph.
