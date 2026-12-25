The processor does not care which registers a function uses. Programmers and compilers do, because a caller and the function it calls share one set of registers. On 64-bit Linux they follow the System V AMD64 calling convention. These are its rules for integers:

```text
register  in a call   afterwards
rdi       argument 1  may change
rsi       argument 2  may change
rdx       argument 3  may change
rcx       argument 4  may change
r8        argument 5  may change
r9        argument 6  may change
rax       return      the result
r10, r11  scratch     may change
rbx, rbp  caller's    unchanged
r12-r15   caller's    unchanged
rsp       stack       unchanged
```

The last column is a promise made by the function being called. It may overwrite any register in the upper part of the table without asking. The registers in the lower part are called callee-saved: the function can use one, but it must put the old value back before it returns.

The caller plans around this. If it needs a value after a call, it keeps the value in a callee-saved register or on the stack. A value left in rcx or rdi may be gone, even if the function you call today happens not to touch it.

In this program _start keeps the running total in rbx, which is a sound choice. It does not save the old rbx first, because _start has no caller waiting for it.
