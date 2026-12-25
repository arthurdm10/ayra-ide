Someone compiled a function and lost the C code. accepts takes one number in rdi and returns 1 or 0. It returns 1 for exactly one number. Find it.

You change a single line of main.s, the one tagged @answer. Leave accepts as it is.

```asm
mov rdi, 0
```

The function was compiled with -O0. Its variable is at rbp - 8, and every step reads it from there and writes it back.

Write the steps down in order, as short calculations. One of them takes four instructions. The last comparison tells you what the number has to be at the end. From there, go backwards and undo each step.

You undo an addition with a subtraction and a multiplication with a division. xor undoes itself: if you xor with the same number twice, you are back where you started.
