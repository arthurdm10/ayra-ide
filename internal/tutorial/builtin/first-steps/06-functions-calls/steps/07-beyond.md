Now that max2 is correct, max3 can be built from it. The third score has to survive the first call, so it goes in rbx, and max3 has to save rbx for its own caller:

```asm gas
max3:
    push rbx
    mov rbx, rdx
    call max2  # larger of a, b
    mov rdi, rax
    mov rsi, rbx
    call max2  # and of that, c
    pop rbx
    ret
```

```asm nasm
max3:
    push rbx
    mov rbx, rdx
    call max2  ; larger of a, b
    mov rdi, rax
    mov rsi, rbx
    call max2  ; and of that, c
    pop rbx
    ret
```

Try it in place of your version. The tests should still pass.

The push also takes care of alignment. The convention wants rsp to be a multiple of 16 just before every call. The call pushes 8 bytes, so rsp is 8 off when a function starts. One push brings it back to a multiple of 16, and max3 can make calls of its own. Nothing in this program depends on that, but library code may use instructions that crash on a misaligned stack. The IDE reports a misaligned call when you step over it.

System calls follow slightly different rules. The fourth argument goes in r10 instead of rcx, because the syscall instruction overwrites rcx and r11. Apart from those two and rax, which holds the result, your registers come back unchanged.

In other people's code you will often see functions that begin with push rbp and mov rbp, rsp, and end with pop rbp and ret. That gives the function a fixed point for finding its data on the stack while rsp moves. It is optional.

What you learned: call pushes the return address and jumps, and ret pops it to go back. The calling convention says which registers carry arguments and the result, and which ones, such as rbx, a function has to restore before it returns.
