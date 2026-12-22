The processor does not care which registers a function uses. Programmers and compilers do, because a caller and the function it calls share one set of registers. On 64-bit Linux they follow the System V AMD64 calling convention. These are its rules for integers:

```text
register      role in a call        after the call
rdi           argument 1            may have changed
rsi           argument 2            may have changed
rdx           argument 3            may have changed
rcx           argument 4            may have changed
r8            argument 5            may have changed
r9            argument 6            may have changed
rax           return value          holds the result
r10, r11      scratch               may have changed
rbx, rbp      caller's values       same as before
r12 to r15    caller's values       same as before
rsp           stack pointer         same as before
```

The last column is a promise made by the function being called. It may overwrite any register in the upper part of the table without asking. The registers in the lower part are called callee-saved: the function can use one, but it must put the old value back before it returns.

The caller plans around this. If it needs a value after a call, it keeps the value in a callee-saved register or on the stack. A value left in rcx or rdi may be gone, even if the function you call today happens not to touch it.

In this program _start keeps the running total in rbx, which is a sound choice. It does not save the old rbx first, because _start has no caller waiting for it.
