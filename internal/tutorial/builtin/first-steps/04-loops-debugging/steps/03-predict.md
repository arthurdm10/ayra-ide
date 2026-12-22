You are paused on the dec line, with rcx at 10 if this is your first stop. If the program has ended, press F5 to start it again and F5 once more to reach the breakpoint.

Pressing F5 now lets the program run until it comes back to this same line. The dec you are looking at runs, then jnz runs and jumps back, and the breakpoint stops the program before dec runs a second time. So each press of F5 is one trip round the loop.

The lesson panel asks what rcx will hold at that next stop. Type your answer first, then press F5 once and compare.

Next, try looking two trips ahead. Read rcx, decide what it will be after two more presses of F5, then press the key twice and check. If you were at 9, you should now be at 7.

With F5 you see the registers once per trip. To see what each line does, use F10, which runs a single instruction and pauses again. Press F10 now. The dec runs, rcx goes down by one and is marked as changed, and the program is paused on jnz. The debugger tells you whether that jump will be taken. Press F5 and you are back on the dec line, with rcx the same as it was on jnz, because a jump does not change it.
