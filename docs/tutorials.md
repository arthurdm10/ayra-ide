# Interactive Tutorials & Learner Tools

ASM-IDE ships an interactive **Learn** tab in the Explorer sidebar (`Files | Outline | Search | Learn`) plus two standalone tools for experimenting with x86-64 instructions: **Run Through This Line** and the **Scratchpad**.

## Starting, resuming, and resetting lessons

Click **Learn** in the toolbar (or run **Open Lessons (Learn)** from the Command Palette) to browse the embedded **First steps** lessons.

- **Start / Continue:** Starting a lesson creates a normal project folder under `os.UserConfigDir()/asm-ide/lessons/<pack>/<lesson>/<syntax>/` (for example `~/.config/asm-ide/lessons/first-steps/01-first-program/gas/`) and opens it like any other folder. Unsaved edits in your current workspace trigger the standard Save / Discard / Cancel prompt.
- **Returning to your project:** Click **Lessons** in the header and then **Back to `<folder>`** to reopen the project you were working on before starting a lesson.
- **Resuming:** Lesson progress (active step, passed objectives, and completion) is stored in `tutorials_progress.json` next to `session.json`. Because your lesson is a normal folder, relaunching ASM-IDE reopens it on the same step with your edits intact.
- **Resetting:** Click **Reset Lesson** (or run **Reset Lesson…** from the Command Palette) **twice** to restore the starter files and clear that lesson's progress. The first press asks for confirmation and changes nothing; moving to another step or lesson cancels the confirmation.
- **Solutions:** Click **Show Solution** to open the reference solution in a new scratch tab without overwriting your workspace file.
- **Tests:** Clicking **Run Tests** always builds the lesson's entry file (even when another file such as `explore.s` is active) and displays each case's verdict under the action buttons.

## Sources and further reading

The last step of every lesson lists the public references that informed it, along with author, license, URL, and a **Copy link** button.

## Run Through This Line and the scratchpad

- **Run Through This Line (`Ctrl+Enter`, `debug.runThroughLine`):** Put the caret on any instruction (or a label/comment above one) and press `Ctrl+Enter`. ASM-IDE builds and relaunches the program, runs to that instruction, and steps over it once so the register changes and flag explainer show exactly what that line did.
- **New Scratchpad (`scratchpad.new`):** Opens a minimal `scratch.s` (GAS) or `scratch.asm` (NASM) buffer with a marked area to type instructions above an `exit(0)` stub.
