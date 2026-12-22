In lesson 2 you stepped through a program one instruction at a time. That gets slow with a loop, where the same lines come round again and again. A breakpoint is a mark on a line that tells the debugger to pause the program whenever it gets there. Between breakpoints the program runs at full speed.

Click the line tagged @loop, the one with dec on it, and press F9. A dot appears in the gutter, the strip beside the line numbers. Clicking the gutter does the same thing, and pressing F9 again removes the breakpoint. Put it on the dec line itself. The line above it is only a comment, and a comment has no instruction to stop at.

Now press F5. The program is built and pauses on its first instruction, before it reaches your breakpoint. Press F5 again. While the program is paused, that key means Continue: run until the next breakpoint, or until the program ends.

The debugger stops on the dec line. A breakpoint stops the program just before the instruction on its line, so this dec has not run yet. Look at rcx in the Registers panel. It holds 10, the value the first mov put there.
