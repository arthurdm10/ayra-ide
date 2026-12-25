An add or a sub changes the flags. A lea does not touch them. The next lines let you compare:

```asm
    cmp rdi, 3
    lea rax, [rdi - 7]
    sub rdi, 7
```

rdi is 7, so the cmp leaves ZF at 0. Step over it. Both of the other lines work out 7 - 7, and each has a question about ZF.

Compilers rely on this. They can put a lea between a compare and its jump, to move a pointer for example, and the jump still sees the result of the compare. The reverse is a trap when you write code by hand: a jump after a lea tests whatever set the flags before it.
