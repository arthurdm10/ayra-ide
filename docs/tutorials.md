# Interactive Tutorials & Learner Tools

ASM-IDE ships an interactive **Learn** tab in the Explorer sidebar (`Files | Outline | Search | Learn`) plus two standalone tools for experimenting with x86-64 instructions: **Run Through This Line** and the **Scratchpad**.

## Starting, resuming, and resetting lessons

Click **Learn** in the toolbar (or run **Open Lessons (Learn)** from the Command Palette) to browse the embedded lessons, grouped by pack. Start with **First steps** (registers, flags, loops, memory and functions). **Numbers and bits** follows it, with signed and unsigned numbers, changing the size of a value, masks and shifts, and division. It ends with three practice exercises (leap year, counting 1 bits, Collatz steps), where you get a task and a set of tests and write the whole function. **Memory and data** covers walking through arrays, arithmetic with `lea`, text that ends with a zero, and records and byte order. Its three practice exercises are reversing a string, counting the letters of DNA and binary search. **Functions and the stack** covers local variables, keeping values across a call, recursion and calling C, with Armstrong numbers, matching brackets and filtering a list as practice. Its lesson on C links with `gcc`.

- **Start / Continue:** Starting a lesson creates a normal project folder under `os.UserConfigDir()/asm-ide/lessons/<pack>/<lesson>/<syntax>/` (for example `~/.config/asm-ide/lessons/first-steps/01-first-program/gas/`) and opens it like any other folder. Unsaved edits in your current workspace trigger the standard Save / Discard / Cancel prompt. **Continue** on the lesson that is already open only goes back to it: your debug session, breakpoints and unsaved edits stay.
- **Returning to your project:** Click **Lessons** in the header and then **Back to `<folder>`** to reopen the project you were working on before starting a lesson.
- **Resuming:** Lesson progress (active step, passed objectives, and completion) is stored in `tutorials_progress.json` next to `session.json`. Because your lesson is a normal folder, relaunching ASM-IDE reopens it on the same step with your edits intact.
- **Resetting:** Click **Reset Lesson** (or run **Reset Lesson…** from the Command Palette) **twice** to restore the starter files and clear that lesson's progress. The first press asks for confirmation and changes nothing; moving to another step or lesson cancels the confirmation. The command first shows the lesson and its confirmation in the Learn tab if they are not on screen.
- **From the Command Palette:** **Next Lesson Step**, **Previous Lesson Step** and **Show Lesson Hint** act on the open lesson and show it in the Learn tab.
- **Solutions:** Click **Show Solution** to open the reference solution in a new scratch tab without overwriting your workspace file.
- **Tests:** Clicking **Run Tests** always builds the lesson's entry file (even when another file such as `explore.s` is active) and displays each case's verdict under the action buttons.

## Sources and further reading

The last step of every lesson lists the public references that informed it, along with author, license, URL, and a **Copy link** button. A lesson adapted from someone else's work also puts that work's license notice in the lesson folder, such as `EXERCISM-LICENSE.txt` in the practice exercises.

## Predictions, highlights, and panel callouts

- **Predictions:** When a step asks you to predict a register value or whether a jump will be taken, the prompt appears in the Learn tab once the debugger pauses on that line (`ask_at`). Value predictions accept decimal or `0x` hexadecimal 64-bit integers (`010` is ten, not octal; `-1` equals `0xffffffffffffffff`); branch predictions offer **Taken** and **Not taken**. The objective ticks when the debugger reaches the reveal stop, whether your prediction was right or wrong, and shows `You predicted <answer>. Actual: <actual>` followed by the explanation. Stepping past the line unanswered or ending the session before reveal displays `Restart or reverse-step to answer first`.
- **Line highlights and panel callouts:** Active step highlight anchors draw a tinted background and accent border on the target line in the editor (`asm-tutorial` decorations), following their comment marker or label across edits. When a step specifies a target panel (`editor`, `registers`, `stack`, `memory`, or `console`) that does not currently hold focus, ASM-IDE draws a steady 2 dp accent border and a `Step target` badge (such as `Step target: Stack`) without moving focus or switching inspector tabs for you. A step about the editor also brings the source in front of the [Disassembly tab](binary-analysis.md#in-the-main-panel) when you reach it, and focuses it if the disassembly there had the focus. Highlights and callouts show only while the Learn tab is selected with the lesson open in it: on another Explorer tab, or in the lesson list, they are hidden and your progress is still tracked.

## Run Through This Line and the scratchpad

- **Run Through This Line (`Ctrl+Enter`, `debug.runThroughLine`):** Put the caret on any instruction (or a label/comment above one) and press `Ctrl+Enter`. ASM-IDE builds and relaunches the program, runs to that instruction, and steps over it once so the register changes and flag explainer show exactly what that line did.
- **New Scratchpad (`scratchpad.new`):** Opens a minimal `scratch.s` (GAS) or `scratch.asm` (NASM) buffer with a marked area to type instructions above an `exit(0)` stub.
