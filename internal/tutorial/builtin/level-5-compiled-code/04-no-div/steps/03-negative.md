Go back to main.s and press Run (Ctrl+F5). eighth should do what x / 8 does in C. The first three lines should be 3, -1 and -2, for 31, -9 and -16. You get 3, -2 and -2. After that the program waits for a number, which is for the next step.

A bare shift is right for positive numbers and for multiples of 8. Every other negative number comes out one too low. This is what GCC writes:

```asm
test rdi, rdi
lea rax, [rdi+7]
cmovns rax, rdi
sar rax, 3
```

It adds 7 to a negative number before the shift, and that moves the rounding up to the next number. 7 is one less than the divisor, so a multiple of 8 does not reach the next one.

cmovns moves if the sign flag is 0, which means that x is not negative. lea can stand between test and cmovns because it does not change the flags.

Correct eighth. Then set a breakpoint with F9 on the line tagged @minus-nine and debug again. rax should be -1.
