# Milestone 5 — Language Intelligence & Search Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver a single-binary, dialect-aware (Intel + AT&T, GAS + NASM) x86-64 language intelligence and search engine: reproducible generated ISA tables (`x86.csv` + Intel XED via `x/arch/x86/xeddata`), unusual-instruction and clicked-register highlighting, gvcode completion, hover docs with live paused register values, signature help, static syscall hints, Outline, Go-to-Definition (`F12`), Find References (`Shift+F12`), include navigation, in-file Find/Replace with one-step undo `ReplaceAll`, and asynchronous workspace search.

**Architecture:** `internal/lang` stays 100% pure Go (zero `gioui.org` or `gvcode` imports). An offline code generator (`internal/lang/gen`, the only package importing `golang.org/x/arch/x86/x86csv` and `xeddata`) reads pinned BSD-3-Clause `x86.csv`/`x86.v0.2.csv` and Apache-2.0 Intel XED datafiles from `internal/lang/gen/data/` to emit `internal/lang/isa_table_gen.go` byte-identically. `internal/lang` builds on the generated table with register-family lookup, original hover prose + external reference URLs, signature help, basic-block static Linux x86-64 syscall analysis, document outline/include extraction, a multi-file `WorkspaceIndex` (go-to-definition, find references, context-aware completion), and UTF-8 rune-offset search. `internal/app` adds workspace source snapshotting, `RevealLocation`, `GotoDefinition`, `FindReferences`, async `SearchWorkspace`, and five new shortcuts in `commands.go`. `internal/ui/panels` wires gvcode's `Completion`, `HoverEvent`, `PaintOverlay`, `AddDecorations`, and `ReplaceAll` APIs with theme-compliant overlays, an inline Find/Replace bar, `Files | Outline | Search` sidebar tabs in `ExplorerPanel`, and a `Console | References` switcher in `Console`.

**Tech Stack:** Go 1.27.5 (`encoding/csv`, `go/format`, `regexp`, `os.OpenRoot`, stdlib), `golang.org/x/arch v0.28.0` (codegen/tests in `internal/lang/gen` only — never imported by `internal/lang` or `cmd/ayra-ide`), Gio v0.10.3, gvcode v0.8.2 (`Completion`, `HoverEvent`, `PaintOverlay`, `AddDecorations`, `ReplaceAll`).

**Spec:** `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` → "Milestone 5: Language Intelligence & Search" (line 124) and "Research Constraints" (lines 55–65). Architecture: `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`.

## Global Constraints

- `internal/config`, `internal/workspace`, `internal/lang`, `internal/toolchain`, `internal/debug`, and `internal/app` MUST NOT import `gioui.org` or `github.com/oligo/gvcode` (AGENTS.md boundary rule 1).
- Only `internal/lang/gen` may import `golang.org/x/arch/...`; neither `internal/lang` nor `cmd/ayra-ide` may import `golang.org/x/arch`, keeping the shipped binary lean.
- **Strict licensing boundary (Roadmap Constraint 3):** Only BSD-3-Clause `x86.csv`/`x86.v0.2.csv`, Apache-2.0 Intel XED data, Linux kernel UAPI syscall ABI numbers, and original self-written prose with external reference URLs are permitted. NEVER bundle, fetch, or copy prose from `uops.info`, `uiCA`, `OSACA`, Intel SDM text, `felixcloutier.com` text, or `asm-lsp`/`Opcodes`.
- **Coordinate convention:** All `lang` span offsets (`Start`, `End`) are **0-based half-open rune offsets** `[Start, End)` matching `gvcode.TextRange` and `decoration.Decoration`. All user-facing positions (`Line`, `Col`) are **1-based** matching `app.Diagnostic`, `app.Reveal`, and `lineColOffset`. Note `gvcode.Editor.CaretPos()` returns **0-based** `(line0, col0)` — always convert explicitly (`line1 = line0 + 1`).
- **No hardcoded colors or fonts in UI panels or overlays:** Completion popup, hover card, signature-help strip, find/replace bar, Outline, Search, and References read strictly from `ResolvedTheme.Palette` and the 7 typed `config.FontSection` styles. Do NOT use gvcode's built-in `completion.CompletionPopup` (it embeds hardcoded RGB `kindColor*` constants); implement a theme-compliant `asmCompletionPopup` satisfying `gvcode.CompletionPopup`.
- **Safe workspace reads:** All unopened workspace file reads for symbol indexing and workspace search MUST resolve through `workspace.SafeJoin` and `os.OpenRoot`, cap file count (`maxSearchFiles = 2000`) and file size (`maxSearchFileBytes = 2 << 20`), and skip binary files (containing NUL bytes). Never block the Gio frame loop with disk walks.
- **Offline, deterministic tests & codegen:** `go generate ./internal/lang` and `go test` MUST run 100% offline against committed pinned inputs in `internal/lang/gen/data/`.
- **Shortcuts & docs parity:** Every new keyboard command goes in `internal/app/commands.go` and `docs/shortcuts.md` (`TestShortcutsDocMatchesTable` enforces exact parity). `Ctrl+Space` is registered directly via `gvcode.Trigger.KeyBinding` and documented under `docs/shortcuts.md` → `Contextual keys`.
- Build and test with `-tags novulkan`; `make ci` (build, vet, `golangci-lint`, `go test -race -count=1`) must pass with zero skipped tests. Follow Modern Go 1.27 idioms (`wg.Go`, `strings.SplitSeq`, `slices.Sorted(maps.Keys(...))`, `cmp.Or`, `min`/`max`, `t.Context()`).
- Every user-visible change gets a line under `CHANGELOG.md` `[Unreleased]`; every exported identifier gets an intent-focused GoDoc comment.

## Rulings (decisions the spec leaves open)

1. **Folding spike decision (gvcode v0.8.2):** Audited `github.com/oligo/gvcode@v0.8.2` (`internal/layout/text_layout.go`, `textview/text.go`, `textview/line.go`). Paragraphs are laid out linearly from the piece-table buffer with no hidden-line map, fold-range abstraction, or line-skip hook. Per the roadmap ("only if a gvcode spike shows it is feasible; v0.8.2 has no folding support"), code folding is **deferred** rather than forked/hacked into gvcode; Task 8 records this decision in the roadmap spec.
2. **Pinned ISA inputs & XED import flow:** `internal/lang/gen/data/` commits the pinned BSD-3-Clause `x86.csv` and `x86.v0.2.csv` (from `golang.org/x/arch@v0.28.0`) plus pinned Apache-2.0 Intel XED metadata (`all-widths.txt`, `all-element-types.txt`, `all-state.txt`, `all-extra-widths.txt`) and `xed-extensions.txt` containing AVX-512, VMX, and APX instruction objects in `xeddata.Reader` format, accompanied by `LICENSE.x86csv`, `LICENSE.xed`, and `MANIFEST.sha256` (exact upstream URLs, tag/commit SHAs, and file SHA-256 digests). `internal/lang/gen` includes a `-import-xed <xed-checkout>` mode that extracts AVX-512, VMX, and APX objects from an Intel XED repository checkout (stripping keys unknown to `x/arch/x86/xeddata.Reader` such as `SHORTNAME`/`NELEM`) so refreshing from a newer Intel XED tag is one repeatable command, while `go generate ./internal/lang` runs strictly offline from `internal/lang/gen/data/` and regenerates `internal/lang/isa_table_gen.go` byte-identically.
3. **Unusual-instruction highlighting:** Add `TokenUnusualMnemonic` to `internal/lang/tokenizer.go` and `ScopeUnusualMnemonic` (`"asm.unusual"`) to `internal/ui/theme/resolver.go`, rendered with `gvsyntax.Bold | gvsyntax.Underline` (non-color cue) in `p.Warning`. Upgrade `Warning on EditorBg` and `Warning on ActiveLineBg` in `internal/config/contrast_test.go` from `uiMin` (3.0) to `textMin` (4.5 / 7.0 HC) to enforce WCAG 2.2 AA/AAA legibility across all 5 built-in themes. Unusual set covers `SYSCALL`/`SYSRET`/`SYSENTER`/`SYSEXIT`, `CPUID`, `RDTSC`/`RDTSCP`/`RDRAND`/`RDSEED`, `UD2`, software interrupts/returns (`INT`/`INT3`/`INTO`/`IRET`/`IRETQ`), privileged control (`HLT`/`CLI`/`STI`/`LGDT`/`LIDT`/`LLDT`/`LTR`/`SGDT`/`SIDT`/`SLDT`/`STR`/`LMSW`/`SMSW`/`INVLPG`/`INVPCID`/`RDMSR`/`WRMSR`/`RDPMC`/`WBINVD`/`INVD`/`SWAPGS`/`CLTS`/`XSETBV`), I/O (`IN`/`INSB`/`INSW`/`INSD`/`OUT`/`OUTSB`/`OUTSW`/`OUTSD`), and VMX (`VMCALL`/`VMLAUNCH`/`VMRESUME`/`VMXON`/`VMXOFF`/`VMREAD`/`VMWRITE`/`VMPTRLD`/`VMPTRST`/`VMCLEAR`/`VMFUNC`/`INVEPT`/`INVVPID`).
4. **Clicked-register highlighting:** Moving the caret onto any `TokenRegister` highlights every `TokenRegister` occurrence in the same architectural register family (e.g., clicking `eax` or `%rax` highlights `rax`, `eax`, `ax`, `al`, `ah` across the file, ignoring comments, strings, and label substrings like `my_rax`). Uses gvcode decoration source `"asm-reg-highlight"` (`Priority: 1`, `Border` in `p.Register` + subtle `Background` in `p.SelectionBg`), coexisting cleanly with gvcode's built-in `"_word_highlight"` (priority 0), `"asm-diagnostics"`, and `"asm-find"`.
5. **Static syscall hints without gvcode inlays:** Because gvcode v0.8.2 lacks end-of-line `InlayText` decorations, static syscall hints (`mov eax, 60` before `syscall` → `exit(rdi)`) are surfaced in two high-visibility, zero-hack places: (a) a live accented pill in the Editor Info Bar (`syscall 60 → exit(rdi)`) whenever the caret sits on either the `syscall` line or its linked `rax`/`eax` load line, and (b) inside the Hover card when hovering either line, showing the full Linux x86-64 signature and argument register mapping (`rdi`, `rsi`, `rdx`, `r10`, `r8`, `r9`).
6. **UI placement for Outline, Workspace Search, Find/Replace, and References (1280×800 friendly):**
   - **Left sidebar (`ExplorerPanel`):** compact `Files | Outline | Search` mode switcher at the top. `Outline` lists current file sections (`.text`, `.data`, `.bss`, `.rodata`) and labels/macros/constants with clickable reveal; `Search` (`Ctrl+Shift+F`) hosts the workspace search input, `Aa`/`W`/`.*` toggles, and clickable `relPath:line: snippet` matches.
   - **Editor pane:** collapsible inline Find/Replace bar (`Ctrl+F` / `Ctrl+H`) directly below `layoutEditorInfoBar` so search never covers code lines; Hover and Signature Help float via `s.editor.PaintOverlay`.
   - **Bottom pane (`Console`):** compact `Console | References` tab switcher in the Console header; `Shift+F12` populates and activates `References` with full-width clickable `file:line: snippet` rows.
7. **Hover dismissal & gvcode `pointer.Leave` quirk:** In gvcode v0.8.2 (`internal/gesture/hover.go`), `pointer.Leave` clears `isHovering` without emitting `HoverEvent{IsCancel: true}`. `Shell` therefore clears active hover state not only on `HoverEvent{IsCancel: true}` but also on `ChangeEvent`, `SelectEvent`, tab switch, modal open, completion popup activation, or `Escape`.
8. **New shortcuts (no conflicts):** `F12` Go to Definition (`nav.gotoDefinition`), `Shift+F12` Find References (`nav.findReferences`), `Ctrl+F` Find in File (`edit.find`), `Ctrl+H` Replace in File (`edit.replace`), `Ctrl+Shift+F` Search in Workspace (`search.workspace`), plus `Ctrl+Space` manual completion trigger (registered via gvcode `Trigger.KeyBinding`). `Escape` dismissal order: Completion popup (handled inside `editor.Update`) → Settings → Find/Replace bar → Hover/Signature Help → Console input → Explorer prompt.

## Review Focus

1. **Byte-identical offline ISA regeneration & licensing.** `go generate ./internal/lang` produces zero diff against `internal/lang/isa_table_gen.go` using only pinned BSD-3-Clause `x86.csv`/`x86.v0.2.csv` and Apache-2.0 Intel XED inputs parsed via `x/arch/x86/xeddata`. Coverage includes base x86-64, SSE–AVX2, AES-NI, SHA, AVX-512, VMX, and APX. Test: `TestISATableReproducible` (Task 1).
2. **Dialect fidelity & AT&T suffix safety.** Existing negative suffix tests (`nopq`, `retl`, `syscallq`, `btb`, `bswapw`, `leab`, `pushb`, `popb`, `cmoveb`, `bswapb`) still reject invalid suffixed mnemonics; completion, hover, signature help, static syscall hints, and go-to-definition work in both Intel/NASM and AT&T/GAS files. Tests: `TestTokenizeX86_EdgeCases` (Task 2), `TestHoverAndSignatureHelpDualDialect`, `TestAnalyzeSyscallsDualDialect` (Task 3), `TestWorkspaceIndexCrossInclude` (Task 4).
3. **One-step undo for `ReplaceAll`.** Replacing multiple occurrences via the Find/Replace bar (`s.editor.ReplaceAll`) reverts all replacements in a single `Ctrl+Z` undo step and flushes updated content to `app.Controller`. Test: `TestReplaceAllIsSingleUndoStep` (Task 7).
4. **No hardcoded colors & WCAG 2.2 contrast.** Completion popup, hover card, signature help, find bar, Outline, Search, and References use only `ResolvedTheme.Palette` and typed `FontSection`s; `Warning on EditorBg`/`ActiveLineBg` and `Text on SelectionBg(PanelBg)` pass WCAG 4.5:1 / 7.0:1 HC. Test: `TestBuiltinThemesMeetContrast` (Task 2).
5. **Headless boundary & zero races.** `internal/lang` and `internal/app` import zero UI packages; `internal/lang` imports zero `x/arch` packages; async workspace search cancels cleanly on rapid queries and `Controller.Close()`. Tests: `TestControllerSearchWorkspaceAsyncAndCancel` (Task 5), `make ci` (Task 8).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `go.mod`, `go.sum` | modify | add `golang.org/x/arch v0.28.0` (used only by `internal/lang/gen`) |
| `internal/lang/gen/data/*` | create | pinned `x86.csv`, `x86.v0.2.csv`, `LICENSE.x86csv`, `xed/xed-extensions.txt`, `xed/all-*.txt`, `xed/LICENSE.xed`, `MANIFEST.sha256` |
| `internal/lang/gen/main.go`, `gen.go`, `extract_xed.go`, `gen_test.go` | create | offline ISA generator (`x86csv` + `xeddata`), `-import-xed` extractor, byte-identical reproducibility test |
| `internal/lang/isa.go`, `isa_table_gen.go` | create | `ISAEntry`, `LookupISA`, `CanonicalMnemonic`, `AllMnemonics`, `IsUnusualMnemonic`, `//go:generate`, generated table |
| `internal/lang/tokenizer.go`, `tokenizer_test.go` | modify | `TokenUnusualMnemonic`, generated ISA mnemonic lookup, `k0`–`k7` & APX `r16`–`r31` registers |
| `internal/lang/registers.go`, `registers_test.go` | create | `RegisterInfo`, `LookupRegister`, `RegisterFamily`, `ExtractSubRegister`, `RegisterOccurrences` |
| `internal/lang/isadocs.go`, `isadocs_test.go` | create | original concise ISA prose, RFLAGS table, SDM/reference link-out URLs, `HoverAt` (with live paused register values), `SignatureHelp` |
| `internal/lang/syscall.go`, `syscall_test.go` | create | Linux x86-64 syscall table & per-basic-block static `rax`/`eax` constant tracker (`AnalyzeSyscalls`) |
| `internal/lang/outline.go`, `index.go`, `outline_test.go` | create | `ExtractOutline`, `ExtractIncludes`, `WorkspaceIndex` (`ResolveDefinition`, `FindReferences`, `Complete`) |
| `internal/lang/search.go`, `search_test.go` | create | UTF-8 rune-offset `FindMatches` (`CaseSensitive`, `WholeWord`, `Regex`) & `FileMatch` |
| `internal/config/contrast_test.go`, `theme.go` | modify | enforce `textMin` contrast on `Warning on EditorBg/ActiveLineBg` and `Text on SelectionBg(PanelBg)` |
| `internal/ui/theme/resolver.go`, `resolver_test.go` | modify | `ScopeUnusualMnemonic` (`Bold | Underline`, `p.Warning`) in `EditorColorScheme` and `ScopeForToken` |
| `internal/app/commands.go`, `commands_test.go` | modify | `CmdGotoDefinition` (`F12`), `CmdFindReferences` (`Shift+F12`), `CmdFind` (`Ctrl+F`), `CmdReplace` (`Ctrl+H`), `CmdWorkspaceSearch` (`Ctrl+Shift+F`) |
| `internal/app/app.go` | modify | `StateSnapshot` additions (`RefSymbol`, `References`, `RefVersion`, `SearchQuery`, `SearchResults`, `SearchTruncated`, `SearchBusy`, `SearchErr`) & `Controller` fields |
| `internal/app/lang_actions.go`, `lang_test.go` | create | safe workspace source collector, cached `WorkspaceIndex`, `RevealLocation`, `GotoDefinition`, `FindReferences`, async `SearchWorkspace` |
| `internal/ui/panels/completion.go` | create | `asmTriggerPolicy`, `asmCompletor`, theme-compliant `asmCompletionPopup` on gvcode completion API |
| `internal/ui/panels/hover.go` | create | hover card overlay (`PaintOverlay`), signature-help strip overlay, clicked-register decoration sync, static syscall hint lookup |
| `internal/ui/panels/findbar.go` | create | collapsible Find/Replace bar (`Ctrl+F`/`Ctrl+H`), `"asm-find"` match decorations, single-undo `ReplaceAll` |
| `internal/ui/panels/editor.go` | modify | wire completion, hover, signature help, register highlighting, syscall info-bar pill, Find/Replace bar |
| `internal/ui/panels/explorer.go` | modify | `Files | Outline | Search` sidebar switcher, Outline tree view, Workspace Search view |
| `internal/ui/panels/console.go` | modify | `Console | References` bottom switcher with clickable `file:line` reference rows |
| `internal/ui/panels/shell.go`, `keymap.go` | modify | wire M5 commands, `Escape` dismissal precedence, `HoverEvent`/`SelectEvent` handling, `References` auto-switch |
| `internal/ui/panels/lang_ui_test.go`, `search_ui_test.go`, `shortcuts_test.go` | create/modify | headless Gio tests for completion, hover + live regs, sig help, syscall pill, `F12`/`Shift+F12`, `ReplaceAll` single undo, Outline, Workspace Search |
| `docs/shortcuts.md`, `CHANGELOG.md`, `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`, `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`, `README.md` | modify | shortcuts table + `Ctrl+Space` note, changelog, folding decision, mark M5 complete |

---

### Task 1: Pinned ISA Data & Reproducible Offline Codegen (`x86.csv` + Intel XED via `x/arch/x86/xeddata`)

**Files:**
- Modify: `go.mod`, `go.sum`
- Create: `internal/lang/gen/data/x86.csv`, `internal/lang/gen/data/x86.v0.2.csv`, `internal/lang/gen/data/LICENSE.x86csv`, `internal/lang/gen/data/xed/all-widths.txt`, `internal/lang/gen/data/xed/all-element-types.txt`, `internal/lang/gen/data/xed/all-state.txt`, `internal/lang/gen/data/xed/all-extra-widths.txt`, `internal/lang/gen/data/xed/xed-extensions.txt`, `internal/lang/gen/data/xed/LICENSE.xed`, `internal/lang/gen/data/MANIFEST.sha256`
- Create: `internal/lang/gen/main.go`, `internal/lang/gen/gen.go`, `internal/lang/gen/extract_xed.go`, `internal/lang/gen/gen_test.go`
- Create: `internal/lang/isa.go`, `internal/lang/isa_table_gen.go`

**Interfaces:**
- Produces in `internal/lang/isa.go`:
  ```go
  //go:generate go run ./gen -data ./gen/data -out isa_table_gen.go

  // ISAEntry describes one canonical x86-64 instruction mnemonic generated from
  // pinned x86.csv and Intel XED tables.
  type ISAEntry struct {
      Mnemonic   string   // canonical lowercase Intel mnemonic (e.g. "mov", "vaddps", "vmcall", "push2")
      IntelForms []string // deduplicated 64-bit Intel operand forms (capped at 12 representative forms)
      ATTForms   []string // deduplicated GNU/AT&T forms (capped at 12 representative forms)
      CPUID      []string // sorted required CPUID/ISA tags (e.g. "AVX2", "AES", "SHA", "AVX512F", "VMX", "APX_F")
      Category   string   // broad family ("BASE", "SSE", "AVX", "AVX2", "AES", "SHA", "AVX512", "VMX", "APX", "SYSTEM", "IO")
      CPL        uint8    // minimum privilege ring (0 for privileged instructions, 3 for user-mode)
      XEDFlags   string   // raw XED FLAGS spec when available (e.g. "MUST [ of-mod sf-mod ... ]")
      Unusual    bool     // true for SYSCALL/CPUID/RDTSC/UD2, privileged, I/O, and VMX instructions
  }

  func LookupISA(mnemonic string) (ISAEntry, bool)
  func CanonicalMnemonic(mnemonic string) (string, bool)
  func AllMnemonics() []string
  func IsUnusualMnemonic(mnemonic string) bool
  ```
- Produces in `internal/lang/gen/gen.go`:
  ```go
  func Generate(dataDir string) ([]byte, error)
  func ImportXED(xedRoot, outDir string) error
  ```

- [ ] **Step 1: Add `golang.org/x/arch v0.28.0` and pin `x86.csv` / `x86.v0.2.csv` inputs**

  1. Run `go get golang.org/x/arch@v0.28.0` (already cached in `GOMODCACHE` or fetched cleanly).
  2. Copy `x86.csv`, `x86.v0.2.csv`, and `LICENSE` (as `LICENSE.x86csv`) from `$(go list -m -f '{{.Dir}}' golang.org/x/arch)` into `internal/lang/gen/data/`.
  3. Fetch Intel XED (`https://github.com/intelxed/xed`, Apache-2.0) at a pinned release tag (shallow clone `--depth 1 --branch <tag>` into a temporary directory outside the repo) to obtain `LICENSE` (copy as `internal/lang/gen/data/xed/LICENSE.xed`) and the raw AVX-512 (`datafiles/avx512evex/`), VMX (`datafiles/vt/`, `datafiles/vmfunc/`), APX (`datafiles/apx-f/`), and width/type/state metadata files.

- [ ] **Step 2: Write failing generator tests in `internal/lang/gen/gen_test.go`**

  Tests (all `t.Parallel()`):
  - `TestGenerateFromMiniFixtures`: creates a temp `dataDir` with a small `x86.csv` (including `MOV`, `SHA1MSG1`, `AESENC`, `SYSCALL`), `x86.v0.2.csv` (including `ADC`, `MOVQ`), and `xed/` fixture files (with one `AVX512F` object `VADDPS`, one `VMX` object `VMCALL`, one `APX_F` object `PUSH2`). Calls `Generate(dir)` twice, asserts `bytes.Equal(out1, out2)`, parses the generated Go source with `go/parser`, and verifies every mnemonic and CPUID tag is present.
  - `TestImportXEDNormalizesUnknownKeys`: verifies `ImportXED` extracts `{ ICLASS: ... }` blocks for AVX-512/VMX/APX, drops keys unknown to `golang.org/x/arch/x86/xeddata.Reader` (such as `SHORTNAME`, `NELEM`, `DISASM_INTEL` extras outside the known set), and produces output that `xeddata.NewReader` parses with zero errors.
  - `TestISATableReproducible`: calls `Generate("./data")`, reads `../isa_table_gen.go`, asserts `bytes.Equal(got, want)` (byte-identical regeneration!), and verifies presence of representative mnemonics across all required ISA tiers:
    - Base/unusual: `mov`, `add`, `lea`, `syscall` (`Unusual: true`), `cpuid` (`Unusual: true`), `rdtsc` (`Unusual: true`), `ud2` (`Unusual: true`), `hlt` (`CPL: 0, Unusual: true`), `in` (`Unusual: true`), `out` (`Unusual: true`)
    - SSE/AVX/AVX2/FMA/BMI: `addps`, `vaddps`, `vpaddd` (`AVX2`), `vfmadd213pd` (`FMA`), `bzhi` (`BMI2`)
    - AES-NI & SHA: `aesenc` (`AES`), `sha1msg1` (`SHA`), `sha256rnds2` (`SHA`)
    - AVX-512 (XED): `vpternlogd` or `vcompressps` (`AVX512*`), `kmovw`
    - VMX (XED): `vmcall`, `vmlaunch`, `vmresume`, `vmxon`, `vmxoff`, `vmread`, `vmwrite` (`VMX`, `Unusual: true`)
    - APX (XED): `push2`, `pop2`, `jmpabs` (`APX_F`)

- [ ] **Step 3: Run generator tests and verify they fail**

  Run: `go test -tags novulkan ./internal/lang/gen`
  Expected: FAIL (undefined functions/files).

- [ ] **Step 4: Implement `internal/lang/gen/extract_xed.go`, `gen.go`, `main.go`, and `internal/lang/isa.go`**

  - `internal/lang/gen/extract_xed.go`:
    - `ImportXED(xedRoot, outDir string) error`:
      1. Locates either built `$xedRoot/obj/dgen/` (`all-dec-instructions.txt`, `all-widths.txt`, `all-element-types.txt`, `all-state.txt`, `all-extra-widths.txt`) OR raw `$xedRoot/datafiles/` (`avx512evex/*`, `vt/*`, `vmfunc/*`, `apx-f/*`, plus `xed-widths.txt`, `xed-element-types.txt`, `xed-state-bits.txt`, `xed-extra-widths.txt`).
      2. Extracts all `{ ... }` instruction objects whose `EXTENSION` or `ISA_SET` contains `AVX512`, `VMX`, `VMFUNC`, or `APX` (skipping `not64`-only or `REAL_OPCODE: N` objects).
      3. Keeps only the exact keys accepted by `golang.org/x/arch/x86/xeddata.Reader` (`ICLASS`, `DISASM`, `DISASM_INTEL`, `DISASM_ATTSV`, `ATTRIBUTES`, `UNAME`, `CPL`, `CATEGORY`, `EXTENSION`, `EXCEPTIONS`, `ISA_SET`, `FLAGS`, `COMMENT`, `VERSION`, `REAL_OPCODE`, `OPERANDS`, `PATTERN`, `IFORM`), ensures every `PATTERN` has a paired `OPERANDS`, sorts objects deterministically by `(Iclass, Extension, ISASet)`, and writes `xed-extensions.txt` + metadata files to `outDir`.
      4. Validates round-trip parsing through `xeddata.NewDatabase(outDir)` and `xeddata.NewReader(...)` before returning.
  - `internal/lang/gen/gen.go`:
    - `Generate(dataDir string) ([]byte, error)`:
      1. Parses `x86.v0.2.csv` via `x86csv.NewReader`: skips rows where `Mode64 == "I"` or `inst.HasTag("pseudo")` or `inst.HasTag("pseudo64")`. Records lowercase `IntelOpcode()`, concise `Intel` operand form, `GNU` operand form, `GNUOpcode()` → canonical alias (strictly respecting `attAlias` safety — never adding invalid aliases like `nopq`, `retl`, `syscallq`, `btb`, `bswapw`, `leab`, `pushb`, `popb`, `cmoveb`, `bswapb`), and `CPUID` tags.
      2. Parses `x86.csv` via `encoding/csv` (skipping `#` comment lines): skips rows where `valid-64 == "I"` or tags contain `pseudo`/`pseudo64`. Merges `SHA`, `CLMUL`, and any 64-bit forms/CPUID tags not present in `x86.v0.2.csv`.
      3. Parses `xed/` via `xeddata.NewDatabase(filepath.Join(dataDir, "xed"))` and `xeddata.NewReader(...)`: for each XED `Object`, resolves mnemonic (`cmp.Or(o.DisasmIntel, o.Disasm, strings.ToLower(o.Iclass))`), converts visible operands (`xeddata.NewOperand(db, tok)` where `op.IsVisible()`) into concise Intel operand notation (`zmm`, `ymm`, `xmm`, `k`, `r64`, `r32`, `m512`, `m64`, `imm8`, etc.), records `ISASet`/`Extension` as CPUID tags, `CPL`, and `Flags`.
      4. Applies deterministic unusual-instruction classification (`CPL == 0` OR in the explicit unusual set: `syscall`, `sysret`, `sysenter`, `sysexit`, `cpuid`, `rdtsc`, `rdtscp`, `rdrand`, `rdseed`, `ud2`, `int`, `int3`, `into`, `iret`, `iretq`, `hlt`, `cli`, `sti`, `in`, `insb`, `insw`, `insd`, `out`, `outsb`, `outsw`, `outsd`, `lgdt`, `lidt`, `lldt`, `ltr`, `sgdt`, `sidt`, `sldt`, `str`, `lmsw`, `smsw`, `invlpg`, `invpcid`, `rdmsr`, `wrmsr`, `rdpmc`, `wbinvd`, `invd`, `swapgs`, `clts`, `xsetbv`, `vmcall`, `vmlaunch`, `vmresume`, `vmxon`, `vmxoff`, `vmread`, `vmwrite`, `vmptrld`, `vmptrst`, `vmclear`, `vmfunc`, `invept`, `invvpid`).
      5. Sorts all keys, forms (capped at 12 distinct forms per mnemonic, preferring 64-bit forms first), and CPUID tags deterministically, renders Go source with `// Code generated by internal/lang/gen; DO NOT EDIT.`, and runs `format.Source`.
  - `internal/lang/gen/main.go`: CLI supporting `-import-xed <dir>` (optional one-time import), `-data <dir>`, `-out <file>`.
  - `internal/lang/isa.go`: defines `ISAEntry`, `//go:generate go run ./gen -data ./gen/data -out isa_table_gen.go`, `LookupISA`, `CanonicalMnemonic` (checks `isaTable`, `attAliasToCanonical`, then `attSuffixableMnemonics`), `AllMnemonics` (returns `slices.Clone(sortedMnemonics)`), and `IsUnusualMnemonic`.

- [ ] **Step 5: Run `-import-xed`, write `MANIFEST.sha256`, run `go generate ./internal/lang`, and run tests**

  1. Run `go run ./internal/lang/gen -import-xed <tmp-xed> -data internal/lang/gen/data` and record upstream URLs, pinned commit/tag, licenses, and `sha256sum` of every file under `internal/lang/gen/data/` in `internal/lang/gen/data/MANIFEST.sha256`.
  2. Run `go generate ./internal/lang` twice and verify `git diff` is identical on the second run.
  3. Run: `go test -race -tags novulkan ./internal/lang/...`
  4. Verify `go list -f '{{.Imports}}' ./internal/lang ./cmd/ayra-ide` does NOT contain `golang.org/x/arch`.
  Expected: PASS, zero skips, `isa_table_gen.go` regenerates byte-identically.

- [ ] **Step 6: Commit**

  ```bash
  git add go.mod go.sum internal/lang/isa.go internal/lang/isa_table_gen.go internal/lang/gen/
  git commit -m "feat(lang): generate reproducible x86-64 ISA table from x86.csv and Intel XED"
  ```

---

### Task 2: Tokenizer Upgrade (Generated ISA, Unusual Instructions, AVX-512/APX Registers), Register Families & WCAG Contrast

**Files:**
- Modify: `internal/lang/tokenizer.go`, `internal/lang/tokenizer_test.go`
- Create: `internal/lang/registers.go`, `internal/lang/registers_test.go`
- Modify: `internal/ui/theme/resolver.go`, `internal/ui/theme/resolver_test.go`
- Modify: `internal/config/contrast_test.go`, `internal/config/theme.go` (only if any theme fails `textMin` on `Warning`)

**Interfaces:**
- Additions in `internal/lang/tokenizer.go`:
  ```go
  const (
      // ... existing TokenMnemonic..TokenComment ...
      // TokenUnusualMnemonic identifies system, privileged, I/O, or trap instructions
      // (such as SYSCALL, CPUID, RDTSC, UD2, HLT, IN/OUT, and VMX instructions).
      TokenUnusualMnemonic TokenKind = iota + 8 // appended after TokenComment
  )
  ```
- Produces in `internal/lang/registers.go`:
  ```go
  // RegisterInfo describes an x86-64 register's canonical 64-bit parent, bit width,
  // bit-shift offset within its parent, and System V AMD64 ABI role.
  type RegisterInfo struct {
      Name    string // lowercase name without '%' (e.g. "eax", "ah", "zmm0", "k1")
      Parent  string // canonical 64-bit architectural parent (e.g. "rax", "zmm0", "rip", "k1")
      Bits    int    // 8, 16, 32, 64, 128, 256, 512
      High8   bool   // true for ah, bh, ch, dh (bits 8..15 of parent)
      ABIRole string // e.g. "Caller-saved · Return value / Syscall number"
  }

  func LookupRegister(name string) (RegisterInfo, bool)
  func RegisterFamily(name string) string
  func ExtractSubRegister(name string, parentVal uint64) (val uint64, bits int, parent string, ok bool)
  func RegisterOccurrences(src string, runeOff int) (family string, spans []Token)
  func AllRegisters() []string
  ```
- Additions in `internal/ui/theme/resolver.go`:
  ```go
  const ScopeUnusualMnemonic gvsyntax.StyleScope = "asm.unusual"
  ```

- [ ] **Step 1: Write failing tests in `internal/lang/registers_test.go`, `tokenizer_test.go`, `resolver_test.go`, and `contrast_test.go`**

  - `internal/lang/registers_test.go` (all `t.Parallel()`):
    - `TestLookupRegisterAndSubRegisters`: verifies `ExtractSubRegister` for `rax` (`0x1122334455667788`), `eax` (`0x55667788`, 32b), `ax` (`0x7788`, 16b), `al` (`0x88`, 8b), `ah` (`0x77`, 8b), `r15b` (`0x88`, 8b), `%sil` (strips `%`), `rip`/`eip`, plus `k0`–`k7` and APX `r16`–`r31` metadata.
    - `TestRegisterOccurrencesIntelAndATT`:
      - Intel: clicking `eax` in `"mov rax, 1 ; rax in comment\nadd eax, 2\nmov al, 3\nmy_rax_label:\n"` returns family `"rax"` and 3 spans (`rax`, `eax`, `al`), skipping the comment and `my_rax_label`.
      - AT&T: clicking `%rdi` in `"movq %rdi, %rax\ncmpb $0, %dil\n"` returns family `"rdi"` and 2 spans (`%rdi`, `%dil`).
      - Caret on a mnemonic or whitespace returns `"", nil`.
  - `internal/lang/tokenizer_test.go`:
    - Update `TestTokenizeX86_IntelSyntax` line 126: `{"syscall", lang.TokenUnusualMnemonic}`.
    - Add `TestTokenizeX86_UnusualAndModernISA`: tests `syscall`, `cpuid`, `rdtsc`, `ud2`, `hlt`, `in al, dx`, `out dx, al`, `vmcall` → `TokenUnusualMnemonic`; tests `aesenc`, `sha1msg1`, `vpternlogd`, `push2`, `kmovw` → `TokenMnemonic`; tests `k0`, `k7`, `r16`, `r31d`, `%r20` → `TokenRegister`.
    - Keep `TestTokenizeX86_EdgeCases` negative AT&T suffix test intact (`nopq retl syscallq btb bswapw leab pushb popb cmoveb bswapb` must NOT tokenize as mnemonics!).
  - `internal/ui/theme/resolver_test.go`: assert `ScopeForToken(lang.TokenUnusualMnemonic) == ScopeUnusualMnemonic`.
  - `internal/config/contrast_test.go`: upgrade `Warning on EditorBg` and `Warning on ActiveLineBg` to `textMin`, and add `Text on SelectionBg (PanelBg)` (`over(p.SelectionBg, p.PanelBg)` at `textMin`).

- [ ] **Step 2: Run tests and verify they fail**

  Run: `go test -tags novulkan ./internal/lang ./internal/ui/theme ./internal/config`
  Expected: FAIL.

- [ ] **Step 3: Implement `registers.go`, update `tokenizer.go`, `resolver.go`, and `contrast_test.go`**

  - In `internal/lang/registers.go`:
    - Build the complete architectural register metadata table covering:
      - 64/32/16/8-bit GPRs `rax`–`r15` + `rip`/`eip` + `rflags`/`eflags` + segment registers `fs`/`gs`
      - AVX-512 opmask registers `k0`–`k7` (64-bit)
      - APX extended GPRs `r16`–`r31` + `d`/`w`/`b` variants (64/32/16/8-bit)
      - SIMD vectors `xmm0`–`xmm31` (128-bit), `ymm0`–`ymm31` (256-bit), `zmm0`–`zmm31` (512-bit), sharing family `"zmm<N>"` so clicking `xmm0` also highlights `ymm0`/`zmm0`
    - Assign concise SysV AMD64 ABI roles (`rax`: caller-saved / return value / syscall #, `rdi`..`r9`: args 1–6, `rbx`/`rbp`/`r12`–`r15`: callee-saved, `rsp`: stack pointer, `rip`: instruction pointer, `r10`: syscall arg 4, `r11`: caller-saved / clobbered by syscall).
    - Implement `RegisterOccurrences(src string, runeOff int)`: tokenize `src` with `TokenizeX86(src)`, find the `TokenRegister` where `tok.Start <= runeOff && runeOff <= tok.End`, resolve its `RegisterFamily`, and collect all `TokenRegister` tokens with the same family.
  - In `internal/lang/tokenizer.go`:
    - Add `TokenUnusualMnemonic`.
    - Replace the hand-coded `registers` lookup with `LookupRegister` (so `k0`–`k7` and `r16`–`r31` work automatically).
    - Replace `isMnemonic` with `CanonicalMnemonic(lower)` from `isa.go` (backed by generated `isaTable` + `attAliasToCanonical` + `attSuffixableMnemonics`, plus keeping any existing base mnemonics tested in `tokenizer_test.go`).
    - When `classifyWord` matches a mnemonic, return `TokenUnusualMnemonic` if `IsUnusualMnemonic(lower)` is true, otherwise `TokenMnemonic`.
  - In `internal/ui/theme/resolver.go`:
    - Add `ScopeUnusualMnemonic gvsyntax.StyleScope = "asm.unusual"`.
    - Register `cs.AddStyle(ScopeUnusualMnemonic, gvsyntax.Bold|gvsyntax.Underline, gvcolor.MakeColor(p.Warning), transparent)` in `EditorColorScheme()`.
    - Map `lang.TokenUnusualMnemonic` → `ScopeUnusualMnemonic` in `ScopeForToken`.
  - In `internal/config/theme.go`: if any of the 5 built-in palettes fails the new `textMin` contrast checks in `contrast_test.go`, adjust only the failing token minimally so all 5 themes pass WCAG AA/AAA cleanly.

- [ ] **Step 4: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./internal/lang/... ./internal/ui/theme ./internal/config`
  Expected: PASS, zero skips.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/lang/ internal/ui/theme/ internal/config/
  git commit -m "feat(lang,ui): highlight unusual instructions, modern ISA mnemonics, and register families"
  ```

---

### Task 3: Original ISA Hover Docs, Signature Help & Static Linux x86-64 Syscall Hints (`internal/lang`)

**Files:**
- Create: `internal/lang/isadocs.go`, `internal/lang/isadocs_test.go`
- Create: `internal/lang/syscall.go`, `internal/lang/syscall_test.go`

**Interfaces:**
- Produces in `internal/lang/syscall.go`:
  ```go
  // SyscallSpec defines one Linux x86-64 ABI syscall entry.
  type SyscallSpec struct {
      Number     int
      Name       string   // e.g. "exit", "write", "read"
      Args       []string // ordered register-bound params, e.g. ["rdi=status"] or ["rdi=fd", "rsi=buf", "rdx=count"]
      ShortLabel string   // concise annotation, e.g. "exit(rdi)" or "write(rdi, rsi, rdx)"
      Signature  string   // full signature, e.g. "exit(int status=rdi) -> noreturn"
  }

  // SyscallHint links a static `mov eax, N` (or `xor eax, eax`) load to a following `syscall`.
  type SyscallHint struct {
      SyscallLine int // 1-based line of `syscall`
      LoadLine    int // 1-based line setting rax/eax (0 if same line)
      Spec        SyscallSpec
  }

  func LookupSyscall(num int) (SyscallSpec, bool)
  func AnalyzeSyscalls(src string, flavor SyntaxFlavor) []SyscallHint
  func SyscallHintAtLine(hints []SyscallHint, line1 int) (SyscallHint, bool)
  ```
- Produces in `internal/lang/isadocs.go`:
  ```go
  // LiveRegister supplies a paused debugger register value for hover tooltips.
  type LiveRegister struct {
      Value     uint64
      PrevValue uint64
      Changed   bool
  }

  // HoverDoc is the structured, UI-agnostic tooltip content for a hovered editor position.
  type HoverDoc struct {
      Title       string   // e.g. "MOV", "EAX (32-bit of RAX)", "label: sum_loop", "syscall 60: exit"
      Subtitle    string   // e.g. "AT&T movq -> MOV" or "Caller-saved · Return value"
      Badges      []string // e.g. ["AVX2"], ["RING 0"], ["UNUSUAL"], ["CHANGED"]
      Summary     string   // original concise 1-2 sentence description
      Forms       []string // dialect-matched operand forms (up to 6)
      Flags       string   // affected RFLAGS summary (e.g. "OF, SF, ZF, AF, PF, CF modified")
      LiveValue   string   // formatted live value when paused (e.g. "0x0000002a (42, unsigned 42)")
      SyscallHint string   // e.g. "exit(rdi) — exit(int status=rdi) -> noreturn"
      DocURL      string   // external reference link-out (e.g. "https://www.felixcloutier.com/x86/mov")
  }

  // SigHelp describes operand signature help for the instruction currently being typed.
  type SigHelp struct {
      Mnemonic    string
      Forms       []string // dialect-matched operand forms (up to 6)
      ActiveParam int      // 0-based operand index based on top-level commas before caret
      Summary     string
  }

  // SymbolLookup resolves a workspace symbol for hover without coupling isadocs to WorkspaceIndex.
  type SymbolLookup func(name string) (kind, location, comment, lineText string, ok bool)

  func HoverAt(src string, runeOff int, flavor SyntaxFlavor, liveRegs map[string]LiveRegister, symLookup SymbolLookup) (HoverDoc, bool)
  func SignatureHelp(src string, runeOff int, flavor SyntaxFlavor) (SigHelp, bool)
  ```

- [ ] **Step 1: Write failing tests in `internal/lang/syscall_test.go` and `internal/lang/isadocs_test.go`**

  - `internal/lang/syscall_test.go` (all `t.Parallel()`):
    - `TestAnalyzeSyscallsIntel`:
      - `mov eax, 60\nmov rdi, 0\nsyscall` → `SyscallHint{SyscallLine: 3, LoadLine: 1, Spec.Name: "exit", Spec.ShortLabel: "exit(rdi)"}`.
      - `mov rax, 1\nsyscall` → `write(rdi, rsi, rdx)`.
      - `xor eax, eax\nsyscall` → `read(rdi, rsi, rdx)` (number 0).
      - `SYS_EXIT equ 60\nmov eax, SYS_EXIT\nsyscall` → resolves constant `60` → `exit(rdi)`.
      - Control-flow/clobber reset: `mov eax, 60\ncall helper\nsyscall` → produces NO hint (because `call` clobbers `rax`); `mov eax, 60\nlabel:\nsyscall` → produces NO hint (new basic block).
    - `TestAnalyzeSyscallsATT`:
      - `movl $60, %eax\nxorl %edi, %edi\nsyscall` → `exit(rdi)`.
      - `movq $1, %rax\nsyscall` → `write(rdi, rsi, rdx)`.
      - `.equ SYS_WRITE, 1\nmovq $SYS_WRITE, %rax\nsyscall` → `write(rdi, rsi, rdx)`.
      - `xorl %eax, %eax\nsyscall` → `read(rdi, rsi, rdx)`.
  - `internal/lang/isadocs_test.go` (all `t.Parallel()`):
    - `TestHoverAtMnemonicIntelAndATT`:
      - Hovering `mov` in Intel returns `Title: "MOV"`, non-empty `Summary`, Intel `Forms`, `Flags: "none"`, `DocURL: "https://www.felixcloutier.com/x86/mov"`.
      - Hovering `addq` in AT&T returns canonical `ADD`, `Subtitle` noting AT&T form, AT&T `Forms`, and `Flags` mentioning `OF`, `SF`, `ZF`, `AF`, `PF`, `CF`.
      - Hovering `vaddps` (AVX), `vpternlogd` (AVX-512), `vmcall` (VMX, `UNUSUAL` + `RING 0` badges), `push2` (APX) all return valid `HoverDoc` with CPUID badges and forms.
    - `TestHoverAtRegisterLiveAndIdle`:
      - Idle (`liveRegs == nil`): hovering `%eax` shows `EAX (32-bit of RAX)`, SysV ABI role, empty `LiveValue`.
      - Paused (`liveRegs["rax"] = LiveRegister{Value: 0x11223344fffffffe, PrevValue: 0, Changed: true}`): hovering `eax` shows 32-bit value `0xfffffffe` (`-2`, unsigned `4294967294`) and `"CHANGED"` badge; hovering `ah` shows `0xff` (`-1`, unsigned `255`).
    - `TestHoverAtSyscallSite`: hovering `syscall` or `mov eax, 60` in a syscall sequence populates `SyscallHint` with `"exit(rdi)"`.
    - `TestHoverAtSymbolAndComment`: hovering a label invokes `symLookup` and returns definition location + comment; hovering inside a comment or string returns `false`.
    - `TestSignatureHelpIntelAndATT`:
      - `"mov rax, "` with caret at end → `Mnemonic: "MOV"`, `ActiveParam: 1`, Intel forms.
      - `"mov rax, [rbx + rcx*4, "` → comma inside `[...]` does NOT increment `ActiveParam` (still `1`).
      - `"vfmadd213pd ymm0, ymm1, "` → `ActiveParam: 2`.
      - `"addq $1, "` in AT&T → `ActiveParam: 1`, AT&T forms.
      - `"_start: mov rax, "` → skips leading label, `ActiveParam: 1`.
      - Caret on comment `; mov rax, 1` or on bare label `_start:` returns `false`.

- [ ] **Step 2: Run tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestAnalyzeSyscalls|TestHoverAt|TestSignatureHelp' ./internal/lang`
  Expected: FAIL.

- [ ] **Step 3: Implement `internal/lang/syscall.go` and `internal/lang/isadocs.go`**

  - `internal/lang/syscall.go`:
    - Populate Linux x86-64 syscall table (~100 most used Linux x86-64 syscalls from UAPI `unistd_64.h`: `0 read`, `1 write`, `2 open`, `3 close`, `4 stat`, `5 fstat`, `6 lstat`, `7 poll`, `8 lseek`, `9 mmap`, `10 mprotect`, `11 munmap`, `12 brk`, `13 rt_sigaction`, `14 rt_sigprocmask`, `15 rt_sigreturn`, `16 ioctl`, `20 writev`, `21 access`, `22 pipe`, `24 sched_yield`, `32 dup`, `33 dup2`, `35 nanosleep`, `39 getpid`, `41 socket`, `42 connect`, `43 accept`, `44 sendto`, `45 recvfrom`, `49 bind`, `50 listen`, `56 clone`, `57 fork`, `58 vfork`, `59 execve`, `60 exit`, `61 wait4`, `62 kill`, `63 uname`, `72 fcntl`, `79 getcwd`, `80 chdir`, `83 mkdir`, `84 rmdir`, `87 unlink`, `96 gettimeofday`, `102 getuid`, `104 getgid`, `158 arch_prctl`, `186 gettid`, `202 futex`, `228 clock_gettime`, `231 exit_group`, `257 openat`, `262 newfstatat`, `293 pipe2`, `318 getrandom`, `435 clone3`).
    - Implement `AnalyzeSyscalls(src string, flavor SyntaxFlavor) []SyscallHint`:
      - Pre-scan same-file numeric constants (`NAME equ N`, `.equ NAME, N`, `.set NAME, N`, `%define NAME N`) into `consts map[string]int64`.
      - Walk line by line (1-based), stripping comments (`;`, `#`, `//`).
      - Track `hasRAX bool`, `raxVal int64`, `loadLine int`.
      - Reset `hasRAX = false` on any label definition, control-flow instruction (`call`, `jmp`, `j*`, `ret`, `loop*`), `syscall` (after emitting hint), or non-constant write to `rax`/`eax`/`ax`/`al` (e.g. `add`, `pop`, `imul`, `mov rax, rbx`).
      - Recognize constant loads:
        - `xor eax, eax` / `xor rax, rax` / `xorl %eax, %eax` / `xorq %rax, %rax` / `sub eax, eax` → `raxVal = 0`.
        - Intel `mov` (`rax`/`eax`/`ax`/`al`, immediate or `consts` name) → parse integer (decimal, `0x`/`0b`/`0o`, or NASM trailing `h`).
        - AT&T `mov`/`movb`/`movw`/`movl`/`movq` (`$imm` or `$NAME`, `%rax`/`%eax`/`%ax`/`%al`).
      - On `syscall` (when `hasRAX`), look up `LookupSyscall(int(raxVal))` and append `SyscallHint`.
  - `internal/lang/isadocs.go`:
    - Write original, concise 1-line summaries and explicit RFLAGS descriptions for ~180+ core x86-64 mnemonics (data movement, stack, integer arithmetic, multiply/divide, bitwise/shifts/rotates, bit test/scan, comparison, conditional jumps/moves/sets, call/ret/loop, strings, system/unusual, core SSE/AVX/AVX2/AES/SHA/AVX-512/VMX/APX).
    - For any generated mnemonic without a hand-written summary, synthesize a concise original description from its generated `Category` and `CPUID` tags, and format `XEDFlags` into readable RFLAGS text when present.
    - Build `DocURL` (`https://www.felixcloutier.com/x86/<slug>`) for standard Intel SDM mnemonics (mapping conditional families like `je`/`jne`/`jg` → `jcc`, `cmove` → `cmovcc`, `sete` → `setcc`).
    - Implement `HoverAt`:
      - Tokenize `src`, locate token containing `runeOff` (skipping `TokenComment`, `TokenString`, `TokenNumber`).
      - Handle `TokenMnemonic` / `TokenUnusualMnemonic`, `TokenRegister` (formatting live value + signed/unsigned sub-register value when `liveRegs` has parent), and unrecognized identifier / `TokenLabel` via `symLookup`.
      - Attach `SyscallHint` if `SyscallHintAtLine(AnalyzeSyscalls(src, flavor), line1)` matches.
    - Implement `SignatureHelp`:
      - Slice current line up to caret column (strip comments/strings).
      - Skip optional leading `label:` and prefixes (`lock`, `rep`, `repe`, `repz`, `repne`, `repnz`).
      - Extract first word; require whitespace after the mnemonic (so signature help only activates once the user begins typing operands!).
      - Look up `LookupISA` / `CanonicalMnemonic`, count commas outside `(...)` and `[...]` after the mnemonic → `ActiveParam`.
      - Return dialect-appropriate `Forms` (`ATTForms` for `SyntaxATT` with fallback to `IntelForms`; `IntelForms` for `SyntaxIntel`).

- [ ] **Step 4: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./internal/lang/...`
  Expected: PASS.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/lang/syscall.go internal/lang/syscall_test.go internal/lang/isadocs.go internal/lang/isadocs_test.go
  git commit -m "feat(lang): add original ISA hover docs, signature help, and static syscall hints"
  ```

---

### Task 4: Outline, Include Navigation, Workspace Symbol Index, Go-to-Definition, Find References & Completion (`internal/lang`)

**Files:**
- Create: `internal/lang/outline.go`, `internal/lang/index.go`, `internal/lang/outline_test.go`

**Interfaces:**
- Produces in `internal/lang/outline.go`:
  ```go
  // SymbolKind classifies an outline or indexed assembly declaration.
  type SymbolKind uint8

  const (
      SymbolSection SymbolKind = iota + 1
      SymbolLabel
      SymbolLocalLabel
      SymbolMacro
      SymbolEqu
  )

  func (k SymbolKind) String() string // "section", "label", "local", "macro", "equ"

  // Symbol represents one section, label, macro, or constant declaration.
  type Symbol struct {
      DocID    string
      Name     string // without trailing ':'
      Parent   string // enclosing global label for SymbolLocalLabel
      Kind     SymbolKind
      Section  string // active section name (e.g. ".text", ".data", ".bss")
      Line     int    // 1-based
      Col      int    // 1-based
      Start    int    // 0-based rune start
      End      int    // 0-based rune end
      Comment  string // attached trailing or immediately preceding comment
      LineText string // trimmed source line
  }

  // IncludeRef records one GAS `.include "..."` or NASM `%include "..."` directive.
  type IncludeRef struct {
      DocID   string
      Target  string // raw quoted path inside the directive
      Line    int    // 1-based
      Col     int    // 1-based
      Start   int    // 0-based rune start of the quoted string
      End     int    // 0-based rune end of the quoted string
  }

  func ExtractOutline(docID, src string) []Symbol
  func ExtractIncludes(docID, src string) []IncludeRef
  ```
- Produces in `internal/lang/index.go`:
  ```go
  // TargetKind distinguishes symbol definitions from include files.
  type TargetKind uint8

  const (
      TargetSymbol TargetKind = iota + 1
      TargetInclude
  )

  // DefTarget is a resolved Go-to-Definition destination.
  type DefTarget struct {
      Kind  TargetKind
      DocID string
      Name  string
      Line  int // 1-based
      Col   int // 1-based
  }

  // Reference is one definition or usage of a symbol in the workspace.
  type Reference struct {
      DocID    string
      Name     string
      Line     int // 1-based
      Col      int // 1-based
      Start    int // 0-based rune offset
      End      int // 0-based rune offset
      LineText string
      IsDef    bool
  }

  // CompletionKind tags a completion item for theme coloring and badge text.
  type CompletionKind string // "mnemonic", "register", "directive", "label", "macro", "file"

  // CompletionItem is a UI-agnostic completion suggestion.
  type CompletionItem struct {
      Label       string
      InsertText  string
      Kind        CompletionKind
      Detail      string // short right-aligned summary (e.g. operand form or "label · math.s:12")
      FilterText  string
      Score       int
  }

  // WorkspaceIndex indexes symbols, includes, and workspace file paths across all
  // open and on-disk workspace assembly files. Immutable once built.
  type WorkspaceIndex struct { /* unexported fields */ }

  func BuildWorkspaceIndex(files map[string]string, allRelPaths []string) *WorkspaceIndex
  func (idx *WorkspaceIndex) Outline(docID string) []Symbol
  func (idx *WorkspaceIndex) LookupSymbol(docID, name string) (Symbol, bool)
  func (idx *WorkspaceIndex) ResolveDefinition(docID string, runeOff int) (DefTarget, bool)
  func (idx *WorkspaceIndex) FindReferences(docID string, runeOff int) (symName string, refs []Reference)
  func (idx *WorkspaceIndex) Complete(docID string, runeOff int, prefix string, flavor SyntaxFlavor, assembler string) []CompletionItem
  ```

- [ ] **Step 1: Write failing tests in `internal/lang/outline_test.go`**

  Tests (all `t.Parallel()`):
  - `TestExtractOutlineIntelAndATT`:
    - GAS AT&T file with `.data`, `msg:` (with trailing comment), `.equ BUF_LEN, 64`, `.macro SAVE_REGS`, `.text`, `.globl _start`, `_start:`, `.loop:`. Asserts exact `Symbol` kinds, names, `Section`, `Parent` (`_start` for `.loop`), 1-based `Line`/`Col`, and `Comment`.
    - NASM Intel file with `section .bss`, `buf: resb 64`, `%define SYS_EXIT 60`, `%macro PUSH_ALL 0`, `section .text`, `global _start`, `_start:`, `.done:`. Asserts exact `Symbol` list.
    - Ignores labels inside comments or string literals (`"fake:" ; other:`).
  - `TestExtractIncludes`: parses GAS `.include "lib/io.s"` and NASM `%include 'macros.inc'` and `%include "defs.inc"`, capturing exact `Target` and rune `[Start, End)`.
  - `TestWorkspaceIndexCrossIncludeAndLocalScope`:
    - Workspace with `main.asm` (`%include "inc/math.inc"`, `call sum_vec`, `jmp .done`, `_start:`, `.done:`, `helper:`, `.done:`) and `inc/math.inc` (`sum_vec:`, `%define MAX_N 16`).
    - `ResolveDefinition` on `inc/math.inc` inside `%include "inc/math.inc"` → `DefTarget{Kind: TargetInclude, DocID: "inc/math.inc", Line: 1, Col: 1}`.
    - `ResolveDefinition` on `sum_vec` in `main.asm` → `DefTarget{Kind: TargetSymbol, DocID: "inc/math.inc", Name: "sum_vec", Line: ...}`.
    - `ResolveDefinition` on `.done` inside `_start` resolves to `_start`'s `.done`, while `.done` inside `helper` resolves to `helper`'s `.done`!
    - `ResolveDefinition` on traversal path `%include "../../etc/passwd"` returns `false` (rejected!).
    - `FindReferences` on `sum_vec` returns both the definition (`IsDef: true` in `inc/math.inc`) and the `call sum_vec` reference (`IsDef: false` in `main.asm`), ignoring `"sum_vec"` in strings and `; sum_vec` in comments.
  - `TestWorkspaceIndexComplete`:
    - Instruction position (`"    mo"`): ranks `mov` above labels, includes mnemonics/directives/macros.
    - Operand position in AT&T (`"    movq %r"`): returns `%rax`, `%rbx`, etc. with `%` prefix and ranks registers + workspace labels (`sum_vec`, `MAX_N`) ahead of mnemonics.
    - Operand position in Intel (`"    mov r"`): returns `rax`, `rbx` without `%`.
    - Directive position (`".sec"` in GAS, `"sec"` in NASM): suggests `.section` / `section`.
    - Include path position (`%include "inc/`): suggests `"inc/math.inc"` as `CompletionKind("file")`.

- [ ] **Step 2: Run tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestExtractOutline|TestExtractIncludes|TestWorkspaceIndex' ./internal/lang`
  Expected: FAIL.

- [ ] **Step 3: Implement `internal/lang/outline.go` and `internal/lang/index.go`**

  - `internal/lang/outline.go`:
    - Line-by-line scanner tracking rune offsets (`lineStart`) and active section (`section .text`, `.section .rodata`, `.text`, `.data`, `.bss`, `.rodata`).
    - Captures:
      - Section declarations (`SymbolSection`)
      - Label definitions ending in `:` (distinguishing local labels starting with `.` or `@@` as `SymbolLocalLabel` with `Parent = lastGlobalLabel`, vs global `SymbolLabel`)
      - Macros: GAS `.macro NAME ...`, NASM `%macro NAME ...`, `%define NAME ...` (`SymbolMacro`)
      - Constants: GAS `.equ NAME, expr`, `.set NAME, expr`, NASM `NAME equ expr`, `NAME = expr` (`SymbolEqu`)
      - Attached comments: inline trailing comment on the declaration line, or the immediately preceding comment-only line.
    - `ExtractIncludes`: matches GAS `.include "..."` and NASM `%include "..."` / `%include '...'`, recording exact quote-interior rune offsets and `Target`.
  - `internal/lang/index.go`:
    - `BuildWorkspaceIndex`: iterates `slices.Sorted(maps.Keys(files))` so all symbol/reference lists are deterministic. Extracts outlines and includes per file.
    - Include path resolution: normalizes forward slashes via `path.Clean`, checks relative to `path.Dir(docID)` first then workspace root, rejects any path escaping root (`strings.HasPrefix(clean, "..")` or `path.IsAbs`), verifies target exists in `files` or `allRelPaths`.
    - Identifier extraction at `runeOff`: scans `[a-zA-Z0-9_.$]` (plus leading `%` when matching `%define`? No, `%` is register sigil in AT&T; keep `%` out of symbol identifiers). Skips if `runeOff` is inside a `TokenComment` or non-include `TokenString`.
    - `ResolveDefinition`:
      1. Check if `runeOff` falls inside any `IncludeRef` of `docID` → return `TargetInclude`.
      2. Extract identifier `ident` at `runeOff`. If `ident` is a local label (`.foo`), search `docID`'s symbols matching `Parent == enclosingGlobalLabel` first.
      3. Search `docID`'s symbols, then directly included files' symbols, then remaining workspace files' symbols (sorted by `DocID`).
    - `FindReferences`:
      - Resolves `ident` at `runeOff` (if cursor is on a label definition `foo:`, strips `:`).
      - Scans all files (or only `docID` within the same parent label scope if `ident` is a local `.label`!) using a token-aware word scan that skips comments, strings, mnemonics, registers, and directives, collecting every exact identifier match with 1-based `Line`/`Col`, 0-based `Start`/`End`, `LineText`, and `IsDef`.
    - `Complete`:
      - Determines line context before `runeOff`: inside `.include`/`%include` string → workspace files; before first mnemonic on line → instruction/directive/macro context; after mnemonic → operand context (registers, workspace labels, macros, equs, size directives).
      - Uses dialect (`SyntaxATT` adds `%` to registers and GAS `.directives`; `SyntaxIntel` omits `%` and includes NASM directives).
      - Filters case-insensitively by prefix/subsequence match (`prefix` match > substring match), sorts by `(Score desc, Label asc)`, and caps returned items at 80 for responsive rendering.

- [ ] **Step 4: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./internal/lang/...`
  Expected: PASS.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/lang/outline.go internal/lang/index.go internal/lang/outline_test.go
  git commit -m "feat(lang): add outline, include navigation, go-to-definition, references, and completion"
  ```

---

### Task 5: Search Engine (`internal/lang/search.go`) & Coordinator Wiring (`internal/app`)

**Files:**
- Create: `internal/lang/search.go`, `internal/lang/search_test.go`
- Create: `internal/app/lang_actions.go`, `internal/app/lang_test.go`
- Modify: `internal/app/app.go`, `internal/app/commands.go`, `internal/app/commands_test.go`
- Modify: `docs/shortcuts.md`

**Interfaces:**
- Produces in `internal/lang/search.go`:
  ```go
  type SearchOptions struct {
      CaseSensitive bool
      WholeWord     bool
      Regex         bool
  }

  type TextMatch struct {
      Start    int    // 0-based rune start (matches gvcode.TextRange.Start)
      End      int    // 0-based rune end (matches gvcode.TextRange.End)
      Line     int    // 1-based
      Col      int    // 1-based
      LineText string // trimmed line snippet
  }

  type FileMatch struct {
      DocID   string // open tab ID or workspace RelPath
      RelPath string // display path
      Match   TextMatch
  }

  func FindMatches(src, query string, opts SearchOptions) ([]TextMatch, error)
  ```
- Additions in `internal/app/commands.go`:
  ```go
  CmdGotoDefinition  CommandID = "nav.gotoDefinition"   // "Go to Definition", "F12"
  CmdFindReferences  CommandID = "nav.findReferences"   // "Find References", "Shift+F12"
  CmdFind            CommandID = "edit.find"            // "Find in File", "Ctrl+F"
  CmdReplace         CommandID = "edit.replace"         // "Replace in File", "Ctrl+H"
  CmdWorkspaceSearch CommandID = "search.workspace"     // "Search in Workspace", "Ctrl+Shift+F"
  ```
- Additions in `internal/app/app.go` (`StateSnapshot`):
  ```go
  RefSymbol       string
  References      []lang.Reference
  RefVersion      uint64
  SearchQuery     string
  SearchResults   []lang.FileMatch
  SearchTruncated bool
  SearchBusy      bool
  SearchErr       string
  ```
- Produces in `internal/app/lang_actions.go`:
  ```go
  func (c *Controller) WorkspaceIndex() *lang.WorkspaceIndex
  func (c *Controller) RevealLocation(docID string, line, col int)
  func (c *Controller) GotoDefinition(docID string, runeOff int) bool
  func (c *Controller) FindReferences(docID string, runeOff int) int
  func (c *Controller) SearchWorkspace(query string, opts lang.SearchOptions)
  func (c *Controller) ClearWorkspaceSearch()
  ```

- [ ] **Step 1: Write failing tests in `internal/lang/search_test.go` and `internal/app/lang_test.go`**

  - `internal/lang/search_test.go` (all `t.Parallel()`):
    - `TestFindMatchesBasicAndCase`: case-insensitive vs case-sensitive matches, non-overlapping behavior (`"aa"` in `"aaaa"` returns 2 matches `[0:2]`, `[2:4]`), empty query returns `nil, nil`.
    - `TestFindMatchesWholeWord`: `"rax"` matches `mov rax, 1` and `%rax`, does NOT match `my_rax` or `rax2`.
    - `TestFindMatchesRegexAndInvalid`: regex `r(ax|bx)` matches both; invalid regex `"[unclosed"` returns non-nil error; zero-width regex `^` advances cleanly without infinite looping.
    - `TestFindMatchesUTF8RuneOffsets`: source `"# héllo 世界\nmov rax, 1\n"` — verifies `Start`/`End` are exact **rune** offsets (not byte offsets!) matching `string([]rune(src)[m.Start:m.End]) == "rax"` and `Line == 2`, `Col == 5`.
  - `internal/app/lang_test.go`:
    - `TestControllerGotoDefinitionAcrossInclude`: workspace with `main.s` (`.include "lib.s"`, `call helper`) and unopened `lib.s` (`helper:`). Calls `ctrl.GotoDefinition("main.s", offOfHelper)`: asserts returns `true`, opens `lib.s` as active tab, and sets `Snapshot().Reveal` to `lib.s` at `helper`'s line. Also tests `GotoDefinition` on `.include "lib.s"` opens `lib.s` at line 1.
    - `TestControllerFindReferences`: workspace with `main.s` and `lib.s`; calls `ctrl.FindReferences("main.s", offOfHelper)` → asserts `Snapshot().RefSymbol == "helper"`, `len(References) == 2` across both files, and `RefVersion` incremented.
    - `TestControllerSearchWorkspaceAsyncAndCancel`: workspace with open dirty tab (unsaved edit `"needle_dirty"`) + unopened disk file containing `"needle_disk"` + binary file containing NUL + `"needle_bin"`. Calls `SearchWorkspace("needle", ...)`, waits for `!SearchBusy`, asserts both `"needle_dirty"` and `"needle_disk"` are found while `"needle_bin"` is skipped; calls `SearchWorkspace` rapidly twice and asserts stale results never overwrite newer ones; calls `Close()` while searching and verifies zero races under `-race`.

- [ ] **Step 2: Run tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestFindMatches|TestControllerGotoDefinition|TestControllerFindReferences|TestControllerSearchWorkspace|TestShortcutsDocMatchesTable' ./internal/lang ./internal/app`
  Expected: FAIL.

- [ ] **Step 3: Implement `internal/lang/search.go`, `internal/app/lang_actions.go`, update `app.go`, `commands.go`, and `docs/shortcuts.md`**

  - `internal/lang/search.go`:
    - Build a single-pass byte-offset → `(runeOff, line1, col1)` table or track running rune offset + line starts while scanning matches.
    - For literal search (`!opts.Regex`): use `regexp.QuoteMeta(query)` (or direct `strings.Index` when `!WholeWord && CaseSensitive`), adding `(?i)` when `!opts.CaseSensitive` and `\b` when `opts.WholeWord` (checking identifier boundary runes `isWordRune` on both sides so `$`/`%` work reliably even when query starts with `%` or `.`!).
    - For regex search: compile with `(?m)` (plus `(?i)` when `!opts.CaseSensitive`), skip zero-length matches cleanly (advance 1 rune to prevent infinite loop).
    - Convert every match's `[byteStart, byteEnd)` into exact UTF-8 rune offsets `[Start, End)` and 1-based `(Line, Col)` + trimmed `LineText`.
  - `internal/app/lang_actions.go`:
    - `collectWorkspaceFiles(root string, tree *workspace.FileNode, openTabs []workspace.Document, asmOnly bool) (files map[string]string, allRelPaths []string)`:
      - Runs disk reads **outside `c.mu`** using `workspace.SafeJoin` + `os.OpenRoot(root)`, capping at `maxSearchFiles = 2000` and `maxSearchFileBytes = 2 << 20`, skipping files containing `\x00`.
      - Open tabs' live in-memory `Content` always overrides disk content (and scratch tabs are included when no folder is open!).
    - `WorkspaceIndex()`: builds/returns cached `*lang.WorkspaceIndex` (keyed by workspace generation + open-tab content hash or rebuilt cleanly off-lock for small/medium workspaces; note `lang.BuildWorkspaceIndex` on typical assembly projects takes < 2 ms).
    - `RevealLocation(docID string, line, col int)`: calls `c.showDocument(docID)`, then under `c.mu` sets `c.reveal = Reveal{DocID: docID, Line: max(line, 1), Col: max(col, 1), Seq: c.reveal.Seq + 1}` and calls `c.notify()`.
    - `GotoDefinition(docID string, runeOff int) bool`: builds index, calls `idx.ResolveDefinition(docID, runeOff)`. On match, calls `c.RevealLocation(target.DocID, target.Line, target.Col)` and returns `true`. On miss, logs `[nav] no definition found` and returns `false`.
    - `FindReferences(docID string, runeOff int) int`: builds index, calls `idx.FindReferences(docID, runeOff)`, updates `c.refSymbol`, `c.references`, `c.refVersion++`, logs `[nav] found N reference(s) to <sym>`, notifies UI, and returns count.
    - `SearchWorkspace(query string, opts lang.SearchOptions)`:
      - Increments `c.searchGen`, cancels any previous `c.searchCancel`, sets `c.searchQuery = query`, `c.searchBusy = true`, `c.searchErr = ""`, notifies UI.
      - Spawns goroutine via `c.wg.Go(func() { ... })`: walks open tabs + workspace files off-lock (checking `ctx.Err()` per file), runs `lang.FindMatches`, caps results at `maxWorkspaceMatches = 500` setting `truncated = true`, and commits results under `c.mu` only if `c.searchGen == gen && !c.closed`.
  - `internal/app/commands.go` & `docs/shortcuts.md`:
    - Add the 5 new commands to `commands` in `commands.go` and add their exact table rows to `docs/shortcuts.md`, plus add `Ctrl+Space` (Trigger completion) under `docs/shortcuts.md` → `Contextual keys`.

- [ ] **Step 4: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./internal/lang/... ./internal/app/...`
  Expected: PASS, including `TestShortcutsDocMatchesTable`.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/lang/search.go internal/lang/search_test.go internal/app/ docs/shortcuts.md
  git commit -m "feat(lang,app): add search engine, workspace symbol actions, and navigation shortcuts"
  ```

---

### Task 6: Editor Intelligence UI — Completion Popup, Clicked-Register Highlighting, Hover Card, Signature Help & Static Syscall Hints

**Files:**
- Create: `internal/ui/panels/completion.go`
- Create: `internal/ui/panels/hover.go`
- Create: `internal/ui/panels/lang_ui_test.go`
- Modify: `internal/ui/panels/editor.go`, `internal/ui/panels/shell.go`

**Interfaces:**
- Produces in `internal/ui/panels/completion.go`:
  - `asmTriggerPolicy` implementing `gvcode.TriggerPolicy` (allows `.` and `%` inside prefixes; triggers on `Ctrl+Space`, letters, `.`, `%`, `"`, `/`; cancels on whitespace, `,`, `;`, `#`, `:`, `(`, `)`, `[`, `]`, `\n`).
  - `asmCompletor` implementing `gvcode.Completor` (delegates to `ctrl.WorkspaceIndex().Complete(...)`, sets accurate `TextEdit.EditRange` covering leading `.` or `%`).
  - `asmCompletionPopup` implementing `gvcode.CompletionPopup` (renders styled list + kind badge + detail + count footer using `s.th.Palette` and `config.SectionEditor`, zero hardcoded colors; registers `Up`/`Down`/`Enter`/`Return`/`Tab`/`Escape` commands on `s.editor` while active and removes them on reset).
- Produces in `internal/ui/panels/hover.go`:
  - `hoverState`, `sigHelpState`, `handleHoverEvent`, `updateCaretIntelligence`, `layoutHoverOverlay`, `layoutSigHelpOverlay`, `applyRegisterHighlights`, `activeSyscallHint`.

- [ ] **Step 1: Write failing headless UI tests in `internal/ui/panels/lang_ui_test.go`**

  - `TestCompletionTriggersAndInsertsIntelAndATT`:
    - Sets Intel source `"mov r"`, invokes `asmCompletor.Suggest` / `FilterAndRank` and `DefaultCompletion.OnConfirm(0)` → inserts `"rax"` (no `%`) replacing `"r"`.
    - Sets AT&T source `"movq %r"`, invokes completion → inserts `"%rax"` replacing `"%r"` (no doubled `%%rax`!).
    - Renders `asmCompletionPopup.Layout` across all 5 built-in themes without panicking.
  - `TestClickedRegisterHighlightsFamily`:
    - Loads `"mov rax, 1\nadd eax, 2\nmov rbx, 3\n"` into `Shell`, places caret on `eax`, runs a layout frame → verifies `s.regHighlightFamily == "rax"` and `s.regHighlightCount == 2` (covers `rax` and `eax`, not `rbx`); moves caret to `mov` → clears highlights (`regHighlightCount == 0`).
  - `TestHoverCardWithLivePausedRegister`:
    - Starts stub debug session paused with `RAX = 0x2a`, simulates `gvcode.HoverEvent` on `eax` and on `syscall` (after `mov eax, 60`) → verifies `s.hoverDoc.Title` contains `EAX`, `s.hoverDoc.LiveValue` contains `0x0000002a`, and `s.hoverDoc.SyscallHint` contains `exit(rdi)`, and laying out `Shell` with hover active renders without panicking.
  - `TestSignatureHelpOverlayUpdatesActiveParam`:
    - Loads `"mov rax, "` with caret at end → `s.sigHelp.Mnemonic == "MOV"` and `s.sigHelp.ActiveParam == 1`; renders overlay without panicking.
  - `TestStaticSyscallPillInEditorInfoBar`:
    - Loads `"mov eax, 60\nmov rdi, 0\nsyscall\n"`, places caret on line 0 (`mov eax, 60`) and line 2 (`syscall`) → `s.activeSyscallLabel` equals `"syscall 60 → exit(rdi)"`.
  - `TestF12GotoDefinitionAcrossInclude`:
    - Opens workspace with `main.s` (`.include "lib.s"`, `call helper`) and `lib.s` (`helper:`), puts caret on `helper`, presses `F12` → active tab switches to `lib.s` and caret moves to `helper:` line.

- [ ] **Step 2: Run tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestCompletionTriggers|TestClickedRegister|TestHoverCard|TestSignatureHelp|TestStaticSyscallPill|TestF12GotoDefinition' ./internal/ui/panels`
  Expected: FAIL.

- [ ] **Step 3: Implement `completion.go`, `hover.go`, and update `editor.go` and `shell.go`**

  - `internal/ui/panels/completion.go`:
    - Wire `dc := &completion.DefaultCompletion{Editor: ed}` in `NewShell` with `ed.WithOptions(gvcode.WithAutoCompletion(dc))`.
    - `asmTriggerPolicy`:
      - `CanStart`: allows `Ctrl+Space` (`KeyTrigger`), explicit trigger chars `.`, `%`, `"`, `/`, and `[a-zA-Z_]`. Rejects comments (when `src` line up to caret has `;`, `#`, `//` outside quotes) and non-include strings.
      - `PrefixRange`: scans backwards from `ctx.Position.Runes` across `[a-zA-Z0-9_]` plus a single leading `.` or `%` (or path chars inside an include quote) so `OnConfirm` replaces the entire token cleanly without doubling `%` or `.`!
      - `ShouldCancel`: cancels on terminating chars (`' '`, `'\t'`, `'\n'`, `','`, `';'`, `'#'`, `':'`, `'('`, `')'`, `'['`, `']'`), or when prefix becomes empty on non-`KeyTrigger`.
    - `asmCompletionPopup`:
      - Uses `s.th` (always read via getter so live theme switches update popup colors immediately!): `PanelBg` fill, `Border` stroke, `SelectionBg` selected row highlight, kind pill tinted from `Mnemonic`/`Register`/`Directive`/`Label`/`Accent`, `Text` label, `TextMuted` detail and `"%d / %d"` footer.
      - Registers `Up`, `Down`, `Enter`, `Return`, `Tab`, `Escape` on `editor` when active; `reset()` calls `editor.RemoveCommands(pop)`.
      - After `OnConfirm`, executes `op.InvalidateCmd{}` so next frame's `editor.Update(gtx)` flushes `ChangeEvent` to `Controller` and rehighlights immediately.
  - `internal/ui/panels/hover.go`:
    - `handleHoverEvent(ev gvcode.HoverEvent, snap app.StateSnapshot)`:
      - On `ev.IsCancel`: clears `s.hoverActive`.
      - Otherwise builds `liveRegs` from `snap.Debug.Registers` when `snap.DebugState == app.DebugStopped`, calls `lang.HoverAt(...)` using `s.ctrl.WorkspaceIndex().LookupSymbol`, and appends any overlapping diagnostic message on `ev.Pos.Line + 1` from `snap.Diagnostics`.
    - `updateCaretIntelligence(snap app.StateSnapshot)`:
      - Computes caret rune offset (`caretStart, caretEnd := s.editor.Selection()`).
      - Calls `lang.RegisterOccurrences(text, caretStart)` when `caretStart == caretEnd`; updates `"asm-reg-highlight"` decorations (`Priority: 1`, `Border` in `p.Register`, subtle `Background` in `p.SelectionBg`) only when caret or document changed.
      - Calls `lang.SignatureHelp(text, caretStart, s.syntaxFlavor)` (hidden if `s.completion.IsActive()`).
      - Updates cached `s.syscallHints` on text/flavor change (`lang.AnalyzeSyscalls(text, s.syntaxFlavor)`) and resolves `s.activeSyscallLabel` for `line0 + 1`.
    - `layoutHoverOverlay(gtx layout.Context)` & `layoutSigHelpOverlay(gtx layout.Context)`:
      - Painted inside `layoutEditorPane` right after `s.editor.Layout(gtx, s.th.Shaper)` via `s.editor.PaintOverlay(gtx, pos, ...)`.
      - Styled with `PanelBg`, 1dp `Border`, `SectionEditor`/`SectionWorkspace` fonts, CPUID/UNUSUAL/CHANGED pills (`components.Pill`), `Mnemonic`/`Accent` active parameter highlighting in Signature Help, `RegChanged`/`Success` live value, `Warning` diagnostic/syscall lines, and `TextMuted` reference URL.
  - `internal/ui/panels/editor.go` & `shell.go`:
    - In `Shell.Layout` `editor.Update(gtx)` loop: handle `gvcode.HoverEvent` and `gvcode.SelectEvent` in addition to `gvcode.ChangeEvent`; clear `s.hoverActive` on `ChangeEvent`, `SelectEvent`, tab switch, modal open, or `s.completion.IsActive()`.
    - In `layoutEditorInfoBar`: when `s.activeSyscallLabel != ""`, render a crisp `components.Pill(gtx, s.th, config.SectionWorkspace, s.activeSyscallLabel, p.PanelBg, p.Accent)` between the path label and breakpoints count.
    - In `Shell.dispatch`: handle `app.CmdGotoDefinition` (`caret, _ := s.editor.Selection(); s.ctrl.GotoDefinition(s.loadedTabID, caret)`) and `app.CmdFindReferences` (`caret, _ := s.editor.Selection(); s.ctrl.FindReferences(s.loadedTabID, caret)`).

- [ ] **Step 4: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./internal/ui/...`
  Expected: PASS.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/ui/panels/completion.go internal/ui/panels/hover.go internal/ui/panels/editor.go internal/ui/panels/shell.go internal/ui/panels/lang_ui_test.go
  git commit -m "feat(ui): add completion popup, hover docs, signature help, register highlight, and syscall hints"
  ```

---

### Task 7: In-File Find & Replace Bar (Single-Undo `ReplaceAll`), Explorer `Files | Outline | Search` Tabs & Console `References` Tab

**Files:**
- Create: `internal/ui/panels/findbar.go`
- Create: `internal/ui/panels/search_ui_test.go`
- Modify: `internal/ui/panels/editor.go`, `internal/ui/panels/explorer.go`, `internal/ui/panels/console.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/shortcuts_test.go`

**Interfaces:**
- Produces in `internal/ui/panels/findbar.go`:
  ```go
  type FindBar struct { /* open, replaceMode, inputs, options, matches, activeIdx, errMsg */ }

  func (f *FindBar) OpenFind(seed string)
  func (f *FindBar) OpenReplace(seed string)
  func (f *FindBar) Close()
  func (f *FindBar) Open() bool
  func (f *FindBar) Refresh(text string)
  func (f *FindBar) Decorations(p config.Palette) []decoration.Decoration
  func (f *FindBar) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, ed *gvcode.Editor, onEdit func()) layout.Dimensions
  ```
- Additions in `internal/ui/panels/explorer.go`:
  - `explorerTab` (`explorerTabFiles`, `explorerTabOutline`, `explorerTabSearch`)
  - `(e *ExplorerPanel) OpenSearch(seed string)` (switches to Search tab and focuses search input)
- Additions in `internal/ui/panels/console.go`:
  - `consoleTab` (`consoleTabLogs`, `consoleTabRefs`) on `Shell`, auto-switching to `consoleTabRefs` when `snap.RefVersion` increments!

- [ ] **Step 1: Write failing headless UI tests in `internal/ui/panels/search_ui_test.go` and `shortcuts_test.go`**

  - `TestReplaceAllIsSingleUndoStep`:
    - Creates `Shell` with `"mov rax, foo\nadd rbx, foo\nfoo:\n"`, opens Replace bar (`Ctrl+H`), sets find `"foo"`, replace `"bar"`, triggers Replace All:
      - Asserts `s.editor.Text() == "mov rax, bar\nadd rbx, bar\nbar:\n"` and `ctrl.Snapshot().ActiveContent` matches (flushed immediately!).
    - Sends ONE `Ctrl+Z` key event to `s.editor` (focusing `s.editor` first):
      - Asserts `s.editor.Text() == "mov rax, foo\nadd rbx, foo\nfoo:\n"` — all 3 replacements reverted in ONE undo step!
  - `TestFindBarNextPrevRegexErrorAndEscape`:
    - Tests `Ctrl+F` opens bar, Next/Prev cycle active match index and move editor caret to `[m.Start, m.End]`, invalid regex `"[bad"` displays error without panicking, and `Escape` closes bar and clears `"asm-find"` decorations.
  - `TestExplorerOutlineAndWorkspaceSearchUI`:
    - Switches `ExplorerPanel` to `Outline`, verifies sections/labels render, clicks a label row → `ctrl.Snapshot().Reveal` targets that label's 1-based line.
    - Presses `Ctrl+Shift+F`, submits a workspace search query across 2 workspace files, waits for results, clicks the match in the second file → opens that file and reveals the match line/col.
  - `TestReferencesTabOpensOnShiftF12`:
    - Presses `Shift+F12` on a label referenced in two files → `Shell.activeConsoleTab == consoleTabRefs`, clicking a reference row reveals that file/line.
  - Extend `internal/ui/panels/shortcuts_test.go` to cover `F12`, `Shift+F12`, `Ctrl+F`, `Ctrl+H`, and `Ctrl+Shift+F`.

- [ ] **Step 2: Run tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestReplaceAllIsSingleUndoStep|TestFindBar|TestExplorerOutlineAndWorkspaceSearch|TestReferencesTab' ./internal/ui/panels`
  Expected: FAIL.

- [ ] **Step 3: Implement `findbar.go` and update `editor.go`, `explorer.go`, `console.go`, and `shell.go`**

  - `internal/ui/panels/findbar.go`:
    - Collapsible 1- or 2-row inline bar styled with `p.HeaderBg`, `p.Border`, `config.SectionWorkspace`:
      - Row 1: Find `components.TextField` (`Enter` → next match, `Shift+Enter` → prev match), match counter (`"2 / 5"`, `"0 / 0"`, or `p.Danger` regex error), `Prev`, `Next`, toggles `Aa` (case), `W` (whole word), `.*` (regex), `Repl` toggle, Close `✕`.
      - Row 2 (when `replaceMode`): Replace `components.TextField`, `Replace` button (replaces active match via `ed.ReplaceAll([]gvcode.TextRange{{Start: m.Start, End: m.End}}, repl)`), `All` button (builds ascending `[]gvcode.TextRange` from `f.matches`, calls `ed.ReplaceAll(ranges, repl)` — guaranteed single `GroupOp` undo step!).
      - After any replace, calls `onEdit()` which immediately flushes `s.ctrl.UpdateTabContent(s.loadedTabID, s.editor.Text())`, `s.rehighlight()`, `s.refreshSyntaxFlavor(snap.Assembler)`, `f.Refresh(s.editor.Text())`, and `gtx.Execute(op.InvalidateCmd{})`.
    - `Decorations(p config.Palette)`: source `"asm-find"`, `Priority: 2`, all matches outlined with `Border: p.Accent` + subtle `Background`, active match filled with stronger `p.SelectionBg` + `Border: p.FocusRing`.
  - `internal/ui/panels/editor.go`:
    - Render `s.findBar.Layout(...)` directly below `layoutEditorInfoBar` + hairline divider when `s.findBar.Open()`.
    - Apply `"asm-find"` decorations whenever find query/options/document change (clear when closed).
  - `internal/ui/panels/explorer.go`:
    - Add a compact 3-button segmented tab bar (`Files`, `Outline`, `Search`) directly under the Workspace header.
    - `Outline` tab: computes `lang.ExtractOutline(snap.ActiveTabID, snap.ActiveContent)` (memoized by `(ActiveTabID, content hash)` so steady frames do zero re-parsing!), renders section headers in bold `p.Directive` and indented labels/macros/equs with kind tag (`lbl`, `loc`, `mac`, `equ`) + `:line`, clicking calls `ctrl.RevealLocation(snap.ActiveTabID, sym.Line, sym.Col)`.
    - `Search` tab: search input (`SingleLine: true, Submit: true`), `Aa`/`W`/`.*` toggles, status line (`"Searching…"`, `"N matches"` / `"500+ matches (truncated)"`, or error in `p.Danger`), scrollable clickable rows showing `relPath:line` (in `p.Accent`) + trimmed snippet (in `p.Text`), clicking calls `ctrl.RevealLocation(m.DocID, m.Match.Line, m.Match.Col)`.
  - `internal/ui/panels/console.go`:
    - Add compact `Console` / `References (N)` toggle buttons in the Console header bar.
    - When `s.activeConsoleTab == consoleTabRefs`: render header summary (`"References to <sym> (N)"`) and scrollable clickable rows (`docID:line:col  snippet`, tagging definitions with `[def]` in `p.Label`!), clicking calls `ctrl.RevealLocation(ref.DocID, ref.Line, ref.Col)`.
  - `internal/ui/panels/shell.go`:
    - Wire `CmdFind` (seed with `s.editor.SelectedText()` if single-line), `CmdReplace`, `CmdWorkspaceSearch` (calls `s.explorer.OpenSearch(seed)`).
    - Auto-switch `s.activeConsoleTab = consoleTabRefs` when `snap.RefVersion != s.lastRefVersion`.
    - Update `Escape` dismissal order in `handleShortcuts`: Settings → FindBar (closes + clears `"asm-find"` + focuses editor) → Hover/Signature Help → ConsoleInput → ExplorerPrompt.

- [ ] **Step 4: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./...`
  Expected: PASS, zero skips.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/ui/panels/
  git commit -m "feat(ui): add Find/Replace bar, Explorer Outline & Workspace Search, and References tab"
  ```

---

### Task 8: Full Verification (`make ci`), GUI Exit Check, Docs & Milestone 5 Close-Out

**Files:**
- Modify: `CHANGELOG.md`, `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`, `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`, `README.md` (if feature summary needs updating)

- [ ] **Step 1: Verify ISA codegen reproducibility and run full automated CI gate**

  Run:
  ```bash
  go generate ./internal/lang && git diff --exit-code internal/lang/isa_table_gen.go
  make ci
  ```
  Expected: exit 0, zero diff on `isa_table_gen.go`, zero `--- SKIP`, `golangci-lint` clean, `go test -race -count=1` clean, `TestBuiltinThemesMeetContrast` and `TestShortcutsDocMatchesTable` pass.

- [ ] **Step 2: Run the Milestone 5 GUI exit check**

  Using a fresh `make build`:
  1. Open a multi-file **Intel/NASM** folder with `main.asm` and `%include "lib.inc"`:
     - Type `mov ` → verify completion popup shows registers without `%` and workspace labels; accept with `Tab`/`Enter`.
     - Type `add rax, ` → verify Signature Help strip highlights operand 2 in Intel order.
     - Click `eax` → verify all `rax`/`eax`/`al` occurrences highlight while comments are ignored.
     - Verify `syscall`, `cpuid`, `rdtsc`, `ud2` highlight with unusual-instruction style (`Bold + Underline`).
     - Place caret on `mov eax, 60` / `syscall` → verify `syscall 60 → exit(rdi)` pill in editor info bar and full signature on hover.
     - Hover `mov` and `vaddps` → verify original summary, operand forms, RFLAGS, CPUID tag, and external link-out URL.
     - Start debugging (`F5`), pause, hover `eax` → verify live 32-bit sub-register value displays in the hover card.
     - Press `F12` on a label defined in `lib.inc` and on `"lib.inc"` in `%include "lib.inc"` → verify jumps into `lib.inc`.
     - Press `Shift+F12` → verify References tab opens and clicking jumps across files.
     - Switch Explorer to **Outline** → verify sections and labels list and jump on click.
     - Press `Ctrl+H`, Replace All across 3+ occurrences, then press `Ctrl+Z` once → verify all replacements undo in a single step.
     - Press `Ctrl+Shift+F` → verify Workspace Search finds matches across open and unopened files and jumps on click.
  2. Repeat completion (`%rax`), hover (`addq`), signature help, static syscall hint (`movl $60, %eax` + `syscall`), and `F12` across `.include` in a **GAS AT&T** project.

- [ ] **Step 3: Update docs, record folding spike outcome, and commit**

  - `CHANGELOG.md` (`[Unreleased]` → `Added` / `Changed`): concise bullets for the generated x86-64 ISA table (x86.csv + Intel XED AVX-512/VMX/APX), unusual-instruction & clicked-register highlighting, gvcode completion, hover docs with live paused register values, signature help, static syscall hints, Explorer `Files | Outline | Search`, `F12` Go-to-Definition + include navigation, `Shift+F12` Find References, and `Ctrl+F`/`Ctrl+H` Find/Replace with single-undo `ReplaceAll`.
  - `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`: mark Milestone 5 complete with date and record that the gvcode v0.8.2 folding spike confirmed folding is not supported without forking gvcode and is deferred.
  - `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`: add Milestone 5 completion line under Section 5.
  - `README.md`: update feature summary links only if needed (no duplicated tables).

  ```bash
  git add CHANGELOG.md docs/ README.md
  git commit -m "docs: Milestone 5 complete"
  ```
