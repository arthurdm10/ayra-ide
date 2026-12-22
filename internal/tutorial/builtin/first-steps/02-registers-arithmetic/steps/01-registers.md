The last lesson put numbers in rax and rdi without saying much about either. Both are registers: storage inside the processor, 64 bits wide each. There are sixteen general-purpose registers, and most arithmetic happens in them.

```text
rax  rbx  rcx  rdx  rsi  rdi  rbp  rsp
r8   r9   r10  r11  r12  r13  r14  r15
```

You can use most of them for whatever you like. The exception for now is rsp, which keeps track of the stack, so leave it alone until the lesson about it.

A register also has shorter names that refer to its low bits. The name eax is the low 32 bits of rax, ax is the low 16, and al is the low 8. They are not separate registers. If you change al, you have changed part of rax.

```text
64 bits   low 32   low 16   low 8
rax       eax      ax       al
rcx       ecx      cx       cl
rdi       edi      di       dil
r8        r8d      r8w      r8b
```

The other registers follow the same patterns. The numbered ones, r8 to r15, are the most regular: add d, w or b to the name.

An instruction gets its values from registers or from constants written into the instruction itself. Such a constant is called an immediate. The first line below copies the immediate 5 into rax. The second copies whatever rcx holds, and rcx keeps its value.

```asm
    mov rax, 5
    mov rax, rcx
```
