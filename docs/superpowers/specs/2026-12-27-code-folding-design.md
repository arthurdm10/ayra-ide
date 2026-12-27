# Code Folding — Design

**Date:** 2026-12-27
**Status:** approved and built
**Closes:** the folding item deferred from Milestone 5

## Intent

Assembly files get long and have no braces, so nothing in the editor shows where a function ends. Folding hides function bodies so that a file reads as a list of functions, and one function can be studied or stepped through without the rest.

**Goals:** fold functions, inner labels, macros, sections, comment blocks and conditional blocks; an overview of the file in one command; folds that survive edits, tab switches and restarts.

**Non-goals:** folding in the disassembly view; folds the user defines by selecting lines.

**Anti-goals:** hiding something the user needs to see (a stop, an error, a search match, a breakpoint), and deleting text the user cannot see by accident.

## Approaches

How to find the end of a function:

| Approach | Trade-off |
| --- | --- |
| Up to the next label | Simple, but a plain `loop:` cuts the function in two |
| Up to the last branch out | Handles `loop:`, but `_start` often ends in `syscall`, functions can fall through, and "last" still needs a limit |
| **Up to the next function (chosen)** | Needs a rule for which labels are functions; uses the branch out as part of that rule |

How to hide lines:

| Approach | Trade-off |
| --- | --- |
| Remove folded text from the editor | No fork change, but breaks offsets, undo, saving and breakpoints |
| **Lines without height in the layout (chosen)** | Changes the fork, but text, offsets and line numbers stay real |

## What can be folded

Each region has a header line, which stays visible, and a last line. Regions nest.

| Region | Header | Ends |
| --- | --- | --- |
| Function | its label | before the next function or section |
| Inner label | its label | before the next label in the function |
| Macro | `%macro`, `.macro` | its `%endmacro`, `.endm` |
| Section | the directive | before the next section |
| Comment block | first line of 3 or more comment lines | last comment line |
| Conditional | `%if…`, `.if…` | its `%endif`, `.endif`, with nesting |

A label in a code section **starts a function** when any of these is true:

1. It is `_start` or `main`.
2. It is exported (`global`, `.globl`) or has `.type name, @function`.
3. A `call` in the file names it.
4. The code above it cannot fall through (`ret`, `jmp`) and nothing in the file jumps to it.

Local labels (`.name` in NASM, `.Lname` and numeric in GAS) never start a function. Labels in data sections are not functions; the section folds as a whole.

Blank lines and comments directly above the next function belong to that function, so they stay visible. A region that would hide no lines is not offered.

**Known limit:** a function that is reached only through a pointer and follows code that falls through is folded as part of the function above it.

## What the user sees

```
 12 ▾ _start:
 13       call print_num
 20 ▸ print_num:  … 24 lines  ●
 45 ▾ read_num:
```

- A gutter column with `▾` (open) and `▸` (folded). The shape differs, not only the color.
- `… 24 lines` after a folded header. Clicking it unfolds.
- `●` there when a breakpoint is hidden inside, and `×` or `▲` when an error or warning is.

| Command | Default key |
| --- | --- |
| Fold (innermost region at the caret) | `Ctrl+Alt+[` |
| Unfold | `Ctrl+Alt+]` |
| Fold All Functions | palette |
| Fold All Except Current Function | palette |
| Unfold All | palette |
| Toggle Focus Mode | palette |

VS Code uses `Ctrl+Shift+[`, but Shift changes the name of a symbol key on many layouts, the same problem `Ctrl+Shift+=` has in `docs/tech-debt.md`.

**Focus mode** keeps only the current function open: the one the program is stopped in while debugging, otherwise the one with the caret. It is off by default.

## Rules

- **Folds open by themselves** when the caret lands inside one (Go to Definition, search, diagnostics, undo) or the program stops inside one.
- **Arrow keys** step over a fold. **Delete** at the end of a header joins only the next line and opens the fold.
- **Folding with the caret inside** moves the caret to the header.
- **Edits** move folds with their lines. After an edit, each fold is matched to the region that has its header, and takes that region's end. A fold with no region any more opens.
- **Tabs** keep their folds while open.
- **Restarts:** `session.json` stores each fold's header line number and text per file. On load, a fold is restored only where that line still has that text.

## Parts

**Fork (`gvcode`)**

- `TextView.SetFolds`, `Folds`, `RevealLine`, `RevealCaret`, `LeaveFolds`, `SkipFold`.
- The layout gives folded lines no height and moves folds with edits by comparing the lines before and after. This covers typing, undo, redo and replace-all the same way.
- Painting, selection, clicks and the gutter skip folded lines.

**IDE**

- `internal/lang/folds.go`: `FoldRegions(docID, src, assembler)`, pure Go, built on `codeLines` and `statements`.
- `internal/ui/panels/fold_gutter.go`: the arrows, as a gutter provider.
- `internal/ui/panels/folds.go`: commands, the `…` label, focus mode, folds per tab.
- `followPausedLine` calls `RevealLine` before it scrolls.
- `paintHistoryInlays` leaves room for the `…` label on a folded header.
- `internal/workspace/session.go`: the stored folds.
- `go.mod`: the `replace` line moves to the new fork commit.

Regions are recomputed when the text changes, not per frame, so the frame allocation budgets stay as they are.

## Order of work

1. Fork: hidden lines, movement, edits.
2. `FoldRegions` with table tests for GAS and NASM.
3. Gutter arrows, `…` label, Fold, Unfold, folds per tab, opening on a stop.
4. Fold All Functions, Unfold All, Fold All Except Current Function, focus mode.
5. Saved folds.
6. `docs/shortcuts.md`, `CHANGELOG.md`, the roadmap's folding note and the fork entry in `docs/tech-debt.md`.

## Checks

- Every bundled lesson program and template: regions nest correctly, and no function region crosses a section.
- A stop, a diagnostic, a search match and Go to Definition inside a fold each leave the line visible.
- `make ci`, including the frame allocation tests with folds closed.
- A look at the real window: arrows, label, selection across a fold, zoom.

## Left to the builder

The exact glyph sizes and the spacing of the `…` label, within the theme's existing tokens.
