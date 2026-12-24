Take any positive whole number. If it is even, halve it. If it is odd, multiply it by 3 and add 1. Do the same with the result, and keep going until you reach 1:

```text
12  6  3  10  5  16  8  4  2  1
```

From 12 it takes 9 steps. The Collatz conjecture says that every number gets to 1 in the end. Nobody has found one that doesn't, but nobody has proved it either.

Write collatz in main.s. The number is in rdi, and the number of steps goes in rax. The rules only make sense from 1 upward, so return -1 for anything smaller.

A mask with 1 tells you whether a number is odd. For the odd step, imul rdi, rdi, 3 multiplies by 3. Halving can be a shift, and then you don't have to set up rdx on every pass.
