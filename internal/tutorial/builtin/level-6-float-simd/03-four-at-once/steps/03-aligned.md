Go back to main.s. Each stock list starts with the number of the shelf, followed by the stock of four items. sold subtracts the evening from the morning.

Press Run (Ctrl+F5). The program prints nothing and the exit code is -1, because it crashed. Press F5 twice to debug it, and look at the line where it stops: the load in sold.

The a in movdqa stands for aligned. The address has to be a multiple of 16, which means that its last hexadecimal digit is 0. The lists start at such an address, but the shelf number takes 4 bytes, so rdi ends in 4.

movdqu loads from any address. The u is for unaligned.

There is a second trap in the next line. When psubd, paddd and the others read from memory, they need an aligned address too. Load the second list into a register of its own first.

Fix both lines, set a breakpoint with F9 on the line tagged @sold-done and debug again. The four lanes of xmm0 should be 12, 0, 9 and 20.
