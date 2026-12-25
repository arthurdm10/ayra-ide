Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab in the editor, because the debugger builds whichever file is active. Press F5 to start and F10 to step. As in lesson 2, a paused line has not run yet, and that is when you answer the prompt.

The program begins with two compares:

```asm gas
    mov rax, 7
    mov rbx, 7
    cmp rax, rbx       # 7 - 7
    mov rax, 5
    cmp rax, rbx       # 5 - 7
```

```asm nasm
    mov rax, 7
    mov rbx, 7
    cmp rax, rbx       ; 7 - 7
    mov rax, 5
    cmp rax, rbx       ; 5 - 7
```

When you are paused on the first cmp, work out 7 - 7 and predict ZF. Type 0 or 1, then press F10 and look at the flags in the Registers panel. The panel says in words why each flag changed. The value of rax is still 7, since cmp threw the difference away.

The next F10 runs a mov. Check the flags again afterwards: they have not moved.

On the second cmp, predict CF. The subtraction is 5 - 7, and the question is whether it needs a borrow. Once it has run, find SF as well. The result is -2, so its top bit is 1 and SF is 1. OF is 0, because -2 fits easily in a signed 64-bit register.

If you step past a cmp before answering, press Ctrl+Shift+F5 to restart. Leave the debugger paused when you finish, because the next step continues from here.
