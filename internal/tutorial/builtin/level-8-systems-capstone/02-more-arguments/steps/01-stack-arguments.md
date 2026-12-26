Six registers carry arguments: rdi, rsi, rdx, rcx, r8 and r9. A function with more than six whole numbers or addresses gets the rest on the stack. The caller pushes them, the last one first:

```asm
    mov r9, 6
    push 8
    push 7
    call totals
    mov rbx, rdx
    add rsp, 16
```

8 is the eighth argument here and 7 the seventh. The call then pushes the return address on top of them, and totals pushes rbp and copies rsp to it, as in "Room on the stack". Counted from rbp, the stack now looks like this:

```text
[rbp + 24]  eighth argument
[rbp + 16]  seventh argument
[rbp + 8]   return address
[rbp]       the caller's rbp
```

The locals of a function are at addresses below rbp, and its stack arguments are above it. Each argument takes 8 bytes, even a small one.

The ret takes only the return address. The arguments are still there after it, and removing them is the job of the caller, which knows how many it pushed. add rsp, 16 removes two.
