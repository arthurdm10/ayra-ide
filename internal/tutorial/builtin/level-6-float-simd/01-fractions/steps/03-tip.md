Go back to main.s. with_tip adds a tip of 25% to a price in cents. For 2000 it should return 2500.

Press Run (Ctrl+F5). It prints 0, and then waits for the numbers of the next step. Press Stop (Shift+F5).

The line tagged @load brings the price into xmm0. It uses movq, which copies bits. The bits of the integer 2000 have an exponent field of 0, and read as a double they are a number so close to 0 that you will never see the difference.

Change the line so that the price is converted. Then set a breakpoint with F9 on the line tagged @tip and debug again. rbx should be 2500.
