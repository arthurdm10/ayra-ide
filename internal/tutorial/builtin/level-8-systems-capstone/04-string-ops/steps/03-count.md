The rest of explore.s copies the same five letters to again, with a loop. Set breakpoints on the lines tagged @count and @done, and press F5 until you are on @count. Answer the question there.

Now compare the two in the Disasm tab. The copy with rep is one line, and the loop is six lines from its first mov to the jne. The CPU runs those six again for every byte. For 1000 bytes that is 6000 instructions, and still one rep movsb.

One instruction does not mean one step of work. rep movsb still has 1000 bytes to move, and how fast it does that depends on the CPU and on the length. What you save for certain is lines to write and get wrong.

The Trace Table shows the bytes. Remove your breakpoints and end the session with Stop. Click the line tagged @movsb, press Ctrl+Shift+F9, type rcx as the column in the Trace tab and press Enter. You get five rows, with rcx going from 5 to 1. Do the same on the line tagged @first, and you get five rows again.

So the table does not count instructions. It adds a row each time the program is about to do the line, and on a rep line the debugger sees every repetition. A breakpoint on a rep line works the same way: F5 stops there again for each byte. Put it on the line after.
