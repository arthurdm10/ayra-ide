# Workspace Context Menu and Drag and Drop Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** a right-click menu in the Explorer's Files tab that creates, renames, moves, duplicates and trashes workspace files and folders, and drag and drop to move them.

**Architecture:** `workspace.Manager` gains entry operations that never replace anything. `app.Controller` wraps them, retargets per-document state and runs the trash. The Explorer adds a `components.ContextMenu` and new inline prompt modes, and runs the operations on its existing background worker.

**Tech Stack:** Go 1.27.5, Gio v0.10.3, testify, `gio trash`.

**Spec:** `docs/superpowers/specs/2026-12-27-workspace-context-menu-design.md`

## Global Constraints

- No Gio imports in `internal/workspace` or `internal/app`; no new dependencies.
- Disk work and subprocesses never run on the frame loop. Subprocesses use `exec.CommandContext` with direct arguments and a timeout.
- Colors and fonts come from `ResolvedTheme` and `config.SectionWorkspace`.
- Tests use testify and never touch the real trash.
- No comment starts with `ponytail:`. Consult `use-modern-go` before editing Go.
- Test command: `go test -tags novulkan -count=1 -run <Name> ./internal/<pkg>/`.

## Review Focus

1. Renaming or moving folder `src` must not touch tabs of a sibling `src2` (Task 1).
2. Deleting or renaming a symlink acts on the link, never on its target (Task 1).
3. The folder is switched while a prompt is open or the trash is running: nothing in the new folder changes (Tasks 2, 4).
4. The tree refreshes during a drag: the drop moves the path that was pressed, or shows an error if it is gone (Task 5).
5. A right-click on the last row, or on a row that a refresh then removes: the menu stays inside the panel's height, and acting on the missing row shows an error (Tasks 3, 4).

---

### Task 1: Workspace entry operations

**Files:** create `internal/workspace/entries.go`, `internal/workspace/entries_test.go`.

**Interfaces (produces):**
```go
var ErrExists = errors.New("already exists")
type Moved struct{ OldID string; Doc Document }
func (m *Manager) CreateEntry(dirRel, name string, isDir bool) (rel string, err error) // file: also opens its tab
func (m *Manager) RenameEntry(rel, newName string) (newRel string, moved []Moved, err error)
func (m *Manager) MoveEntry(rel, dirRel string) (newRel string, moved []Moved, err error) // dirRel "" is the root
func CanMove(rel, dirRel string) bool // false for the same folder, itself or a descendant
func (m *Manager) DuplicateFile(rel string) (newRel string, err error)
func (m *Manager) DeleteEntry(rel string) error              // permanent
func (m *Manager) TabsUnder(rel string) []Document            // rel itself, or below rel+"/"
func Trash(ctx context.Context, absPath string) error        // gio trash -- absPath; error carries gio's stderr
func RetargetProjectPaths(root, oldRel, newRel string) (changed []string, err error) // JSON keys updated in .ayra.json; in project.go
```

- [ ] **Step 1: Write failing tests**
  - `TestCreateEntry`: `("src","a.s",false)` gives `src/a.s`, an empty file and an active tab; `("","lib",true)` makes a directory.
  - `TestEntryNameRefused`: for `""`, `" "`, `"."`, `".."`, `"a/b"`, `"a\x00"` and `"target"` (folder), both `CreateEntry` and `RenameEntry` fail and the directory listing is unchanged.
  - `TestEntriesNeverReplace`: create or rename onto an existing file or folder gives `ErrorIs(err, ErrExists)` and the old bytes survive.
  - `TestRenameFolderMovesTabs`: with tabs `src/main.s` (dirty, active) and `src2/x.s`, `RenameEntry("src","lib")` gives a dirty, active `lib/main.s` with its edits, leaves `src2/x.s` alone, and returns one `Moved`.
  - `TestMoveEntry`: `src/main.s` into `lib` and into `""` carry the dirty tab along; a folder carries its tabs; a taken name gives `ErrExists`; a missing destination, or one that is a file, fails.
  - `TestCanMove`: false for `("src/a.s","src")`, `("src","src")`, `("src","src/sub")`, `("a.s","")`; true for `("src","src2")`, `("src/a.s","")`. `MoveEntry` fails wherever it is false.
  - `TestDuplicateFile`: two calls on `main.s` give `main-copy.s` then `main-copy-2.s`, with the same bytes and mode.
  - `TestDeleteEntrySymlink`: deleting a link to a folder leaves the folder's files; `DeleteEntry("")` and `DeleteEntry("../x")` fail.
  - `TestRetargetProjectPaths`: moving `src` to `lib/src` in a hand-formatted file with an unknown key, `"entry_file": "src/main.s"`, `"tests_dir": "src/tests"` and `"include_paths": ["inc", "./src", "src2"]` changes only the first two values and `./src`; every other byte is the same. No match, or no `.ayra.json`, writes nothing. Invalid JSON returns an error and leaves the file as it was.
  - `TestTrashReportsStderr`: with a fake `gio` first on `PATH` that prints `nope` to stderr and exits 1, the error contains `nope`.
- [ ] **Step 2: Run them; expect build failure for the missing names.**
- [ ] **Step 3: Implement.** Validate the name once in a helper, then use `SafeJoin`. Files are created and copied with `O_CREATE|O_EXCL`, folders with `os.Mkdir`. Rename and move share one helper, which checks `os.Lstat` on the target first. A clean tab left at the target path is closed; a dirty one gives `ErrUnsavedTarget`. Rescan with `ScanTree` as `RenameFile` does. `RetargetProjectPaths` finds the string values with `jsontext.Decoder`, splices replacements into the original bytes and writes with `atomicWriteFile`; `SaveProjectConfig` is unsuitable because it drops unknown keys and invalid values.
- [ ] **Step 4: Run them; expect PASS.**
- [ ] **Step 5: Commit** `feat(workspace): create, rename, move, duplicate and delete entries without replacing`.

### Task 2: Controller operations

**Files:** create `internal/app/entry_actions.go`, `internal/app/entry_actions_test.go`; modify `internal/app/app.go` (add `trash func(context.Context, string) error`, set to `workspace.Trash`).

**Interfaces (produces);** `root` is the workspace the prompt was opened in, and a mismatch returns `ErrFolderChanged`:
```go
var ErrFolderChanged = errors.New("another folder was opened meanwhile; nothing was changed")
type TrashError struct{ Err error } // Error, Unwrap; nothing was deleted
func (c *Controller) CreateEntry(root, dirRel, name string, isDir bool) error
func (c *Controller) RenameEntry(root, rel, newName string) error
func (c *Controller) MoveEntry(root, rel, dirRel string) error
func (c *Controller) DuplicateFile(root, rel string) error
func (c *Controller) DeleteEntry(root, rel string, permanent bool) error
func (c *Controller) UnsavedUnder(rel string) int
```
`errFolderChanged` in `explorer.go` is replaced by `app.ErrFolderChanged`.

- [ ] **Step 1: Write failing tests**
  - `TestRenameEntryKeepsBreakpoints`: a breakpoint on line 2 of `src/main.s` is on `lib/main.s` after renaming `src` to `lib`.
  - `TestMoveEntryKeepsBreakpoints`: the same for `MoveEntry("src/main.s", "")`; with `entry_file` set to `src/main.s`, `.ayra.json` and `Snapshot().Project.EntryFile` become `main.s` and the log names `entry_file`.
  - `TestMoveEntryLeavesEditedProjectFile`: with `.ayra.json` open and dirty, the move succeeds, the file on disk and the tab's edits are unchanged, and the log names `entry_file`.
  - `TestDeleteEntryTrashes`: the fake trash gets the absolute path; afterwards the tab and its breakpoints are gone and a scratch tab exists if it was the last.
  - `TestDeleteEntryTrashFails`: the error matches `TrashError`; file, tab and breakpoints remain. A second call with `permanent=true` removes the file.
  - `TestEntryActionsRefuseAnotherFolder`: each method called with a stale `root` returns `ErrFolderChanged` and changes nothing.
- [ ] **Step 2: Run them; expect build failure.**
- [ ] **Step 3: Implement.** Use `retargetDocLocked` for each `Moved`, bump `treeGen` and `docVersion`, persist the session, log, call `RetargetProjectPaths` unless `.ayra.json` has a dirty tab, then call `CheckDisk` so a clean `.ayra.json` tab reloads, and `RefreshWorkspace` so the disk caches and project settings follow. Run `c.trash` with a 30 s timeout and without holding `c.mu`; check `root` again before closing tabs.
- [ ] **Step 4: Run them, also with `-race`; expect PASS.**
- [ ] **Step 5: Commit** `feat(app): coordinate workspace entry operations and the trash`.

### Task 3: ContextMenu component and icon

**Files:** create `internal/ui/components/contextmenu.go`, `internal/ui/components/contextmenu_test.go`; modify `icons.go` (`IconNewFile` → `icons.ActionNoteAdd`).

**Interfaces (produces):**
```go
type MenuItem struct{ ID, Label string; Danger bool }
func (m *ContextMenu) Show(at image.Point, items []MenuItem) // takes focus on the next Layout
func (m *ContextMenu) IsOpen() bool
func (m *ContextMenu) Close()
func (m *ContextMenu) Focused(gtx layout.Context) bool
func (m *ContextMenu) Update(gtx layout.Context) (id string, ok bool)
func (m *ContextMenu) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection) // Constraints.Max is the area it opens in
```

- [ ] **Step 1: Write failing tests**
  - `TestContextMenuKeys`: Down then Enter returns the second item's ID and closes; Up on the first item stays there; Tab closes and returns nothing.
  - `TestContextMenuPointer`: a click on a row returns its ID; a press outside closes and returns nothing.
  - `TestContextMenuStaysInArea`: opened at the bottom edge of a 300 px high area, the menu's bottom is at most 300.
- [ ] **Step 2: Run them; expect build failure.**
- [ ] **Step 3: Implement,** following `Dropdown.layoutList` for the barrier, deferred drawing, highlight ring and row drawing. `Danger` labels use `Palette.Danger`.
- [ ] **Step 4: Run them; expect PASS.**
- [ ] **Step 5: Commit** `feat(ui): add a context menu component`.

### Task 4: Explorer menu, prompts and toolbar

**Files:** create `internal/ui/panels/explorer_menu.go`, `internal/ui/panels/explorer_menu_test.go`; modify `explorer.go`, `explorer_test.go`, `shell.go`, `focus.go`, `internal/app/commands.go`, `internal/app/keymaps.go`.

**Interfaces:** consumes Tasks 2 and 3. Produces `app.CmdExplorerMenu CommandID = "workspace.contextMenu"` and `func (e *ExplorerPanel) OpenMenu(gtx layout.Context, snap app.StateSnapshot)`.

- [ ] **Step 1: Write failing tests**
  - `TestExplorerRightClickMenus`: a secondary press on a file, a folder and the empty area gives exactly the spec's three item lists, and does not open the file or toggle the folder. An empty workspace also gets the empty-area menu.
  - `TestExplorerMenuCreate`: New File… on collapsed `src`, type `a.s`, Enter: the file exists, its tab is active, `src` is expanded, the prompt is closed and no file dialog was asked for. The same for New Folder….
  - `TestExplorerMenuRename`: the prompt is prefilled with the current name; a taken name keeps it open with `already exists` inline; a free one renames.
  - `TestExplorerMenuMove`: the prompt is prefilled with `src` for `src/main.s` and with `.` for a root file; `.` moves to the root; a missing folder keeps the prompt open with an error.
  - `TestExplorerMenuDelete`: the confirmation names the file and says `1 file has unsaved edits`; Cancel keeps the file; a failing trash switches to **Delete Permanently** with the reason shown.
  - `TestExplorerPromptClosesOnFolderSwitch`: opening another folder closes the prompt and the menu.
  - `TestExplorerMenuShortcut`: `Shift+F10` opens the menu for the active file, Escape closes it, and with the JetBrains preset `Ctrl+Shift+F10` does and `Shift+F10` still runs.
  - In `TestExplorerOpenFolderNewFileAndRename`, replace `btnRename` clicks with `RequestRename`.
- [ ] **Step 2: Run them; expect failure.**
- [ ] **Step 3: Implement.**
  - Split the worker out of `pick` as `background(ctrl *app.Controller, work func(ctx context.Context) (func(), error))`; `pick` and the menu actions both use it, so only one runs at a time.
  - One pass-through pointer tag covers the tree body. Rows differ in height, so embed `widget.Clickable` in a row struct that records its laid-out height, and find the pressed row with `func (e *ExplorerPanel) rowAt(y int) (explorerRow, bool)`, walking from `list.Position`. No row means the empty area.
  - Add modes `explorerModeCreateFile`, `explorerModeCreateFolder`, `explorerModeRenameEntry`, `explorerModeMoveEntry` and `explorerModeDelete`. Delete focuses **Cancel**, not the destructive button.
  - Share `copyText` between the shell and the Explorer.
  - In the shell, Escape closes an open menu before the prompt; `focusedPanel` counts the menu as the Explorer.
  - Remove `btnRename`; draw `btnNewFile` with `CompactIconButton`, `IconNewFile`, name `"New File"`. Change the empty-folder hint to `Folder is empty. Right-click to create a file.`
- [ ] **Step 4: Run the package and `./internal/app/`; expect PASS.**
- [ ] **Step 5: Commit** `feat(explorer): manage files from a right-click menu`.

### Task 5: Drag and drop

**Files:** create `internal/ui/panels/explorer_drag.go`, `internal/ui/panels/explorer_drag_test.go`; modify `explorer.go`, `shell.go`.

**Interfaces:** consumes `rowAt`, `background`, `workspace.CanMove` and `Controller.MoveEntry`. Produces `func (e *ExplorerPanel) CancelDrag() bool`, which reports whether a drag was under way.

- [ ] **Step 1: Write failing tests**, driving real pointer events through `input.Router`:
  - `TestExplorerDragMoves`: table over drop targets: a folder row, a file row in another folder, and the empty area (root). The file is at the new path, its tab follows, and the source row was neither opened nor toggled.
  - `TestExplorerDragRefused`: the same folder, a folder onto itself, a folder onto its child, a release outside the tree, and Escape before release: nothing on disk changes and there is no outline.
  - `TestExplorerDragSmallMoveIsClick`: a 2 px move and release opens the file.
  - `TestExplorerDragNameTaken`: the error `already exists` shows inline and both files survive.
  - `TestExplorerDragScrolls`: holding the pointer at the bottom edge of a tree taller than the panel advances `list.Position`, and a drop then lands on the row now under it.
  - `TestExplorerDragSourceGone`: the source is removed and the tree refreshed mid-drag; the drop shows an error.
- [ ] **Step 2: Run them; expect failure.**
- [ ] **Step 3: Implement.** Extend the tree's pointer tag with `Drag`, `Release` and `Cancel`, for a primary mouse press only, so touch still scrolls. Past a 3 dp slop, issue `pointer.GrabCmd`, which cancels the row's click. Keep the pressed `RelPath` and root, not the row. Outline with `Palette.FocusRing`; draw the name with `op.Defer`. Edge scrolling requests redraws only while the pointer is in the edge zone. In the shell, Escape cancels a drag before anything else in the Explorer.
- [ ] **Step 4: Run them, also with `-race`; expect PASS.**
- [ ] **Step 5: Commit** `feat(explorer): move files and folders by dragging them`.

### Task 6: Documentation and full verification

- [ ] **Step 1:** Update `docs/shortcuts.md` (the new command, both presets), `docs/configuration.md` ("Choosing Files and Folders", and **+File** in the templates bullet), the README's Explorer line, and `CHANGELOG.md` under `[Unreleased]`.
- [ ] **Step 2:** Run `make vet`, `make lint`, and `RACE=1 make test-fast`; expect no failures.
- [ ] **Step 3:** Build and drive the real app on a throwaway folder in the home directory: right-click each target, create, rename, move, duplicate, delete, drag a file and a folder, and confirm the deleted file is listed by `gio trash --list`. Check the icon and menu in one dark and one light theme.
- [ ] **Step 4: Commit** `docs: describe the Explorer's right-click menu and dragging`.
