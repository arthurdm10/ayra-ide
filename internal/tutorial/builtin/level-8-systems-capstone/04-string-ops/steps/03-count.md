The rest of explore.s copies the same five letters to again, with a loop. Set breakpoints on the lines tagged @count and @done, and press F5 until you are on @count. Answer the question there.

Stay on @count and compare the two in the Disasm tab (the Disassembly tab if you moved it to the main panel). The copy is above the current line, so scroll up to the line that starts with rep movs. It is one line, and the loop is six lines from its first mov to the jne. With a longer text, the CPU would run more instructions in the loop, and still one rep movsb.

Then press F5 to go on to @done and see the answer.

One instruction does not mean one step of work. rep movsb still has every byte to move, and how fast it does that depends on the CPU and on the length. What you save for certain is lines to write and get wrong.

The Trace Table shows the bytes. Remove your breakpoints and end the session with Stop (Shift+F5). Click the line tagged @movsb, press Ctrl+Shift+F9, type rcx as the column in the Trace tab and press Enter. When the program has ended, do the same on the line tagged @first and compare the two tables.

They look the same, so the table does not count instructions. It adds a row each time the program is about to do the line, and on a rep line the debugger sees every repetition. A breakpoint on a rep line works the same way: F5 stops there again for each byte. Put it on the line after.
