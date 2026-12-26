Go back to main.s and press Run (Ctrl+F5). The first line should be 120, which is 1 * 2 * 3 * 4 * 5. The program prints 16.

```asm
    mov rsi, rdi
    sub rdi, 1
    call factorial
    imul rax, rsi
```

The function needs n after the call, so it keeps a copy in rsi. Set a breakpoint with F9 on the line tagged @multiply and press F5 to go from stop to stop. rsi should be 2, then 3, 4 and 5. It is 2 every time.

If you step into factorial with F11 and follow the calls, the IDE warns, when an inner call returns, that the stack was not 16-byte aligned at that call. (F5 pauses these checks.) The warning is right. The call that got you into factorial pushed 8 bytes and factorial pushes nothing, so rsp is 8 off at its own call. One push before that call puts it right. Keep every call aligned as a habit: some C functions crash if it is not, and "Calling C" gives the full rule.

There is only one rsi. The call for 4 puts 4 in it, the call for 3 puts 3, and the last one to write is the call for 2. By the time the multiplications start, every caller finds that 2.

Give each call its own copy of n and use it for the multiplication. Then set a breakpoint on the line tagged @factorial-done and debug again. rax should be 120.
