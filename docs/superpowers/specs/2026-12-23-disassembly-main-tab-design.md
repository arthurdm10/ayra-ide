# Disassembly as a Main Tab: Design

**Status:** approved 2026-12-23

## Intent

Disassembly is only available in the lower-right inspector, which is too narrow for reading code and hides Stack and Memory while it is shown. A user who wants to work in disassembly should be able to put it in the main panel, with registers and stack or memory still beside it.

## Goals

- The whole Disassembly panel can move to the main panel: the live debug window and every static view (Listing, Graph, References, Search and the others).
- Source files stay one click away.
- Shortcuts act on what is on screen, never on hidden source.
- The live debug window has a selected instruction, as the static listing does, so the same shortcuts work in both.

## Non-goals

- Source and disassembly side by side in the main panel. This design does not prevent adding it later.
- Two copies of the panel, detachable windows, or moving other inspector tabs.
- Remembering the location between runs, or a setting for it. Every run starts with Disassembly in the inspector.
- Following calls and jumps in the live window with `Enter`. It only holds the instructions around the current one, so the target is often not loaded.

## Approaches

| Approach | Trade-off |
| --- | --- |
| **A tab in the main tab strip (chosen)** | Files stay visible and the way back is obvious. Needs focus and shortcut routing. |
| Extend the graph's Expand/Collapse to the whole panel | Smallest change, but it covers the file tabs and the way back is hidden. |
| Split source and disassembly | Shows both, but is cramped between the explorer and the inspector. |

## Layout

```
┌ Explorer ┬ main.asm │ util.asm │ Disassembly × │ + ┬ Registers ─────────┐
│          │                              Copy  Dock  │ rax 0x1 …          │
│          │ app.o                          Flavor    │ rbx 0x0 …          │
│          │ [Listing] [Graph] [Overview] [Symbols] … ├ Stack│Memory│SIMD… ┤
│          │   401000  mov  eax, 1                    │ 0x7ffe… 00 00 …    │
│          │ ● 401005  mov  edi, 1                    │                    │
└──────────┴──────────────────────────────────────────┴────────────────────┘
```

The Disassembly tab is always last in the strip, before `+`. Its label is plain text, so it needs no symbol the built-in fonts may lack.

## Behavior

### Moving

- **Open in main**, a button beside the inspector's **Copy** button while the Disasm tab is active, moves the panel, brings its tab to the front and gives it focus. One button there covers the static, live and empty states.
- In the main panel, a row under the tab strip holds **Copy** and **Dock**. Dock sends the panel back.
- A new command, **Move Disassembly to/from Main Panel** (`view.toggleDisasmMain`), does the same from the Command Palette. It has no default key.
- The tab's `×` docks the panel, as does `Ctrl+W` when Disassembly is in front. Neither closes the binary or a file.
- While the panel is in main, the inspector has no Disasm tab. If that tab was active, Stack is shown. Docking selects the Disasm tab again.
- Scroll position, selected instruction and current view survive a move.
- The graph's **Expand** and **Collapse** buttons are removed, because Open in main and Dock replace them.
- Starting or stopping a debug session changes the content, not the location. With nothing to show, the tab keeps the existing empty message.

### Which tab is in front

Source comes to the front when the user:

- clicks a source tab, even the one already active underneath;
- opens a file from the explorer, even if it is already the active one;
- creates a file, scratch tab or scratchpad;
- follows a definition, reference, search result, outline symbol or diagnostic;
- moves to a lesson step whose target is the editor.

The Disassembly tab stays open behind it. These do **not** change what is in front: a debug stop or step, a build, closing or renaming a source file, or formatting.

`Ctrl+Tab` and `Ctrl+Shift+Tab` include the Disassembly tab. Whenever it comes to the front, the strip scrolls to make it visible.

### Finding the panel

Focus Disassembly (`Ctrl+Alt+D`), Open Binary, Go to Symbol or Address, Search Disassembly, Show Control-Flow Graph and the graph's Callers button all show the panel where it currently is. None of them moves it.

### Selection in the live view

The live window has no selected row today. It gets one, in both the inspector and the main panel:

- Click a row, or press `Up` / `Down` while the panel has focus, to select an instruction. The list scrolls to keep it visible. The arrows no longer scroll the live view on their own; `PgUp`, `PgDn`, `Home` and `End` still do.
- At each new stop, the current instruction becomes the selection. `F9` therefore works right after a step, without selecting anything first. Moving through stop history does the same for the stop shown.
- Between stops the selection stays on its address when the rows refresh, for example after a syntax change. If that address is no longer in the window, nothing is selected.
- The selected row uses the static listing's `›` marker, which stays distinguishable from the current-instruction marker when both are on one row.
- The row's own buttons keep working, and also select the row. Clicking the address still opens it in Memory.
- `Enter` does nothing in the live view.

### Keys while Disassembly is in front

| Key or command | Static view | Live view |
| --- | --- | --- |
| `Up` / `Down` | As in the inspector | Move the selection |
| `Enter` | As in the inspector | Nothing |
| `PgUp`/`PgDn`, `Home`/`End` | As in the inspector | Scroll |
| `gdb` preset letters | Work | Work |
| Toggle Breakpoint | Selected instruction | Selected instruction |
| Run to Cursor, Set Next Instruction | Selected instruction, when paused in this binary | Selected instruction, when paused |
| Find | Search Disassembly | Status message |
| Edit or Enable/Disable Breakpoint, Run Through This Line, Replace, Rename Symbol, Format, Go to Definition, Find References | Status message | Status message |
| Run, Debug, Step, Save | Unchanged | Unchanged |

The message says what is missing: a source tab, a selected instruction, or a paused program. In the static views, only the Listing and the Graph show the selected instruction; in the others these commands ask for a selection. In the live view, Toggle Breakpoint does what the row's breakpoint button does: it sets a source breakpoint when the instruction maps to an open file, and an address breakpoint otherwise. These rules apply whenever Disassembly is in front, even if focus is in another panel.

`Escape` in another panel returns focus to the main panel, as today. With the main panel focused, it returns from the graph to the listing, and from any other view it brings source to the front and leaves the tab open. An open palette, dialog or prompt still takes `Escape` first. An open find bar or hover closes when Disassembly comes to the front.

### Copy

The panel gets its own **Copy** button in main, since the inspector's button copies the inspector's tab. **Copy Inspector Panel as Text** copies the disassembly when it holds focus in main, and otherwise the inspector's tab.

### Accessibility

- In main, the panel takes the editor's place in the `Ctrl+F6` order, with the same focus ring and `dim_unfocused` behavior.
- The new buttons are reachable with `Tab`. The active tab is marked as source tabs are, and nothing animates.
- The status bar hides the source line and column while Disassembly is in front.

## Implementation constraints

- **State:** two UI-only booleans on `Shell`: whether the panel is in main, and whether it is in front. They replace `cfg.expanded`. The coordinator does not learn about the tab, and it is never a workspace document or part of the saved session.
- **One instance:** the lists, clickables and text fields exist once, so the panel is laid out in one place per frame.
- **One entry point:** a single "show disassembly" helper replaces the scattered `activeInspectorTab = inspectorTabDisasm` assignments that precede a focus change.
- **Focus:** the panel uses `subFocus` in the inspector. In main it needs its own tag, because the inspector still uses `subFocus`. `panelTag`, `focusedPanel`, `panelFrame`, the listing's key filters, the `gdb` letter filters and every direct `FocusCmd` to `subFocus` for disassembly must use the right one.
- **Source to front:** call it from the user's own actions. Do not infer it from a changed `ActiveTabID`: a debug stop in another file also changes that. Navigation is detected from a changed `Reveal.Seq` before layout, because `applyReveal` runs only when the editor is laid out. Remember the last `Seq` seen separately from `revealSeq`, which stays behind when a reveal is never applied.
- **Live selection:** UI-only state on `Shell`, stored as an address, because row indexes change when the window is reloaded. Detect a new stop from `StateSnapshot.StopSeq` (and a history move from the stop shown), not from a changed `RIP`: a breakpoint in a loop stops at the same address again. The commands reuse `ToggleDisasmBreakpoint`, `RunToAddress` and `SetNextInstruction`.
- **Graph building:** `SetGraphOpen` is true only when the graph is actually visible: in front in main, or on the active inspector tab.
- **Tab strip:** reuse `components.TabBar` with a reserved ID that cannot match a document ID. Add scrolling to the active tab.
- **Scope:** changes stay in `internal/ui`, apart from registering the command in `internal/app/commands.go`. No new dependency.

## Verification

Automated tests in `internal/ui/panels`, using the existing shell test harness:

1. Moving and docking keep the selection, view and scroll position, for the static and live views.
2. Each "source to front" trigger works, including the already active file. A debug stop, and closing or renaming a file, do not trigger it.
3. Each entry point shows the panel in both locations.
4. With Disassembly in front, every command in the keys table leaves the hidden source's text and breakpoints unchanged. Toggle Breakpoint reaches the selected instruction.
5. `gdb` letters, arrows, `Enter`, `Escape`, `Ctrl+W`, `Ctrl+Tab` and `Ctrl+F6` work in main.
6. The graph is not built while its tab is behind source.
7. Copy picks the right panel.
8. In the live view, clicks and arrows select a row, a new stop selects the current instruction even when `RIP` is unchanged, and a refresh keeps the selected address or clears it. Toggle Breakpoint, Run to Cursor and Set Next Instruction act on the selected address.

The existing Expand/Collapse tests are rewritten for Open in main and Dock. `make ci` passes, and the app is checked by hand at a narrow window size and with a high-contrast theme.

## Documentation

Update `docs/binary-analysis.md` (Expand/Collapse and its `Escape` behavior), `docs/shortcuts.md` (new command, and contextual keys including the live view's arrows) and `CHANGELOG.md`. Also update `docs/debugging.md` if it describes the live view.

## Decisions to check

These were not discussed; they are proposals:

- The location is not remembered between runs.
- Expand/Collapse is removed instead of kept as a second name for the move.
- `Escape` brings source to the front but does not dock the panel.
- `Ctrl+F` opens Search Disassembly in the static view.
- In the live view, each new stop moves the selection to the current instruction, replacing the user's own selection.
- Commands with no disassembly equivalent show a message instead of switching to source.
