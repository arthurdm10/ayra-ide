# Workspace context menu and drag and drop: design

**Intent:** manage workspace files from the Explorer's Files tab without leaving the IDE. Right-click opens a menu; names are typed in the panel, never in a system dialog. Dragging a row moves it.

## Behavior

| Target | Items |
|---|---|
| File | Open, Rename…, Move…, Duplicate, Delete, Copy Path, Copy Relative Path |
| Folder | New File…, New Folder…, Rename…, Move…, Delete, Copy Path, Copy Relative Path |
| Empty area | New File…, New Folder…, Refresh |

- New File and New Folder create inside the clicked folder, or the workspace root from the empty area. A new file starts empty and opens in a tab. The folder it lands in is expanded.
- A typed name is one path element. It is refused, with the error shown inline and the prompt kept open, when it is blank, is `.` or `..`, contains `/` or NUL, already exists, or is a folder name the Explorer hides (`target`, `dist`, …).
- Nothing in the menu ever replaces an existing file. (The system-dialog paths still may, because that dialog asks.)
- Renaming or moving a file or folder carries its open tabs, their unsaved edits, breakpoints and diagnostics along.
- Duplicate copies the file on disk to `name-copy.ext`, then `name-copy-2.ext`, and so on. It does not open the copy.
- Delete always confirms, naming the target and how many open files in it have unsaved edits. It moves the target to the trash and closes its tabs. If the trash fails, nothing is deleted: a second confirmation shows why and offers **Delete Permanently**.
- Drag and drop: dragging a row with the mouse moves that file or folder. Dropping on a folder moves into it, on a file into that file's folder, and on the empty area into the workspace root. The destination folder's row is outlined (the whole tree for the root) and the dragged name follows the pointer. The tree scrolls while the pointer is near its top or bottom edge.
- A drop does nothing on the folder the item is already in, on the item itself, in one of its own subfolders, or outside the tree; none of these is outlined. Escape cancels a drag. A small movement is still a click. There is no confirmation, because a move never replaces anything and can be dragged back. The Console logs it.
- Move… is the keyboard way to do the same: it asks for an existing folder relative to the workspace, prefilled with the current one; `.` is the root.
- A rename or move also updates `.ayra.json`: `entry_file`, `tests_dir` and each of `include_paths` that names the moved item or something inside it. Only those values change; formatting, key order and unknown keys stay. The Console logs the update.
- `.ayra.json` is left alone, and the Console says which setting to fix by hand, when it is open with unsaved edits, is not valid JSON or cannot be written. The rename or move itself still succeeds. Deleting something never edits `.ayra.json`.
- Keyboard: a rebindable command, **Explorer Menu** (`workspace.contextMenu`), opens the menu for the focused row, else the active file, else the root. Default `Shift+F10`; `Ctrl+Shift+F10` in the JetBrains preset, where `Shift+F10` is Run. Up, Down, Home, End, Enter and Space work in the menu; Escape, Tab and an outside press close it.
- Toolbar: the **Rename** button goes. **+File** becomes the Material `ActionNoteAdd` icon named "New File" and keeps its template prompt and system dialog. The palette's **Rename File…** is unchanged.

**Non-goals:** cut/copy/paste, multi-select, dragging to or from other applications, expanding a folder by hovering over it during a drag, rewriting `.include`/`%include` paths after a move, undo, restoring from the trash.

## Constraints

Disk work and `gio` run off the frame loop. The core packages stay free of Gio. Colors and fonts come from `ResolvedTheme`. No new dependencies.

## Approaches

1. **Chosen: a small `ContextMenu` component, with names typed in the Explorer's existing inline prompt.** The prompt already handles focus, Escape and errors.
2. Extend `Dropdown` to open at a point. Its trigger, current value and check mark have no meaning here, so both uses would get harder to follow.
3. Edit names inside the tree row, as VS Code does. It looks closer to the click, but needs a second focus and error path in a scrolling list.

For dragging, one pointer handler on the tree area was chosen over a `widget.Draggable` per row: the list drops rows that scroll out of view, which would end the drag, and the same handler serves the right-click.

For the trash, `gio trash` was chosen over implementing the freedesktop trash specification, which is far more code for per-volume rules `gio` already handles.
