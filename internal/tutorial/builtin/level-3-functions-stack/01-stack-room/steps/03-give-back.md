Go back to main.s and press Run (Ctrl+F5). The first line should be 1044, which is 12 * 12 + 30 * 30. The program dies with SIGSEGV instead, before it prints anything.

The function sum_of_squares works without rbp. It takes 16 bytes and keeps two locals there:

```text
[rsp]       a*a, 144
[rsp + 8]   b*b, 900
[rsp + 16]  return address
```

Make main.s the active tab, set a breakpoint with F9 on the ret tagged @sum-done and press F5 until the debugger stops there. rax is 1044, so the sum is right. Now look at the top of the stack. ret takes whatever is there as the address to go back to, and what is there is 144, or 0x90.

Press F10 and the program jumps to address 0x90, where there is no code.

Add the missing line before the ret and debug again. The top of the stack should now be the address of the line after the call.
