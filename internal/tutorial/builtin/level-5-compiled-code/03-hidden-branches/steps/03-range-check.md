Go back to main.s and press Run (Ctrl+F5). hours returns how long a library is open on a given day, and 0 for a day it does not know. The program asks for the days 1, 3, 9, 4 and -1. You get 8 and 4, and then it dies with SIGSEGV.

Make main.s the active tab and press F5 twice. The debugger stops on the jmp in hours, and rdi is 9. The table has four entries. Entry 9 is in the middle of the text that follows it, so the processor tried to jump to an address made of eight characters.

GCC puts two lines in front of such a jump, and here they are missing. ja is a good choice for them. It reads the numbers as unsigned, so -1 is a very large number, and one comparison catches both the days that are too large and the negative ones.

The function already has a part for unknown days, under the label closed. Add the check. Then set a breakpoint on the line tagged @closed and debug again. The first stop should be day 9.
