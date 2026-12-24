Go back to main.s and press Run (Ctrl+F5). A bakery packs 100 eggs in boxes of 12 and 90 rolls in bags of 4, and full_boxes counts how many come out full. The program prints 8 for the eggs, which is right. Then it stops with exit code -1.

To see where, make main.s the active tab and press F5 twice. The status next to the Console tab says Paused @ line 40, so scroll down to that line. It is the div in full_boxes. The debugger names the signal SIGFPE, short for floating-point exception. That is an odd name, because nothing here is floating point. Linux sends the same signal when an integer division fails.

Dividing by zero is one way to fail, but rsi is 4. Look at rdx. It is also 4, and it is the remainder of the first division: 100 eggs fill 8 boxes with 4 left over. Nobody cleared it, so the number being divided is 4 times 2 to the power 64, plus 90. The quotient would be 22 more than 2 to the power 64. It does not fit in rax, and the processor gives up.

The first call only worked because rdx happened to be 0 when the program started. A smaller leftover would have been worse than a crash. When rdx is below the divisor, the quotient fits, and you get a wrong answer with no warning.

Add the missing line to full_boxes. To check it, set a breakpoint on the ret tagged @boxes-done, debug again, and press F5 until you reach the second call. There, rax should be 22, which the Registers panel shows as 0x16.
