Go back to main.s. first returns the position of the first match in a mask, and it should return -1 if the mask is 0. The program calls it with matches at 3 and 8, and then with 0.

Press Run (Ctrl+F5). It prints 3 and 0. Then it waits for a line of text, which is for the next step, so press Stop (Shift+F5).

The answer 0 is wrong, because it says that there is a match at position 0. A mask of 0 has no lowest 1 bit. Intel's manual says that the result of bsf is undefined in that case, so you cannot rely on any value in eax.

Test the mask before you use bsf, and return -1 if it is 0. Set a breakpoint with F9 on the line tagged @none and debug again. rax should be -1.

You may get the right result by putting -1 in rax and leaving out the test. Many processors leave the register alone when the mask is 0. The manual makes no such promise, so keep the test.
