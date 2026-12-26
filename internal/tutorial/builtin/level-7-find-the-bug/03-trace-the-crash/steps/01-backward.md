When a program crashes, the debugger shows you the moment of the crash. The mistake often came earlier, and by then the line that made it is gone. The debugger can also run a program backward, if it keeps a log of what every instruction changed.

Try it on a program without a bug. Click Open explore.s above (or switch to its tab) and keep explore.s as the active tab. Press F5. The program is paused on its first instruction.

The log is off when a session starts. Click Rec in the toolbar, and the button changes to Rec ON. From now on every instruction is logged.

Press F10 until the line tagged @turn. rbx went from 5 to 8 and then to 100, and the 8 was stored at the label saved.

Now the lesson panel asks about going back. Answer first. Then click ←Step in the toolbar, or press Alt+F11, until the debugger is on the line tagged @add. Each press takes back one instruction. Registers and memory get the values they had before it, so saved holds 0 again.

The highlighted line is still the one that runs next. When you go backward, that means its work has just been undone.

←Next (Alt+F10) also goes back and tries to take back a whole call in one press. It sometimes goes too far, so this lesson uses ←Step. ←Cont (Alt+F5) goes back until a breakpoint or the start of the log. The log starts where you clicked Rec, and nothing before that can be undone.
