# Milestone 2: Workspace, Multi-Tab Editor, Templates & Resizable Splits — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver a complete multi-file folder workspace with `.asmide.json` project configuration, multi-tab document editing and session restore, GAS/NASM `_start` and `main` starter templates with static non-PIE debug defaults, draggable resizable split panes, an Explorer sidebar, and a persistent Intel/AT&T syntax-flavor indicator.

**Architecture:** All workspace tree scanning, path-traversal guards, `.asmide.json` loading/saving, multi-tab document state, session persistence, dialect detection, and build/template logic live in pure-Go headless packages (`internal/lang`, `internal/toolchain`, `internal/workspace`, `internal/debug`, `internal/app`) with zero `gioui.org` or `gvcode` imports. `internal/app.Controller` orchestrates async folder scans and builds off the UI thread and exposes deep-copied `StateSnapshot` values. Gio widgets (`components/split.go`, `components/tabs.go`, `panels/explorer.go`, `panels/shell.go`) render strictly from `ResolvedTheme` and per-section typography (`config.SectionWorkspace`, `config.SectionMenu`, `config.SectionEditor`, etc.).

**Tech Stack:** Go 1.27.5 (`mise exec -- ...`, `encoding/json/v2`, `jsontext`, `wg.Go`, `t.Context()`, `errors.AsType`, `slices`/`maps`/`cmp.Or`), Gio (`gioui.org v0.10.3`), `gvcode v0.8.2`, Linux x86-64 ELF64 (`as`, `nasm`, `ld`, `gcc -no-pie`, `gdb -i=mi2`), built and tested with `-tags novulkan`.

---

## File Structure Overview

- **Create:** `internal/lang/dialect.go`, `internal/lang/dialect_test.go` — Intel vs AT&T syntax-flavor detection.
- **Create:** `internal/toolchain/templates.go` — 4 x86-64 starter templates (`gas-start`, `gas-main`, `nasm-start`, `nasm-main`).
- **Modify:** `internal/toolchain/toolchain.go`, `internal/toolchain/gas_linux.go`, `internal/toolchain/nasm_linux.go`, `internal/toolchain/toolchain_test.go`, `internal/toolchain/toolchain_linux_test.go` — `BuildRequest` include paths / `SourcePath` / `WorkDir` / `LinkLibc` (`gcc -no-pie -g` vs `ld`), `RunArgs`.
- **Modify:** `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_test.go` — `LaunchSpec.Args` & `LaunchSpec.WorkDir` via MI2 `-exec-arguments` and `-environment-cd`.
- **Create:** `internal/workspace/project.go`, `internal/workspace/tree.go`, `internal/workspace/workspace_test.go` — `.asmide.json` schema/persistence, `SafeJoin` traversal guard, bounded recursive `ScanTree`.
- **Create:** `internal/workspace/manager.go`, `internal/workspace/session.go`, `internal/workspace/manager_test.go` — multi-tab `Document`/`Manager` (open/switch/dirty/create/rename/atomic save/close) and `session.json` restore/save.
- **Modify:** `internal/app/app.go`, `internal/app/app_test.go` — integrate `workspace.Manager`, async folder scan/refresh, multi-tab actions, `.asmide.json`-aware build/run/debug, session persistence.
- **Create:** `internal/ui/components/split.go`, `internal/ui/components/tabs.go`, `internal/ui/components/split_tabs_test.go` — draggable `SplitPane` and multi-tab `TabBar` primitives.
- **Create:** `internal/ui/panels/explorer.go`, `internal/ui/panels/explorer_test.go` — `SectionWorkspace`-styled Explorer sidebar with tree, inline Open Folder (+ optional native picker), New File (with template selector), and Rename.
- **Modify:** `internal/ui/panels/shell.go`, `internal/ui/panels/shell_test.go`, `cmd/asm-ide/main.go` — 3 resizable splits, Explorer + TabBar wiring, `Ctrl+S`/`Ctrl+W`/`Ctrl+N`, persistent Intel/AT&T indicator in toolbar & status bar, CLI folder/file arg & session restore.
- **Modify:** `docs/configuration.md`, `CHANGELOG.md`, `README.md` — document `.asmide.json`, `session.json`, CLI startup, and Milestone 2 changes.

---

### Task 1: Intel / AT&T Syntax Flavor Detection (`internal/lang`)

**Files:**
- Create: `internal/lang/dialect.go`
- Create: `internal/lang/dialect_test.go`

- [ ] **Step 1: Write failing tests in `internal/lang/dialect_test.go`**

Create `internal/lang/dialect_test.go` testing `DetectSyntaxFlavor(src, assembler string) SyntaxFlavor`:
- `nasm` always returns `SyntaxIntel`, even if text has `%rax` or `.att_syntax` in comments/macros.
- `gas` with `.intel_syntax noprefix` returns `SyntaxIntel`.
- `gas` with `.intel_syntax noprefix` followed later by `.att_syntax prefix` returns `SyntaxATT` (last active directive wins).
- `gas` with `.intel_syntax` inside a `#` comment or `"..."` string does NOT trigger `SyntaxIntel`; falls back to `SyntaxATT`.
- `gas` with AT&T instructions (`movq $1, %rax`) and no directive returns `SyntaxATT`.
- `gas` with empty source returns `SyntaxATT` (GAS's architectural default).
- Unknown/empty assembler with Intel syntax (`mov rax, 1`) returns `SyntaxIntel`; with `%rax` returns `SyntaxATT`.

- [ ] **Step 2: Run test to verify failure**

Run: `mise exec -- go test -v ./internal/lang`
Expected: FAIL — `SyntaxFlavor` / `DetectSyntaxFlavor` undefined.

- [ ] **Step 3: Implement `internal/lang/dialect.go`**

```go
package lang

import "strings"

// SyntaxFlavor identifies the x86-64 assembly operand syntax dialect shown in
// the toolbar and status bar.
type SyntaxFlavor string

const (
	// SyntaxIntel denotes Intel/NASM operand order (dst, src) without register prefixes.
	SyntaxIntel SyntaxFlavor = "Intel"
	// SyntaxATT denotes GNU/AT&T operand order (src, dst) with %reg and $imm prefixes.
	SyntaxATT SyntaxFlavor = "AT&T"
)

// DetectSyntaxFlavor infers whether src uses Intel or AT&T syntax for the
// active assembler ("gas" or "nasm"). NASM is always Intel; for GAS, explicit
// .intel_syntax/.att_syntax directives outside comments and strings take
// precedence, falling back to AT&T (GAS's default).
func DetectSyntaxFlavor(src, assembler string) SyntaxFlavor
```

Implementation details:
- Normalize `strings.ToLower(strings.TrimSpace(assembler))`. If `"nasm"`, return `SyntaxIntel`.
- Reuse `TokenizeX86(src)` to scan tokens without being fooled by comments or strings:
  - Track `directiveFlavor`: whenever a `TokenDirective` slice (lowercased) equals `".intel_syntax"`, set `directiveFlavor = SyntaxIntel`; when `".att_syntax"`, set `directiveFlavor = SyntaxATT`.
  - Track `sawATTMarker`: if a `TokenRegister` starts with `'%'` or a `TokenNumber` starts with `'$'`, set `sawATTMarker = true`.
- If `directiveFlavor != ""` return `directiveFlavor`.
- If `asm == "gas"` return `SyntaxATT`.
- If `sawATTMarker` return `SyntaxATT`.
- Return `SyntaxIntel`.

- [ ] **Step 4: Verify tests pass**

Run: `mise exec -- go test -race -v ./internal/lang`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/lang/dialect.go internal/lang/dialect_test.go
git commit -m "feat(lang): add Intel/AT&T syntax flavor detection"
```

---

### Task 2: Toolchain Templates, Include Paths, Static Non-PIE Defaults & Runtime Args

**Files:**
- Create: `internal/toolchain/templates.go`
- Modify: `internal/toolchain/toolchain.go`
- Modify: `internal/toolchain/gas_linux.go`
- Modify: `internal/toolchain/nasm_linux.go`
- Modify: `internal/toolchain/toolchain_test.go`
- Modify: `internal/toolchain/toolchain_linux_test.go`
- Modify: `internal/debug/debug.go`
- Modify: `internal/debug/gdb_mi.go`
- Modify: `internal/debug/gdb_mi_test.go`

- [ ] **Step 1: Write failing tests**

1. In `internal/toolchain/toolchain_test.go`:
   - `TestTemplatesCatalog`: verifies `Templates()` returns 4 unique templates (`gas-start`, `gas-main`, `nasm-start`, `nasm-main`), `TemplateByID` finds each and returns `false` for unknown IDs, `DefaultSource(KindGAS)` matches `gas-start` and `DefaultSource(KindNASM)` matches `nasm-start`, and `LinkLibc` is `false` for `*-start` and `true` for `*-main`.
   - `TestRunArgsPassesArgumentsAndWorkDir`: compiles or invokes `/bin/sh` or a tiny Go-built/system binary (e.g. `/bin/echo` or assembled test binary) verifying `RunArgs` passes CLI arguments and respects `workDir`.
2. In `internal/toolchain/toolchain_linux_test.go`:
   - `TestGASBuildStartAndMainTemplates`: builds and runs both `gas-start` (exit 15, stdout contains `Hello from x86-64 Assembly!`) and `gas-main` (`LinkLibc: true`, exit 0, stdout contains greeting) when `as`/`ld`/`gcc` are available.
   - `TestGASBuildWithIncludePathsAndSourcePath`: creates a temp project dir with `inc/consts.inc` (`.equ EXIT_VAL, 42`) and `src/main.s` (`.include "consts.inc"` exiting with `EXIT_VAL`), calls `GASBackend{}.Build` with `SourcePath`, `WorkDir`, and `IncludePaths: []string{"inc"}`, verifies binary builds and exits with code 42!
   - `TestFormatIncludeArgs`: unit test verifying GAS uses `-I <dir>` and NASM ensures trailing separator `-I <dir>/`.
3. In `internal/debug/gdb_mi_test.go`:
   - `TestMIQuoteArgs`: unit test verifying MI2 argument quoting escapes backslashes, double quotes, spaces, and special characters safely.

- [ ] **Step 2: Run tests to verify failure**

Run: `mise exec -- go test -v ./internal/toolchain ./internal/debug`
Expected: FAIL — new types/functions undefined.

- [ ] **Step 3: Implement templates, toolchain build/run enhancements, and debug LaunchSpec args**

1. Create `internal/toolchain/templates.go`:
   - `Template` struct with GoDoc:
     ```go
     type Template struct {
         ID          string
         Name        string
         Description string
         Kind        Kind
         EntrySymbol string
         LinkLibc    bool
         DefaultFile string
         Source      string
     }
     ```
   - `Templates() []Template` (returns fresh clone so callers cannot mutate package slice).
   - `TemplateByID(id string) (Template, bool)`.
   - All 4 starter templates (`gas-start`, `gas-main`, `nasm-start`, `nasm-main`). For `gas-main` and `nasm-main`, ensure proper 16-byte SysV ABI stack alignment around `call puts` (`sub rsp, 8` / `add rsp, 8` or `push rbp; mov rbp, rsp; ...; pop rbp; ret`) so libc calls never crash on `movaps`!
2. Update `internal/toolchain/toolchain.go`:
   - Extend `BuildRequest`:
     ```go
     type BuildRequest struct {
         Source       string   // Raw source text (used when SourcePath is empty or live unsaved buffer is provided)
         SourcePath   string   // Optional existing file on disk; assembled directly when Source is empty
         WorkDir      string   // Optional workspace root for resolving relative IncludePaths
         IncludePaths []string // Additional include search directories (-I)
         ExtraAsm     []string
         ExtraLink    []string
         LinkLibc     bool     // Link with gcc -no-pie -g instead of ld (for libc main templates)
     }
     ```
   - Add `RunArgs(parent context.Context, binaryPath string, args []string, workDir string, timeout time.Duration) (*RunResult, error)` setting `cmd := exec.CommandContext(ctx, binaryPath, args...)` and `cmd.Dir = workDir` (when non-empty). Make `Run` call `RunArgs(parent, binaryPath, nil, "", timeout)`.
   - Update `DefaultSource(kind)` to return `TemplateByID("nasm-start")` / `TemplateByID("gas-start")` source.
3. Update `internal/toolchain/gas_linux.go` and `internal/toolchain/nasm_linux.go`:
   - Keep static non-PIE debug defaults: `as --64 -g` and `nasm -f elf64 -g -F dwarf`.
   - Build include flags via helper `resolveIncludeDirs(req BuildRequest)` (deduplicating clean paths: `filepath.Dir(req.SourcePath)` when `SourcePath != ""`, `req.WorkDir` when non-empty, and each `req.IncludePaths` entry joined with `req.WorkDir` if relative). For NASM, ensure each `-I` dir ends with `string(os.PathSeparator)`.
   - If `req.Source == ""` and `req.SourcePath != ""`, assemble `req.SourcePath` directly into `objPath` in temp `workDir`, returning `SourcePath: req.SourcePath`. Otherwise write `req.Source` to `filepath.Join(workDir, baseName)` (preserving `filepath.Base(req.SourcePath)` when set, else `"main"+ext`).
   - Linking: if `req.LinkLibc`, invoke `gcc` with `[]string{"-no-pie", "-g"}` + `req.ExtraLink` + `"-o", binPath, objPath`; otherwise invoke `ld` with `req.ExtraLink` + `"-o", binPath, objPath`.
4. Update `internal/debug/debug.go` and `internal/debug/gdb_mi.go`:
   - Add `Args []string` and `WorkDir string` to `LaunchSpec`.
   - In `GDBEngine.Start`, if `spec.WorkDir != ""` send `-environment-cd <quoted>`, and if `len(spec.Args) > 0` send `-exec-arguments <quoted args...>` before running.

- [ ] **Step 4: Run tests and cross-platform vet**

Run:
```bash
mise exec -- go test -race -v ./internal/toolchain ./internal/debug
GOOS=windows mise exec -- go vet ./internal/toolchain ./internal/debug
```
Expected: PASS and exit 0.

- [ ] **Step 5: Commit**

```bash
git add internal/toolchain internal/debug
git commit -m "feat(toolchain,debug): add starter templates, include paths, libc non-PIE link, and runtime args"
```

---

### Task 3: Headless Workspace Package — `.asmide.json`, Path Security & Tree Scanner (`internal/workspace`)

**Files:**
- Create: `internal/workspace/project.go`
- Create: `internal/workspace/tree.go`
- Create: `internal/workspace/workspace_test.go`

- [ ] **Step 1: Write failing tests in `internal/workspace/workspace_test.go`**

Test cases:
- `TestSafeJoinPreventsTraversal`: allows `"main.s"`, `"src/util.inc"`; rejects `"../escape.s"`, `"/etc/passwd"`, `""`, `"."`, `"a\x00b"`, and a symlink inside root pointing outside root.
- `TestProjectConfigLoadSaveRoundTrip`: missing `.asmide.json` returns zero config & nil warning/err; malformed JSON returns zero config + warning & nil err; valid `.asmide.json` saves atomically with deterministic indented JSON (`encoding/json/v2`) and loads back identically; invalid `assembler` resets to `""` with warning; escaping `entry_file` or `include_paths` (`../foo`) are dropped with warnings.
- `TestIsAssemblyFile`: matches `.s`, `.S`, `.asm`, `.ASM`, `.inc`, `.INC`; rejects `.c`, `.txt`, `.json`, `.o`.
- `TestScanTreeOrderingFiltersAndBounds`: creates nested folder with `.git/config`, `src/b.s`, `src/a.inc`, `src/notes.txt`, `main.asm`, `z_dir/sub.S`; verifies `.git` is skipped, directories sort before files, entries sort case-insensitively, `IsAsm` is set accurately, and `RelPath` uses forward slashes (`filepath.ToSlash`). Also tests `Clone()` deep-copies the tree without aliasing.

- [ ] **Step 2: Run test to verify failure**

Run: `mise exec -- go test -v ./internal/workspace`
Expected: FAIL — package/symbols do not exist.

- [ ] **Step 3: Implement `internal/workspace/project.go` and `internal/workspace/tree.go`**

Package doc comment on `internal/workspace`: pure Go, zero `gioui.org`/`gvcode` imports.
- `project.go`:
  - `ProjectFileName = ".asmide.json"`.
  - `ProjectConfig` struct with `encoding/json/v2` tags (`omitempty` for strings/slices, `omitzero` for `LinkLibc bool`).
  - `Clone() ProjectConfig`, `Normalize(root string) (ProjectConfig, []string)` (validates `Assembler` in `{"", "gas", "nasm"}`, cleans and containment-checks `EntryFile` and `IncludePaths`).
  - `LoadProjectConfig(root string) (ProjectConfig, []string, error)` (caps read at 1 MiB, checks regular file).
  - `SaveProjectConfig(root string, cfg ProjectConfig) error` (atomic temp → sync → close → `os.Rename`, `jsontext.WithIndent("  ")`, `json.Deterministic(true)`).
  - `SafeJoin(root, rel string) (absPath, cleanRel string, err error)`: rejects NUL, empty, absolute paths, `..` traversal, and verifies resolved symlinks stay inside resolved `root`.
- `tree.go`:
  - `FileNode{Name, RelPath string; IsDir, IsAsm bool; Children []*FileNode}` with `Clone() *FileNode`.
  - `IsAssemblyFile(name string) bool`.
  - `ScanTree(root string) (*FileNode, error)` with `maxScanDepth = 12`, `maxScanEntries = 2000`, skipped dir set (`.git`, `.hg`, `.svn`, `node_modules`, `.cache`, `target`, `dist`, `__pycache__`), symlink-escape guard, and `slices.SortFunc` (dirs before files, case-insensitive name order).

- [ ] **Step 4: Run tests and verify pure-Go cross-platform vet**

Run:
```bash
mise exec -- go test -race -v ./internal/workspace
GOOS=windows mise exec -- go vet ./internal/workspace
```
Expected: PASS and exit 0.

- [ ] **Step 5: Commit**

```bash
git add internal/workspace/project.go internal/workspace/tree.go internal/workspace/workspace_test.go
git commit -m "feat(workspace): add .asmide.json config, SafeJoin traversal guard, and bounded tree scanner"
```

---

### Task 4: Headless Workspace Package — Multi-Tab Document Manager & Session Persistence

**Files:**
- Create: `internal/workspace/manager.go`
- Create: `internal/workspace/session.go`
- Create: `internal/workspace/manager_test.go`

- [ ] **Step 1: Write failing tests in `internal/workspace/manager_test.go`**

Test cases:
- `TestManagerOpenSwitchDirtySaveClose`:
  - Opens a folder, opens two files, switches active tab, verifies opening an already-open file focuses it instead of duplicating.
  - `UpdateContent` marks `Dirty = true`, reverting back to saved text marks `Dirty = false`.
  - `SaveDocument` writes atomically to disk, clears `Dirty`, and updates `SavedContent`.
  - `SaveDocument` on a scratch tab returns `ErrScratchDocument`.
  - `CloseTab` removes tab and selects neighboring tab cleanly.
- `TestManagerCreateAndRenameFile`:
  - `CreateFile("src/helper.s", ...)` creates parent dir atomically, opens tab, updates tree, rejects existing file (`os.ErrExist`) and traversal (`../evil.s`).
  - `RenameFile("src/helper.s", "src/math.s")` moves file on disk, updates open tab's `ID`, `Title`, `RelPath`, `AbsPath`, preserves unsaved edits & `Dirty` state, and rejects overwrite or traversal.
- `TestSessionSaveLoadRoundTrip`:
  - Missing session file returns empty `SessionState` with nil error.
  - Malformed JSON returns empty `SessionState` with warning and nil error.
  - Valid `SessionState` saves atomically and reloads identically.

- [ ] **Step 2: Run test to verify failure**

Run: `mise exec -- go test -v ./internal/workspace`
Expected: FAIL — `Manager`, `Document`, `SessionState` undefined.

- [ ] **Step 3: Implement `internal/workspace/manager.go` and `internal/workspace/session.go`**

- `manager.go`:
  - Sentinel errors: `ErrScratchDocument`, `ErrNoWorkspace`, `ErrFileTooLarge`, `ErrPathOutsideRoot`.
  - `Document` struct with `Clone() Document`.
  - `Manager` struct owning `root`, `project`, `tree`, `tabs []*Document`, `activeID string`, `nextScratch int`.
  - Methods: `NewManager()`, `Root() string`, `Project() ProjectConfig`, `SetProject(ProjectConfig)`, `Tree() *FileNode`, `Tabs() []Document`, `Active() (Document, bool)`, `OpenFolder(root string) ([]string, error)`, `RefreshTree() error`, `OpenFile(relPath string) (Document, error)`, `NewScratch(title, content string) Document`, `CreateFile(relPath, content string) (Document, error)`, `RenameFile(oldRel, newRel string) (Document, error)`, `UpdateContent(id, content string) bool`, `SaveDocument(id string) error`, `SetActive(id string) bool`, `CloseTab(id string) bool`, `SessionState() SessionState`, `RestoreTabs(relPaths []string, activeRel string)`.
  - Atomic file write helper `atomicWriteFile(path string, data []byte) error` (CreateTemp in same dir → Write → Sync → Close → Rename).
  - Max opened file size cap: `4 MiB`, regular-file check.
- `session.go`:
  - `SessionState{LastFolder string, OpenTabs []string, ActiveTab string}`.
  - `DefaultSessionPath() (string, error)` (`os.UserConfigDir()/asm-ide/session.json`).
  - `LoadSession(path string) (SessionState, []string, error)`.
  - `SaveSession(path string, state SessionState) error` (atomic write with `encoding/json/v2`).

- [ ] **Step 4: Run tests**

Run:
```bash
mise exec -- go test -race -v ./internal/workspace
GOOS=windows mise exec -- go vet ./internal/workspace
```
Expected: PASS and exit 0.

- [ ] **Step 5: Commit**

```bash
git add internal/workspace/manager.go internal/workspace/session.go internal/workspace/manager_test.go
git commit -m "feat(workspace): add multi-tab document manager, atomic file ops, and session persistence"
```

---

### Task 5: App Coordinator Integration (`internal/app`)

**Files:**
- Modify: `internal/app/app.go`
- Modify: `internal/app/app_test.go`

- [ ] **Step 1: Write failing tests in `internal/app/app_test.go`**

Add tests covering:
- `TestControllerWorkspaceFolderTabsAndSave`:
  - Sets session path in `t.TempDir()`, opens a real temp workspace containing `.asmide.json` (`entry_file`, `include_paths`, `args`, `extra_asm_flags`), `main.s`, and `inc/defs.inc`.
  - Verifies async `OpenFolder` populates `Snapshot().WorkspaceRoot`, `FileTree`, `Project`, opens `entry_file` as active tab, and increments `DocVersion`.
  - Edits active content via `UpdateActiveContent`, checks `Tabs[0].Dirty == true` without bumping `DocVersion`, saves via `SaveActiveTab()`, verifies file updated on disk and `Dirty == false`.
  - Creates a new file from template (`CreateFile("sub/util.s", "gas-start")`), renames it (`RenameFile("sub/util.s", "sub/math.s")`), switches tabs, closes tab, and verifies `session.json` persisted accurately.
- `TestControllerBuildUsesProjectConfigIncludePathsAndArgs`:
  - Uses `fakeBackend` to capture `BuildRequest` when `RunBuildAndExec` is called inside a workspace with `.asmide.json` (`include_paths: ["inc"]`, `extra_asm_flags: ["--defsym", "X=1"]`, `extra_link_flags: ["-s"]`, `link_libc: true`, `args: ["arg1", "arg2"]`).
  - Verifies `BuildRequest` receives `WorkDir`, `IncludePaths`, `ExtraAsm`, `ExtraLink`, `LinkLibc`, and when debugging `fakeDebugEngine` receives `LaunchSpec.Args` and `LaunchSpec.WorkDir`.
- `TestControllerStartupSessionRestore`:
  - Persists a `session.json`, constructs a fresh `Controller`, calls `RestoreSession()`, and verifies last folder and open tabs restore asynchronously without data races.

- [ ] **Step 2: Run tests to verify failure**

Run: `mise exec -- go test -race -v ./internal/app`
Expected: FAIL — new `StateSnapshot` fields / `Controller` methods undefined.

- [ ] **Step 3: Implement workspace, multi-tab, template, and session integration in `internal/app/app.go`**

Key additions (preserving backwards compatibility with existing `NewController` signature and existing tests):
- Add `TabSummary` struct:
  ```go
  type TabSummary struct {
      ID      string
      Title   string
      RelPath string
      Dirty   bool
      Scratch bool
      IsEntry bool
  }
  ```
- Extend `StateSnapshot`:
  ```go
  WorkspaceRoot string
  WorkspaceName string
  Project       workspace.ProjectConfig
  FileTree      *workspace.FileNode
  Tabs          []TabSummary
  ActiveTabID   string
  ActiveRelPath string
  ActiveContent string
  DocVersion    uint64
  ```
- In `Controller`:
  - Own `ws *workspace.Manager`, `sessionPath string`, `docVersion uint64`, `wsGen uint64` (guards against stale async folder scans!).
  - Initialize with one starter scratch tab matching the active assembler (`toolchain.DefaultSource(activeAsm)`), `docVersion = 1`.
  - `SetSessionPath(path string)`.
  - `OpenFolder(dir string)` (runs `workspace.ScanTree` + `LoadProjectConfig` asynchronously in `c.wg.Go` with a 5s timeout so the Gio frame loop never blocks; if `.asmide.json` sets `assembler` and that backend is available, switches to it; opens `entry_file` or first assembly file if no tabs were restored; logs any project warnings; persists session).
  - `OpenPath(path string)` (helper for CLI arg: if `path` is a file, opens parent folder and opens that file; if directory, opens folder).
  - `RestoreSession()` (reads `sessionPath` asynchronously and restores `LastFolder`, `OpenTabs`, `ActiveTab` if folder still exists).
  - `RefreshWorkspace()` (async tree rescan for current `WorkspaceRoot`).
  - `OpenFile(relPath string) error`, `SelectTab(id string)`, `CloseTab(id string)`, `NewScratchTab(templateID string)` (uses `toolchain.TemplateByID` or active assembler default), `CreateFile(relPath, templateID string) error`, `RenameFile(oldRel, newRel string) error`, `SaveActiveTab() error`, `UpdateActiveContent(content string)`.
  - `buildRequestForCurrent(src string) (toolchain.BuildRequest, []string, string)` helper:
    - Uses `src` (or active tab content if `src == ""`).
    - When a workspace is open, populates `WorkDir`, `IncludePaths`, `ExtraAsm`, `ExtraLink`, `LinkLibc` from `.asmide.json` (plus `SourcePath` of the active workspace file — or project `EntryFile` when active file is an `.inc` header and `EntryFile != ""`). If the target file is clean on disk, passes `Source: ""` and `SourcePath: absPath` so DWARF paths reference the real workspace file directly; if dirty or scratch, passes `Source: content` and `SourcePath: absPath` so unsaved edits still build with include paths resolved!
    - Passes project `Args` and `WorkDir` to `toolchain.RunArgs` and `debug.LaunchSpec`.
  - Keep existing `RunBuildAndExec(src)` and `StartDebug(src)` signatures intact so all Milestone 1 tests continue passing!

- [ ] **Step 4: Run tests with race detector**

Run: `mise exec -- go test -race -v ./internal/app`
Expected: PASS with zero data races.

- [ ] **Step 5: Commit**

```bash
git add internal/app/app.go internal/app/app_test.go
git commit -m "feat(app): integrate workspace manager, multi-tab state, project builds, and session restore"
```

---

### Task 6: Resizable SplitPane & Multi-Tab Bar Components (`internal/ui/components`)

**Files:**
- Create: `internal/ui/components/split.go`
- Create: `internal/ui/components/tabs.go`
- Create: `internal/ui/components/split_tabs_test.go`

- [ ] **Step 1: Write failing tests in `internal/ui/components/split_tabs_test.go`**

Test cases:
- `TestSplitPaneHorizontalDragAndClamp`:
  - Renders a `SplitPane{Axis: layout.Horizontal, Ratio: 0.5}` in a `1000x600` context.
  - Sends pointer press at divider `(500, 300)`, drag to `(700, 300)`, release via `input.Router`.
  - Verifies `Ratio` increases cleanly (~0.70) and dragging past bounds `(990, 300)` clamps to `MaxRatio` (`0.88`), dragging to `(10, 300)` clamps to `MinRatio` (`0.12`).
- `TestSplitPaneVerticalDrag`:
  - Same verification along Y axis with `Axis: layout.Vertical`.
- `TestTabBarSelectCloseAndNew`:
  - Renders `TabBar` with 2 tabs (one active, one dirty) and `+` button.
  - Programmatically clicks tab 2 → returns `TabAction{Kind: TabSelect, ID: "b.s"}`.
  - Clicks tab 1's close button → returns `TabAction{Kind: TabClose, ID: "a.s"}`.
  - Clicks `+` button → returns `TabAction{Kind: TabNew}`.

- [ ] **Step 2: Run tests to verify failure**

Run: `mise exec -- go test -tags novulkan -v ./internal/ui/components`
Expected: FAIL — `SplitPane` / `TabBar` undefined.

- [ ] **Step 3: Implement `internal/ui/components/split.go` and `internal/ui/components/tabs.go`**

1. `split.go`:
   - `SplitPane` struct: `Axis layout.Axis`, `Ratio float32`, `MinRatio float32`, `MaxRatio float32`, `BarWidth unit.Dp`, `drag gesture.Drag`, `dragging bool`, `hovered bool`, `startRatio float32`, `startPos float32`.
   - `Layout(gtx layout.Context, th *uitheme.ResolvedTheme, first, second layout.Widget) layout.Dimensions`:
     - Applies safe defaults (`Ratio` fallback `0.5`, `MinRatio` `0.12`, `MaxRatio` `0.88`, `BarWidth` `unit.Dp(5)`).
     - Handles `gesture.Drag` events (on `pointer.Press` records `startPos` and `startRatio`; on `pointer.Drag` computes `Ratio = clamp(startRatio + delta/availSize, MinRatio, MaxRatio)`).
     - Also tracks pointer enter/leave for hover feedback (`pointer.CursorColResize` / `pointer.CursorRowResize`).
     - Draws the handle strip (`Palette.PanelBg`) with a centered 1dp `Palette.Border` hairline (thickening to 2dp `Palette.Accent` when hovered or dragging).
     - Lays out `first`, handle, `second` with exact pixel constraints summing to `gtx.Constraints.Max` (never negative!).
2. `tabs.go`:
   - `TabActionKind` (`TabNone`, `TabSelect`, `TabClose`, `TabNew`), `TabAction{Kind, ID}`.
   - `TabItem{ID, Title string; Dirty, Active, IsEntry bool}`.
   - `TabBar` stateful widget caching per-ID `tabButtons` (`selectBtn`, `closeBtn`), `newBtn widget.Clickable`, `list widget.List{Axis: layout.Horizontal}` (pruning stale IDs each frame so closed tabs don't leak memory).
   - `Layout(gtx layout.Context, th *uitheme.ResolvedTheme, items []TabItem) (layout.Dimensions, TabAction)`:
     - Styled strictly with `ResolvedTheme` and `config.SectionWorkspace`.
     - Active tab: `Palette.EditorBg` background + 2dp top `Palette.Accent` strip + `Palette.Text` bold title.
     - Inactive tab: `Palette.HeaderBg` background + `Palette.TextMuted` title.
     - Dirty indicator: `●` prefix in `Palette.Warning` when `item.Dirty`.
     - Close button (`×`) per tab + trailing `+` button to create a new tab.

- [ ] **Step 4: Run tests**

Run: `mise exec -- go test -tags novulkan -race -v ./internal/ui/components`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/ui/components/split.go internal/ui/components/tabs.go internal/ui/components/split_tabs_test.go
git commit -m "feat(ui/components): add draggable SplitPane and multi-tab TabBar widgets"
```

---

### Task 7: Explorer Sidebar Panel (`internal/ui/panels/explorer.go`)

**Files:**
- Create: `internal/ui/panels/explorer.go`
- Create: `internal/ui/panels/explorer_test.go`

- [ ] **Step 1: Write failing tests in `internal/ui/panels/explorer_test.go`**

Test cases:
- `TestExplorerLayoutEmptyAndPopulated`:
  - Renders `ExplorerPanel` with no folder open (shows empty state + Open Folder prompt) and with a populated tree (dirs + `.s`, `.asm`, `.inc`, `.txt` files + entry badge) across dark and light themes without panicking.
- `TestExplorerDirectoryCollapseAndFileOpen`:
  - Renders tree with `src/main.s`; clicking `src` collapses its children, clicking again expands; clicking `main.s` invokes `ctrl.OpenFile("src/main.s")` and focuses the tab.
- `TestExplorerInlineOpenFolderNewFileAndRename`:
  - Triggers inline Open Folder bar, enters temp workspace path, submits → opens workspace.
  - Triggers inline New File bar, cycles template to `gas-main`, enters `demo.s`, submits → creates file on disk and opens tab.
  - Triggers inline Rename bar on active file, enters `renamed.s`, submits → renames file on disk and updates active tab.

- [ ] **Step 2: Run tests to verify failure**

Run: `mise exec -- go test -tags novulkan -v ./internal/ui/panels`
Expected: FAIL — `ExplorerPanel` undefined.

- [ ] **Step 3: Implement `internal/ui/panels/explorer.go`**

Design details:
- Styled strictly with `config.SectionWorkspace` and `ResolvedTheme` (zero hardcoded colors or sizes).
- Header bar: workspace folder name (uppercased or clean basename; `"WORKSPACE"` when none) + compact icon/text buttons: `Open`, `+File`, `Ren`, `↻`.
- Optional native Linux folder picker helper `pickFolderNative(ctx context.Context) (string, error)` using `zenity --file-selection --directory` or `kdialog --getexistingdirectory` (invoked asynchronously off the UI thread when clicking a `Browse...` button inside the Open Folder bar, with direct keyboard path input always available and primary).
- Inline action bar (at most one active mode: `modeNone`, `modeOpenFolder`, `modeNewFile`, `modeRename`):
  - `modeOpenFolder`: single-line `components.TextField` for folder path + `Go` + `Browse` + `×`.
  - `modeNewFile`: single-line `components.TextField` for relative file path + template selector button cycling `Empty`, `GAS _start`, `GAS main`, `NASM _start`, `NASM main` + `Create` + `×`.
  - `modeRename`: single-line `components.TextField` prefilled with active file's `RelPath` + `Rename` + `×`.
  - Inline error message rendered in `Palette.Danger` when validation/IO fails.
- Flattened visible tree rows computed from `snap.FileTree` and `collapsed map[string]bool`, rendered in a scrollable `material.List`:
  - Indented by `depth * 12dp`.
  - Directories show `▾ ` / `▸ ` + name in `Palette.Text`.
  - Assembly files (`.s`, `.S`, `.asm`, `.inc`) show `Palette.Accent` / `Palette.Text` with a subtle `ASM` / `INC` or `ENTRY` pill (when matching `snap.Project.EntryFile`); non-assembly files render in `Palette.TextMuted`.
  - Currently active workspace file row highlighted with `Palette.SelectionBg`.

- [ ] **Step 4: Run tests**

Run: `mise exec -- go test -tags novulkan -race -v ./internal/ui/panels`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/ui/panels/explorer.go internal/ui/panels/explorer_test.go
git commit -m "feat(ui/panels): add SectionWorkspace Explorer sidebar with tree, folder open, templates, and rename"
```

---

### Task 8: Shell Integration, Persistent Syntax Indicator & CLI Startup

**Files:**
- Modify: `internal/ui/panels/shell.go`
- Modify: `internal/ui/panels/shell_test.go`
- Modify: `cmd/asm-ide/main.go`

- [ ] **Step 1: Write failing tests in `internal/ui/panels/shell_test.go`**

Add tests covering:
- `TestShellMultiTabSyncSaveAndClose`:
  - Opens a temp folder with two `.s` files (`a.s`, `b.s`), renders `Shell`, verifies editor displays `a.s`.
  - Edits text in editor, verifies `ctrl.Snapshot().Tabs` marks `a.s` dirty.
  - Sends `Ctrl+S` → saves file to disk and clears dirty flag.
  - Switches to `b.s` → editor updates to `b.s` content; switching back restores `a.s`.
  - Sends `Ctrl+W` → closes active tab cleanly.
- `TestShellSyntaxFlavorIndicator`:
  - Verifies `shell.currentSyntaxFlavor(snap)` returns `lang.SyntaxIntel` for GAS with `.intel_syntax noprefix`, `lang.SyntaxATT` for GAS with `movq $1, %rax`, and `lang.SyntaxIntel` for NASM — and renders cleanly in toolbar and status bar.
- `TestShellResizableSplitsLayout`:
  - Verifies `Shell` renders with Explorer + Editor + Inspector + Console split panes across all 5 built-in themes and respects split ratio adjustments without zero/negative constraints.

- [ ] **Step 2: Run tests to verify failure**

Run: `mise exec -- go test -tags novulkan -v ./internal/ui/panels`
Expected: FAIL.

- [ ] **Step 3: Update `internal/ui/panels/shell.go` and `cmd/asm-ide/main.go`**

1. `internal/ui/panels/shell.go`:
   - Embed `explorer *ExplorerPanel`, `tabBar *components.TabBar`, `verticalSplit *components.SplitPane` (default `0.74`), `explorerSplit *components.SplitPane` (default `0.20`), `editorSplit *components.SplitPane` (default `0.65`).
   - Track `loadedDocVersion uint64` and `loadedTabID string`. On `syncDocument(snap)`: if `snap.DocVersion != s.loadedDocVersion || snap.ActiveTabID != s.loadedTabID`, call `s.editor.SetText(snap.ActiveContent)`, update tracking fields, and `s.rehighlight()`.
   - On `gvcode.ChangeEvent`: call `s.ctrl.UpdateActiveContent(s.editor.Text())` and `s.rehighlight()`.
   - Keyboard shortcuts (in `handleShortcuts`, gated so `Ctrl+S`/`Ctrl+W`/`Ctrl+N` don't fire while Settings modal is open):
     - `Ctrl+,` toggle Settings; `Escape` close Settings
     - `Ctrl+S` save active tab (`s.ctrl.SaveActiveTab()`)
     - `Ctrl+W` close active tab (`s.ctrl.CloseTab(snap.ActiveTabID)`)
     - `Ctrl+N` new scratch tab (`s.ctrl.NewScratchTab("")`)
   - **Persistent Intel / AT&T syntax-flavor indicator:**
     - Compute `flavor := lang.DetectSyntaxFlavor(s.editor.Text(), string(snap.Assembler))` (cached on text/assembler change so zero per-frame allocations!).
     - Render prominent pill in toolbar right beside `ASM: GAS`/`NASM`: `Syntax: Intel` (in `p.Accent`) or `Syntax: AT&T` (in `p.Warning`) so dialect switches stand out visually.
     - Render `<ASM> (<Syntax>)` in the status bar (e.g. `GAS (Intel)` or `GAS (AT&T)` or `NASM (Intel)`).
   - **TabBar in Editor Pane:**
     - Render `s.tabBar.Layout(gtx, s.th, tabItems)` above the editor area, handling `TabSelect`, `TabClose`, and `TabNew`.
     - Sub-bar / info strip shows active relative path (or `"Scratch buffer"`), breakpoint count, and quick `Save` button when active workspace tab is dirty.
   - **CycleAssembler behavior:** only replace scratch buffer text when active tab is an unmodified scratch buffer (never clobber user's workspace files when cycling assemblers!).
2. `cmd/asm-ide/main.go`:
   - Wire `sessionPath, _ := workspace.DefaultSessionPath()` into `ctrl.SetSessionPath(sessionPath)`.
   - If `len(os.Args) > 1`, call `ctrl.OpenPath(os.Args[1])`; otherwise call `ctrl.RestoreSession()`.

- [ ] **Step 4: Run full UI & package test suite**

Run:
```bash
mise exec -- make vet
mise exec -- go test -count=1 -race -tags novulkan ./...
```
Expected: All packages PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/ui/panels/shell.go internal/ui/panels/shell_test.go cmd/asm-ide/main.go
git commit -m "feat(ui,cmd): wire resizable splits, Explorer, multi-tab bar, syntax indicator, and CLI/session startup"
```

---

### Task 9: Documentation & Final Milestone 2 Verification

**Files:**
- Modify: `docs/configuration.md`
- Modify: `CHANGELOG.md`
- Modify: `README.md`

- [ ] **Step 1: Update `docs/configuration.md`**

Add canonical sections (following `golang-documentation`: concise, single source of truth, exact schema matching Go structs):
- **Project Configuration (`.asmide.json`)**: file location (workspace root), example JSON, full table of all 7 fields (`assembler`, `entry_file`, `include_paths`, `args`, `extra_asm_flags`, `extra_link_flags`, `link_libc`), path-containment safety rules, and static non-PIE build defaults (`as --64 -g`, `nasm -f elf64 -g -F dwarf`, `ld` vs `gcc -no-pie -g`).
- **Session Persistence & CLI Startup**: `$XDG_CONFIG_HOME/asm-ide/session.json` (last folder, open tabs, active tab) and `asm-ide [folder|file]` CLI argument.

- [ ] **Step 2: Update `CHANGELOG.md` and `README.md`**

- Add Milestone 2 user-visible features under `## [Unreleased] -> ### Added` in `CHANGELOG.md`.
- Keep `README.md` concise: update Quick Start to mention `asm-ide [folder|file]` and note Milestone 2 features without duplicating `.asmide.json` reference tables (link to `docs/configuration.md`).

- [ ] **Step 3: Full Milestone 2 Verification**

Run all verification checks:
```bash
mise exec -- make vet
mise exec -- go test -count=1 -race -tags novulkan ./...
GOOS=windows mise exec -- go vet ./internal/config/... ./internal/workspace/... ./internal/lang/... ./internal/toolchain/... ./internal/debug/... ./internal/app/...
mise exec -- make build
```
Also verify zero UI imports in headless packages:
```bash
mise exec -- go list -f '{{.ImportPath}} -> {{.Imports}}' ./internal/config ./internal/workspace ./internal/lang ./internal/toolchain ./internal/debug ./internal/app | grep -E 'gioui|gvcode' && echo "VIOLATION" || echo "CLEAN: zero UI imports"
```
Expected: All pass, zero UI imports, `./asm-ide` binary built cleanly.

- [ ] **Step 4: Commit docs**

```bash
git add docs/configuration.md CHANGELOG.md README.md
git commit -m "docs: document .asmide.json project config, session restore, and Milestone 2 changes"
```
