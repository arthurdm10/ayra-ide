# Interactive Assembly Tutorials — Implementation Plan

**Date:** 2026-12-21 (revised 2026-12-22)
**Status:** Draft, revision 2 — Phase 0 (the six lessons) is written and verified; the engine phases are design-level, not yet split into tasks
**Scope:** A first lesson track of six lessons, the minimal engine those lessons need, and three learner features that stand on their own (Run Through This Line + scratchpad, two beginner-mistake lint rules, C snippets as lesson specs).
**Roadmap:** Milestone 13, the last entry of the milestone roadmap for now. It shares `debug_actions.go`, `toolbar.go` and `commands.go` with Milestone 10, which is in development, so it starts after that milestone merges; it also uses the same GDB expression syntax as Milestone 10's `ASSERT` annotations.

---

## Goal

Teach x86-64 assembly inside ASM-IDE with lessons whose objectives are checked against the learner's real program and real debugger state. A learner opens the Learn tab, starts a lesson, edits and debugs an ordinary project folder with the ordinary tools, and sees objectives tick as the program's behaviour and state match what the lesson asks for.

Revision 1 built a general engine (33 check kinds, 19 event types, a workspace stash, a headless verifier) and proved it on a three-lesson smoke pack. This revision inverts that: the lessons are written first, and the engine contains only what they use.

---

## What Changed in Revision 2

| # | Revision 1 | Revision 2 | Why |
|---|---|---|---|
| 1 | Engine first, smoke pack to exercise it | Six real lessons first (Phase 0); the check set is derived from them | A schema proven on lessons that exist to test it will not fit the real curriculum, and the milestone would ship nothing a learner uses. |
| 2 | 33 check kinds, many of them gestures ("opened the Memory tab", "stepped 3 times") | 7 check kinds, 5 of them outcomes | Gesture checks test obedience, break when the UI changes, and needed most of the event plumbing. |
| 3 | Static multiple-choice quiz | Prediction against live state: answer first, the debugger reveals | The roadmap research says learner errors are mostly wrong branch conditions; predict-then-observe targets that and only this IDE can do it. |
| 4 | In-memory workspace stash + temp sandbox + drafts in the progress file | A lesson is a normal project folder; Start is Open Folder | Deletes the stash, the temp-dir lifecycle, the drafts map and the special cases in quit and session handling. **Reverses revision 1's confirmed decision 1.** |
| 5 | Every lesson ships GAS and NASM; syntax switch mid-lesson | A lesson ships the variants it has; the variant is chosen at Start | Mandatory dual syntax doubles authoring and testing forever; mid-lesson switching has no clear semantics. |
| 6 | `register_value`, `flag_state`, `stack_slot`, `memory_bytes`, `simd_lane` | One `stopped_expr` check in GDB expression syntax | The same syntax as breakpoint conditions (Milestone 9a) and `ASSERT` comments (Milestone 10): one expression language in the IDE. |
| 7 | Headless verifier with its own GDB engine | Verify is the existing Run Testcases on the lesson's `tests/` directory | `toolchain.RunTestcase` already pipes stdin, enforces timeouts and diffs output; the lesson folder is then gradeable with `asm-ide --grade`. |
| 8 | — | New: Run Through This Line + scratchpad template | Cuts "what does this instruction do?" from a full program-build-debug cycle to one keypress. |
| 9 | — | New: two beginner-mistake lint rules | Names the mistake (ran off the end, `rcx` clobbered by `syscall`) instead of leaving a bare SIGSEGV. |
| 10 | — | New: C snippets in lesson prose as the spec | Most learners arrive knowing C or Python. Costs no engine work. |
| 11 | — | New: every lesson records the public sources it drew on, with licence and access date | Credits the material, gives learners further reading, and keeps reuse rights explicit. |

Also dropped: custom disk packs (deferred, see Deferred), `Ctrl+Alt+T` (the default "open terminal" shortcut on GNOME and Ubuntu), `order: sequential`, per-objective `latch`, step-level starter files, Apply Solution, inspector-tab and toolbar-button indicators.

---

## Design Decisions

1. **Content first.** Phase 0 writes the six lessons completely (prose, starter files, solutions, tests) before any engine code. Its exit check runs with tools that exist today.
2. **A lesson is a project folder.** The working copy lives at `os.UserConfigDir()/asm-ide/lessons/<pack>/<lesson>/<syntax>/` and holds source files, `.asmide.json` and `tests/`. It is materialized from the embedded pack on first Start and never overwritten afterwards. Outline, Go to Definition, breakpoints, Run Testcases and `--grade` work in it because nothing about it is special.
3. **The active lesson is derived from the workspace root.** When the open folder is a lesson folder, the Learn tab shows that lesson. `session.json` already reopens the last folder on launch, so a lesson resumes after a restart with no extra state.
4. **Outcomes over gestures.** Objectives check what the program does and what state it reaches. The only gesture checks are the two a first debugging session needs.
5. **Predict, then observe.** Prediction prompts are objectives. They complete when the debugger reveals the answer, right or wrong; correctness is shown and recorded, not required.
6. **Every objective latches.** Once passed it stays passed until Reset Lesson. Progress only moves forward, so `latch` and `order` are not needed.
7. **No work per keystroke.** Objectives are evaluated when a build is reported, a test run ends, a breakpoint changes, the debugger stops, or a prediction is submitted. Highlight anchors are resolved in the UI where the editor already re-tokenizes on change.
8. **Lessons are original; sources are credited.** Public material informs a lesson and is listed in it. Prose, example programs and exercises are written for this IDE, not adapted, unless the source's licence allows it and the entry says so. Primary references (the System V ABI, Linux man pages, the GAS and NASM manuals, the Intel manual) are the authority for facts; tutorials and blog posts inform the teaching approach, exercise ideas and common mistakes.
9. **Accessible, non-animated guidance.** Callouts are steady accented borders with a text badge, read only from `ResolvedTheme` tokens and the typed font sections, and respect `reduce_motion`.

---

## Phase 0 — The Lessons

Track: **First Steps**. The lessons are authored for GAS, the shipped `default_assembler`, in Intel syntax (`.intel_syntax noprefix`), the notation of the IDE's own GAS starter template. NASM variants are follow-up content with no engine change, and are close to a copy because the operand order is the same. Lesson 3 has a short section on reading AT&T syntax, which GDB and `gcc -S` print by default.

| # | Lesson | The learner does | Checks used |
|---|---|---|---|
| 1 | Your first program | Fixes a misspelled mnemonic so the program assembles; changes the exit status to 42. | `builds`, `tests_pass` |
| 2 | Registers and arithmetic | In the scratchpad, predicts `rax` after `mov`, `add`, `sub`, and after a write to `eax` (zero-extension). Then writes `(a + b) * c` as the exit status, using `imul`. | `predict` ×4, `source_uses`, `tests_pass` |
| 3 | Flags and branches | Predicts ZF and CF after `cmp`; predicts whether two jumps are taken. Bug hunt: `max` returns the smaller value because the branch condition is wrong. | `predict` ×4, `tests_pass` |
| 4 | Loops and a first debug session | Sets a breakpoint at the loop marker, starts debugging, stops there; predicts `rcx` two iterations later; runs to a marker after the loop, where the counter is zero (a breakpoint at the top of a `dec`/`jnz` loop never sees zero). Then writes sum 1..N. | `breakpoint_at`, `stopped_at`, `predict`, `stopped_expr`, `tests_pass` |
| 5 | Memory, the stack and output | Predicts `rsp` after a `push`; reaches a stop where the top of the stack holds 7. Bug hunt: a write to `.rodata` segfaults (the crash explainer leads to the fix). Prints a string with `write`. | `predict`, `stopped_expr`, `tests_pass` |
| 6 | Functions and calls | Writes `max3` with `call` and `ret`. Bug hunt: a callee clobbers `rbx` (the ABI checker flags it). | `source_uses`, `stopped_at`, `tests_pass` |

Phase 0 runs in three steps per lesson:

1. **Research.** One research note per lesson in `research_notes/tutorials/<NN-lesson>.md` (gitignored, like the other research notes): candidate sources, what each contributes, its licence as stated on the page, and whether it matches x86-64 Linux. Every URL in a note was fetched during the research and carries a short quote of the passage used; a link that could not be fetched is listed as unverified and not used.
2. **Source approval.** The source list is reviewed before the lesson is written. Sources that are 32-bit, DOS-era or built on `int 0x80` are used only for ideas that transfer, and are marked so.
3. **Writing.** Every exercise and bug hunt taken from a note is assembled and run first; most of the notes' exercise ideas are untested, and two of the sources have wrong example code or answer keys. The lesson is then written from the note. Lesson prose does not claim research support for its teaching method: the research found no study of which branch mistakes assembly learners make, and only second-hand evidence for predict-then-observe. Each source that shaped it goes into `lesson.json` (see Lesson Format), so the facts a lesson depends on live in the repository even though the notes do not.

Authoring conventions:

* **C as the spec.** Where a task has a natural high-level form, the step shows it as a fenced `c` block ("write the assembly for this loop"). The renderer treats every fenced block as monospace text, so this is a convention, not a feature.
* **Bug hunts over tours.** A broken program plus failing tests teaches the debugger better than "click Step three times".
* **`ASSERT` comments are welcome in starter files** once Milestone 10 lands (`; ASSERT $rax == 42`). They make a starter program self-checking during a debug session with no lesson-engine code. Lesson markers (`; @loop`) cannot collide with them: an annotation must start with an upper-case `WATCH`, `ASSERT` or `LOG`.

**Exit check for Phase 0:** for every lesson, `asm-ide --grade --tests <lesson>/tests <lesson>/solution` passes and the same command on the starter files fails; and every lesson lists at least one source with every field filled. No new Go code is needed to run it.

**Phase 0 result (2026-12-22).** The six lessons are in `internal/tutorial/builtin/first-steps/`: 37 steps, about 8,900 words, 41 objectives (19 predictions, 6 test runs, 5 expression stops, 5 source checks, 4 line stops, 1 breakpoint, 1 build). Every solution passes its tests and every starter fails them, and every prediction and expression was replayed in GDB 18.1 against the lesson files. None has been tried in the IDE, because the engine does not exist yet. What writing them showed:

* **A crash check was missing.** Lesson 5's bug hunt needs "the debugger stopped here because of a segmentation fault"; without it, stepping to the line before it faults would pass. `stopped_at` gained an optional `signal`. The objective is optional, so a learner who spots the bug by reading is not blocked.
* **Predictions reveal at the next matching stop only.** "What will the counter be two trips from now" cannot be checked; lesson 4 grades the one-trip version and leaves the two-trip version as an unchecked exercise. Not worth a schema change for one use.
* **`source_uses` sees the whole entry file.** In lesson 6 the starter already contains `call` and `ret` in `_start`, so those two objectives pass before the learner writes anything. The tests carry the real check.
* **Fixed inputs limit what a test can catch.** Lesson 3's bug hunt has one input pair, so deleting the jump also passes. Varying inputs needs stdin parsing, which this track does not teach.

A second track (watchpoints, syscall catchpoints, reverse stepping, live patching) follows the same rule: write the lessons, then add only the checks they need.

---

## Lesson Format

```text
internal/tutorial/builtin/first-steps/
  pack.json                         # id, title, lesson order
  03-flags-branches/
    lesson.json                     # steps, objectives, hints
    steps/01-compare.md             # prose with fenced code blocks
    gas/                            # one directory per variant the lesson ships
      main.s
      .asmide.json
      tests/max.in  tests/max.out  tests/max.exit
      solution/main.s
```

`.gitignore` ignores `*.out` everywhere except under `testdata/`, which would silently drop every lesson's expected-output fixture. Phase 0 adds the exception `!internal/tutorial/builtin/**/*.out`.

The schema below is provisional until Phase 0 is done; it holds only what the six lessons use.

```go
// Pack is an embedded collection of lessons.
type Pack struct {
	SchemaVersion int      `json:"schema_version"` // must be 1
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Lessons       []string `json:"lessons"` // lesson directory names, in order
}

// Lesson is one multi-step tutorial. Variants are discovered from the
// directories present ("gas", "nasm"); a lesson needs at least one.
type Lesson struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Summary    string `json:"summary"`
	Difficulty string   `json:"difficulty"` // "beginner" | "intermediate" | "advanced"
	Steps      []Step   `json:"steps"`
	Sources    []Source `json:"sources"` // at least one
}

// Source is one public resource a lesson drew on.
type Source struct {
	Title    string `json:"title"`
	Author   string `json:"author"`             // person or organisation
	URL      string `json:"url"`                // https only
	Archived string `json:"archived,omitempty"` // archive.org snapshot, when one exists
	License  string `json:"license"`            // as stated by the source, or "all rights reserved"
	Accessed string `json:"accessed"`           // YYYY-MM-DD
	UsedFor  string `json:"used_for"`           // what the lesson took from it, one sentence
	Adapted  bool   `json:"adapted,omitempty"`  // true when text, code or an exercise was adapted, not only ideas
}

// Step is one guided stage.
type Step struct {
	ID          string      `json:"id"`
	Title       string      `json:"title"`
	BodyFile    string      `json:"body_file"`              // prose with fenced code blocks
	Highlights  []Anchor    `json:"highlights,omitempty"`   // lines to mark in the editor
	FocusTarget string      `json:"focus_target,omitempty"` // "editor" | "registers" | "stack" | "memory" | "console"
	Objectives  []Objective `json:"objectives"`
	Hints       []string    `json:"hints,omitempty"`
}

// Objective is one checklist item, satisfied by exactly one check.
type Objective struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Optional bool   `json:"optional,omitempty"`
	Check    Check  `json:"check"`
}

// Anchor locates a source line across learner edits.
type Anchor struct {
	File   string `json:"file,omitempty"`   // empty = the variant's entry file
	Marker string `json:"marker,omitempty"` // comment tag, e.g. "@loop"
	Label  string `json:"label,omitempty"`  // symbol name
	Offset int    `json:"offset,omitempty"` // lines relative to Marker or Label
	Line   int    `json:"line,omitempty"`   // fallback, 1-based
}
```

`Check` is one flat struct with a `kind` and that kind's parameters. Prose lives in files because multi-paragraph text in JSON strings is miserable to author.

Conventions fixed while writing lesson 1:

* **Step bodies are plain text plus fenced code blocks.** No headings, lists, bold or inline backticks: the renderer splits on fences and draws everything else as paragraphs in one font. A code or output sample longer than a few words goes in a fenced block.
* **A step may have no objectives** (a reading step or an unchecked experiment); `objectives` is then an empty list and Next is always enabled.
* **Extra source files are allowed.** A lesson may ship a second file beside the entry file (for example `explore.s`, a small program to step through for predictions); anchors name it with `file`. `solution/` holds only the files that differ from the starter, and an anchor in a file absent from `solution/` is validated against the starter copy.
* **Tests always build the entry file.** Run Testcases builds the active tab today, so in a lesson the Learn panel's Run Tests passes the variant's `entry_file` as the build target; otherwise a learner with `explore.s` open would test the wrong program. `--grade` builds every source file in the directory, so the Phase 0 exit check reads the entry file's row of the report.

**Load-time validation** (a pack that fails any of these does not load, with a message naming the file and field):

* unknown JSON members and unknown check kinds are rejected (`encoding/json/v2` with unknown members rejected);
* every kind's required parameters are present;
* every anchor resolves against the starter files **and** the solution files of every variant;
* `body_file`, starter and solution paths are relative, clean and inside the pack;
* every lesson has at least one source; each has a title, author, `https` URL, licence, a valid `accessed` date and `used_for`; a source with `adapted: true` must not be "all rights reserved".

---

## Checks

| Kind | Parameters | Passes when | Evaluated |
|---|---|---|---|
| `builds` | — | The latest build reported no errors. | when a build is reported |
| `source_uses` | `mnemonic`, `negate` | The entry file uses (or does not use) the mnemonic, per `lang.TokenizeX86` (comments and strings ignored). | when a build is reported |
| `tests_pass` | — | The latest Run Testcases passed every case in `tests/`. | when a test run ends |
| `breakpoint_at` | `anchor` | A breakpoint is set on the anchor's resolved line. | when breakpoints change |
| `stopped_at` | `anchor`, `signal` (optional) | The debugger is paused on the anchor's resolved line; with `signal` (e.g. `SIGSEGV`), only when that stop is a crash with that signal. | on a live stop |
| `stopped_expr` | `expr`, `anchor` (optional) | The debugger is paused (on the anchor's line, if given) and `expr` evaluates non-zero. | on a live stop, off the lock |
| `predict` | see below | The learner answered at `ask_at` and the debugger has since revealed the actual value. | on answer and on a live stop |

Notes:

* `stopped_expr` uses `debug.Engine.EvalAddress`, the call the breakpoint dialog's live check already uses for conditions (`Controller.finishLiveCheck`). It runs in a `c.wg` goroutine guarded by `debugGen` and `stopSeq`, the same pattern as that check. Examples: `$rcx == 0`, `*(long*)$rsp == 7`, `($eflags >> 6) & 1`. Two GDB rules bit while writing the lessons: `$rsp` is a pointer, so arithmetic on it needs a cast (`$rbx - (long)$rsp`), and an assembly symbol has no type, so data is read as `*(long*)&value`. **First task of Phase 3:** confirm on the GDB matrix that a comparison evaluates to 0 or 1 through this call; if a GDB version disagrees, add a dedicated evaluate method to the engine.
* Stops inspected through Stop History (`HistoryCursor >= 0`) never satisfy a check.
* Live `run_stdout` and `run_exit_code` checks are gone on purpose. Run output passes through a PTY with echo on, so it contains stderr and the learner's typed input; exact comparison belongs to `tests_pass`, which uses pipes.

### Predictions

```json
{ "kind": "predict", "ask_at": {"marker": "@before-jump"},
  "prompt": "Will the jump on the next line be taken?", "answer": "branch",
  "explain": "cmp set SF != OF, so jl is taken." }

{ "kind": "predict", "ask_at": {"marker": "@loop"}, "reveal_at": {"marker": "@done"},
  "prompt": "What will rax hold when the loop ends?", "answer": "value", "expr": "$rax" }
```

* While the debugger is paused on `ask_at` (that line has not run yet), the Learn panel shows the prompt with an input: a number field (decimal or `0x` hex) for `value`, Taken / Not taken for `branch`.
* **Reveal.** `branch`: the next live stop whose snapshot has `Branch != nil` gives the answer from `Branch.Taken`. Asking one instruction before the jump keeps the branch explainer from showing the answer first. `value`: the next live stop on `reveal_at` (or the next stop of any kind when it is omitted) evaluates `expr`.
* The objective passes at reveal. The panel shows predicted against actual and the `explain` text; the progress file records whether the prediction was right, and the lesson's last step shows the tally.
* Stepping past `ask_at` without answering leaves the objective pending with the line "Restart or reverse-step to answer first". The same line shows when the program ends before the reveal (for example an answer given on a loop's last trip).
* The prompt appears whenever the current step has an unanswered prediction and the debugger is paused on its `ask_at` line, including when the learner opens the step while already paused there. Lesson 2 runs six predictions through one debug session across four steps.
* The answer field accepts a full 64-bit value in decimal or `0x` hexadecimal.
* `explain` is fixed text. When the actual value depends on whether the learner has already fixed a bug, the text covers both cases.

---

## Learner Features Outside the Engine

These ship in Phase 1 and are useful without any lesson.

### Run Through This Line, and the scratchpad

* **Command `debug.runThroughLine`** ("Run Through This Line"): build if the source changed, launch if no session is live, run to the caret line, then step over it once (`ni`). The debugger ends up paused just after that line, so the changed-register highlights and the flag explainer describe exactly that line's effect. Default key: `Ctrl+Enter`. It is unbound in the command table and in the `jetbrains` and `gdb` presets, and the editor widget claims Enter only with an optional Shift. The shortcut parser in `internal/ui/panels/keymap.go` knows `Tab` but not `Enter`, so it gains that key name (matching both `key.NameReturn` and `key.NameEnter`).
* **Controller:** `RunThroughLine(src, docID string, line0 int)` in `internal/app/debug_actions.go`. It reuses `startDebug` and `RunToLocation`, holding a small pending target that `consumeDebugEvents` advances on each stop (reached the line → `NextInstruction`). If the program exits first, the status reads "line N was not reached".
* **Scratchpad:** a new entry in `toolchain.Templates()` per assembler (`_start:`, a marked region to type in, an exit stub) and a command `scratchpad.new` that calls the existing `NewScratchTab` with it. No new panel, no hidden file: the learner types a line, presses the key, reads the inspectors.
* **Ceiling:** every press re-runs the program from the start, so side effects repeat (a `write` prints again) and the latency is a build plus a GDB launch. Recorded in `docs/tech-debt.md`; the upgrade path is to keep the session and inject the assembled bytes.

### Beginner-mistake lint

Two rules in `internal/lang/lint.go`, reported with the existing build-time lint in `Controller.reportBuild`:

* **Runs past the end:** the last instruction of the text section is not an unconditional transfer (`jmp`, `ret`, `syscall`, `call`, `hlt`, `ud2`). Message: "Execution continues past the last instruction; is an exit syscall or `ret` missing?"
* **`syscall` clobbers `rcx` and `r11`:** after a `syscall`, on straight-line code up to the next label or control transfer, `rcx` or `r11` (any width) is read before it is written. Message: "`syscall` overwrites rcx and r11; this reads the overwritten value." The authority is the System V AMD64 ABI, section A.2.1; the `syscall(2)` man page does not state it.

Both use the tokenizer and the dialect-aware `quoteScanner` (AT&T puts the destination last, Intel first). Both are heuristics that stop at the first label or branch; that ceiling goes in `docs/tech-debt.md`.

---

## Architecture & Data Flow

```mermaid
flowchart LR
    subgraph Core["Headless Pure-Go Core (Zero UI Imports)"]
        T["internal/tutorial\n• Pack/Lesson schema, embedded loader, validation\n• Anchor resolver\n• Objective evaluator (pure functions)\n• Progress store"]
        L["internal/lang\nTokenizeX86 / ExtractOutline / lint"]
        TC["internal/toolchain\nRunTestcase, Templates"]
        DB["internal/debug\nEngine + Snapshot"]
        WS["internal/workspace\nManager (lesson folder = normal folder)"]
    end

    subgraph Coord["Thin Coordinator (internal/app)"]
        C["app.Controller\n• lesson derived from ws.Root()\n• evalLesson at build / test / breakpoint / stop\n• StateSnapshot.Tutorial, StateSnapshot.Tests"]
    end

    subgraph UI["Gio UI Layer (internal/ui/panels)"]
        E["ExplorerPanel\n4th tab: Learn\n(catalog + active lesson)"]
        ED["Editor\n'asm-tutorial' line decorations"]
        SH["Shell\nsteady panel callouts"]
    end

    T --> L
    C --> T
    C --> WS
    C --> TC
    C --> DB
    E -->|"Start / Next / Hint / Predict / Reset"| C
    C -->|"immutable StateSnapshot + invalidate()"| SH
    SH --> E
    SH --> ED
```

Boundary compliance (`AGENTS.md`):

* `internal/tutorial` imports no `gioui.org` or `gvcode`, and neither `internal/toolchain` nor `internal/debug`: the evaluator takes plain values (build ok, test totals, breakpoint lines, stop line, expression results) from the controller.
* Materializing a lesson folder, loading packs and saving progress run in `c.wg` goroutines with `context.Context` timeouts.
* No new engine wiring in `cmd/asm-ide/main.go`; `headless.Deps` is unchanged.

---

## Proposed Changes

### 1. `internal/tutorial` (new, pure Go)

* `schema.go` — the types above and `Check`.
* `loader.go` — `LoadEmbedded() ([]Pack, []Lesson, error)` from `//go:embed all:builtin` (the `all:` prefix keeps `.asmide.json`; `**` is not a recursive pattern in `embed`), plus the load-time validation.
* `anchor.go` — `Resolve(a Anchor, src string) (line int, ok bool)`: marker inside a `lang.TokenComment` token, else label via `lang.ExtractOutline`, else the clamped line. A label on a line of its own resolves to the next line that holds an instruction, as GDB's `break label` does, so a learner adding a comment under the label does not move the anchor.
* `evaluator.go` — `Evaluate(step Step, in Inputs, passed map[string]bool) (newlyPassed []string)`; pure, table-testable. `Inputs` carries the values listed under Architecture.
* `materialize.go` — `Materialize(pack, lesson, syntax, dir)`: writes the variant's files into a sibling temp directory and renames it into place; a no-op when `dir` exists. `Reset(…)` replaces `dir` the same way.
* `progress.go` — `tutorials_progress.json` next to `session.json`, written atomically (`0600`, 1 MiB load cap, corrupt file → warning and empty progress, as `internal/workspace/session.go` does). It holds no source text:

  ```go
  type Progress struct {
  	Version         int                       `json:"version"`
  	PreferredSyntax string                    `json:"preferred_syntax,omitempty"`
  	ReturnTo        string                    `json:"return_to,omitempty"` // folder open before the first lesson
  	Lessons         map[string]LessonProgress `json:"lessons,omitempty"`   // "<pack>/<lesson>/<syntax>"
  }

  type LessonProgress struct {
  	Step        int                   `json:"step"`
  	Passed      []string              `json:"passed,omitempty"` // "<stepID>/<objectiveID>"
  	Predictions map[string]Prediction `json:"predictions,omitempty"`
  	Completed   bool                  `json:"completed,omitempty"`
  }
  ```

### 2. `internal/app`

* **`workspace_actions.go`** — extract the block duplicated at the two workspace-swap sites (restore session and `loadFolderAsync`) into one `swapWorkspaceLocked`. It gains one line: attach or detach the lesson by matching the new root against the lessons directory. `persistSession` and `unsaved.go` are untouched.
* **`tutorial_actions.go` (new)**
  * `StartLesson(packID, lessonID, syntax string)`: in a goroutine, materialize the folder if absent, record `ReturnTo` when the current root is not a lesson folder, then call the existing `OpenFolder`. Unsaved edits in the current workspace get the standard unsaved-changes prompt.
  * `LessonNextStep()`, `LessonPrevStep()`, `LessonRevealHint()`, `LessonAnswerPrediction(objectiveID, answer string)`, `LessonShowSolution()` (opens the solution as a scratch tab through `NewScratch`), `LessonReset()` (re-materializes the folder, clears that lesson's progress, reopens it).
  * `LessonReturn()`: `OpenFolder(ReturnTo)`. There is no "exit" state: leaving a lesson is opening another folder.
  * `evalLessonLocked(trigger)`: gathers `Inputs`, calls `tutorial.Evaluate`, saves progress asynchronously when something newly passed. Called from `reportBuild`, the end of `RunTestcases`, breakpoint changes and live stops. A no-op when no lesson is attached.
* **`test_actions.go`** — keep the last run's results in controller state (`Passed`, `Total`, `[]toolchain.TestResult`) and expose them as `StateSnapshot.Tests`. Today they exist only as log lines.
* **`app.go`** — `StateSnapshot.Tutorial` (`Catalog []LessonSummary`, `Completed`, `ReturnTo`, `Active *LessonView` with the current step, objective states, revealed hints, pending prediction, highlight anchors, focus target). Built once per change and shared, not rebuilt per `Snapshot()`.
* **`debug_actions.go`** — `RunThroughLine` as described above.
* **`commands.go`** — `tutorial.open` ("Open Lessons (Learn)"), `tutorial.nextStep`, `tutorial.prevStep`, `tutorial.hint`, `tutorial.reset`, `debug.runThroughLine`, `scratchpad.new`. Only `debug.runThroughLine` has a default key (`Ctrl+Enter`).

### 3. `internal/lang`, `internal/toolchain`

* `internal/lang/lint.go` — the two lint rules.
* `internal/toolchain/templates.go` — one scratchpad template per assembler.

### 4. `internal/ui/panels`

* **`learn.go` (new)** — `LearnPanel`, the Explorer's fourth tab (`Files | Outline | Search | Learn`).
  * *Catalog* (no lesson folder open, or the learner pressed "Lessons"): lesson cards with title, difficulty, the variants available, a completion mark and `Start` / `Continue`; a syntax preference toggle shown only when some lesson has both variants; `Back to <folder name>` when `ReturnTo` is set.
  * *Lesson*: header (`Lessons`, title, `Step 2 / 5`); body with prose in `SectionWorkspace` and fenced blocks in `SectionEditor` inside a bordered `PanelBg` block; the objectives checklist with non-colour glyphs (`✓`, `○`); the prediction prompt when one is pending, and predicted-against-actual after reveal; `Run Tests` (the existing `CmdRunTestcases`) with per-case results from `snap.Tests`; `Hint (n/total)` revealing one at a time; `Show Solution`; on the last step, a "Sources and further reading" list (title, author, licence, URL as text, and a `Copy link` button per entry); footer `Reset Lesson`, `← Prev`, `Next →` (accented once the step's required objectives have passed).
* **`tutorial_guide.go` (new)**
  * Editor decorations with source `"asm-tutorial"` beside `diagDecorationSource` and `findDecorationSource`: a tinted `Background` and an accent `Border` on each highlighted line. Anchors are resolved against the editor text where `rehighlight` already runs on change.
  * In `Shell.panelFrame` (`focus.go`): when a panel is the step's `FocusTarget` and does not hold focus, a steady 2 dp inset border and a text badge "Step target". No animation.
* **Existing files** — `explorer.go` / `explorer_tabs.go` (the tab, `activeList()` for keyboard scrolling, widen `explorerSplit` to a readable minimum when Learn opens), `toolbar.go` (a `Learn` button), `shell.go` (dispatch for the new commands), `focus.go` (the prediction input counts as Explorer focus).

### 5. Docs

* `docs/tutorials.md` (new) — how lessons work for learners, Run Through This Line, the scratchpad, where lesson folders live and how to reset one. It also says that each lesson lists its sources. The authoring schema is documented when custom packs ship, not before.
* `docs/shortcuts.md`, `docs/configuration.md` (nothing to configure yet; link only), `README.md` (one link), `CHANGELOG.md` under `[Unreleased]`, `AGENTS.md` (add `docs/tutorials.md` to the user-docs list).
* `docs/tech-debt.md` — the entries under Tech Debt below.
* `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` — the Milestone 13 entry exists; mark it complete when the phases ship.

---

## Phases and Exit Checks

| Phase | Delivers | Exit check |
|---|---|---|
| 0 (done 2026-12-22) | The six lessons as files: prose, starter, solution, tests | `--grade` passes on every solution and fails on every starter |
| 1 | Run Through This Line, scratchpad template, two lint rules | In a scratchpad, typing `mov rax, 5` then `add rax, 3` and pressing the key twice shows `rax = 8` with only `rax` and the flags marked changed; a program without an exit shows the "past the last instruction" warning |
| 2 | `internal/tutorial`, lesson folders, Learn tab, progress, `builds` / `source_uses` / `tests_pass` | Lesson 1 is completable end to end; quitting and relaunching resumes it on the same step; `session.json` and the unsaved-changes flow behave exactly as for any folder |
| 3 | `breakpoint_at`, `stopped_at`, `stopped_expr`, `predict`, highlights, panel callouts | Lessons 2–6 are completable; a wrong prediction shows predicted against actual and still completes the objective |

Each phase is shippable on its own. Phase 1 does not depend on Phase 0.

---

## Verification Plan

### Automated

1. **`internal/tutorial`**
   * `loader_test.go`: the embedded pack loads; unknown member, unknown kind, missing parameter, unresolvable anchor, path escape, a lesson without sources and an incomplete source are each rejected with the file and field named.
   * `anchor_test.go`: marker (ignoring the same text in code and strings), label in GAS and NASM, offset, fallback line, all after simulated line insertions.
   * `evaluator_test.go`: table-driven, every check kind, latching, optional objectives, history stops ignored, prediction answered / unanswered / wrong.
   * `progress_test.go`: atomic round trip, corrupt and oversized file recovery.
   * `links_test.go`: `TestLessonLinks` requests every source URL and archived URL and fails on one that no longer resolves. It needs the network, so it is skipped unless `ASMIDE_CHECK_LINKS=1`; `make check-links` sets that and is not part of `make ci`.
   * `builtin_linux_test.go`: **every built-in lesson's solution passes its own `source_uses` checks and its `tests/`; every starter fails at least one.** This is the test that keeps lesson content honest.
2. **`internal/app`**
   * `tutorial_test.go`: `StartLesson` materializes once and never overwrites learner edits; a folder load finishing after `StartLesson` does not replace the lesson (the `wsGen` guard); dirty tabs trigger the standard prompt; objectives pass on build, test, breakpoint and stop triggers with the fake engine; `LessonReset` restores the starter files; `-race` clean.
   * `debug_actions` tests for `RunThroughLine`: launches when idle, restarts when the source changed, steps once after reaching the line, reports an unreached line.
3. **`internal/lang`** — lint rule tests in both dialects, including the cases that must stay silent (a trailing `jmp`, `rcx` written before it is read, a label between the `syscall` and the read).
4. **`internal/ui/panels`** — headless Gio smoke tests rendering the catalog and the lesson view (objectives, pending prediction, revealed prediction, test results, hints), decorations and the panel callout across every built-in theme with `reduce_motion: true`. Add the tutorial highlight background against editor text to `internal/config/contrast_test.go`.
5. **GDB matrix** — `stopped_expr` and `predict` reach GDB only through `Engine.EvalAddress`. Add one `GDB`-named test in `internal/debug` asserting that `$rax == 42` evaluates to 1 and 0, so `make gdb-matrix` covers it without changing the script.
6. **Commands** — `make build`, `make vet`, `make lint`, `make test-race`, `make ci`, `make gdb-matrix`.

### Manual

1. With an unsaved edit in a project, open Learn and start Lesson 1: the standard unsaved prompt appears; after it, the lesson folder opens with the target line highlighted.
2. Finish Lesson 1, quit, relaunch: the lesson folder reopens on the step that was open.
3. Lesson 3: answer a branch prediction wrongly, step, and read predicted against actual with the explanation.
4. Lesson 4: the callout border marks the Registers panel; objectives tick as the breakpoint is set and the stop is reached.
5. `Back to <folder>` reopens the original project.

---

## Deferred

* **Custom and teacher packs from disk.** The folder format makes this small (a directory of lesson directories plus `pack.json`), but publishing `schema_version: 1` freezes the schema; wait until it has survived a second track.
* **The advanced debugging track** and whatever checks its lessons need (watchpoints, syscall catchpoints, reverse stepping, live patching).
* **Second syntax variants** of the First Steps track.
* **Apply Solution**, inspector-tab and toolbar-button indicators, track filters.
* **Opening a source link in the browser.** It needs a per-platform opener behind a seam (`xdg-open` on Linux); until then the Learn panel offers `Copy link`.
* **A persistent scratchpad session** (inject assembled bytes instead of re-running).

## Tech Debt to Record

* Run Through This Line re-runs the program from the start on every press.
* The two lint rules are straight-line heuristics that stop at the first label or control transfer.
* A lesson's step and objective IDs are the keys in the progress file; renaming them in a later release orphans that progress.
* Lesson folders under the config directory are never cleaned up when a lesson is removed from a pack.
* Source links are checked only when someone runs `make check-links`; a link can die between runs, which is why each entry also carries an archived copy where one exists.

## Resolved Questions

1. **Roadmap slot:** Milestone 13, appended after Milestone 12 for now (decided 2026-12-22).
2. **First syntax:** GAS in Intel syntax (`.intel_syntax noprefix`), matching the IDE's GAS starter template (decided 2026-12-22, replacing the earlier "GAS (AT&T)"); NASM variants follow as content.
3. **`Ctrl+Enter`:** free in all three keymap presets and not consumed by the editor; needs the `Enter` key name in the shortcut parser.
