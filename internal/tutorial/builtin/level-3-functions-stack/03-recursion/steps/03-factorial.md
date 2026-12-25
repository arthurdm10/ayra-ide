Go back to main.s and press Run (Ctrl+F5). The first line should be 120, which is 1 * 2 * 3 * 4 * 5. The program prints 16.

```asm
    mov rsi, rdi
    sub rdi, 1
    call factorial
    imul rax, rsi
```

The function needs n after the call, so it keeps a copy in rsi. Set a breakpoint with F9 on the line tagged @multiply and press F5 to go from stop to stop. rsi should be 2, then 3, 4 and 5. It is 2 every time.

If you step with F11 and see a warning about 16-byte alignment, ignore it. It matters when you call C functions, and "Calling C" is about that.

There is only one rsi. The call for 4 puts 4 in it, the call for 3 puts 3, and the last one to write is the call for 2. By the time the multiplications start, every caller finds that 2.

Give each call its own copy of n and use it for the multiplication. Then set a breakpoint on the line tagged @factorial-done and debug again. rax should be 120.
