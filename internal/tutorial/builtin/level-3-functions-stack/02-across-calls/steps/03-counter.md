Go back to main.s and press Run (Ctrl+F5). The first line should be 55, the sum 1 + 4 + 9 + 16 + 25. You get 30.

The function sum_squares keeps its total in rbx and n in r12, and it saves both. The counter is in rcx. Set a breakpoint with F9 on the line tagged @after-square, press F5 until you stop there, and write down rax and rcx. Keep pressing F5:

```text
      rax  rcx
1st     1    1
2nd     4    4
3rd    25   25
```

The function square uses rcx for its own work, so the loop goes on counting from the square. It never sees 3 or 4.

If you step from _start into sum_squares with F11 and keep stepping, the IDE warns, when square returns, that the stack was not 16-byte aligned at the call. (F5 pauses these checks.) The warning is right. rsp was a multiple of 16 before _start called sum_squares, the call pushed 8 bytes, and two pushes added 16, so rsp is still 8 off. An odd number of pushes puts it right. If you give the counter a register that sum_squares has to save, the third push fixes the alignment too. Keep every call aligned as a habit: some C functions crash if it is not, and "Calling C" gives the full rule.

Nothing is wrong with square. Move the counter to a register that a call leaves alone, and remember that sum_squares has a caller as well. The program puts 1 to 6 in rbx, rbp, r12, r13, r14 and r15 before the call and prints them in the last line, so that line should be 123456.
