Go back to main.s and press Run (Ctrl+F5). The first line should be 55, the sum 1 + 4 + 9 + 16 + 25. You get 30.

The function sum_squares keeps its total in rbx and n in r12, and it saves both. The counter is in rcx. Set a breakpoint with F9 on the line tagged @after-square, press F5 until you stop there, and write down rax and rcx. Keep pressing F5:

```text
      rax  rcx
1st     1    1
2nd     4    4
3rd    25   25
```

The function square uses rcx for its own work, so the loop goes on counting from the square. It never sees 3 or 4.

If you walk through with F11, the IDE warns that the stack is not 16-byte aligned at the call of square. You can ignore that here. C functions need it, and "Calling C" explains why.

Nothing is wrong with square. Move the counter to a register that a call leaves alone, and remember that sum_squares has a caller as well. The program puts 1 to 6 in rbx, rbp, r12, r13, r14 and r15 before the call and prints them in the last line, so that line should be 123456.
