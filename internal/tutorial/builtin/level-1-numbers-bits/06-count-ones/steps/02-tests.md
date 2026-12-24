Press Run Tests. The five numbers are 0, 16, 89, 2000000000 and -1.

The last one is there to catch mistakes. In 32 bits, -1 is a row of 32 ones, so the answer is 32. If you get 64, the loop is working on rdi, and the number was read as 64 bits. Use edi.

If the test for -1 fails after a wait of about five seconds, your loop never ended and the IDE stopped the program. Check which shift you used. With sar, a copy of the top bit comes in from the left each time, so -1 stays -1 forever.

To follow the loop, set a breakpoint on its first line, press F5 twice and type 89 in the input row under the Console. Each time you press F5 the program goes around once. Watch the bits leave edi on the right.
