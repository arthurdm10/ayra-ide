The repair belongs in max2, since max2 broke the promise. Save rbx on the stack before the function first writes to it, and restore it before returning:

```asm gas
some_function:
    push rbx
    # code that uses rbx
    pop rbx
    ret
```

```asm nasm
some_function:
    push rbx
    ; code that uses rbx
    pop rbx
    ret
```

Put the result in rax before the pop, because after the pop rbx holds the caller's value again. Then press Run Tests. If the status is not 195, step over the call to max2 again and look at rbx.

A function that saves two registers restores them in reverse order, because the last value pushed is the first one popped:

```asm gas
    push rbx
    push r12
    # code that uses rbx and r12
    pop r12
    pop rbx
    ret
```

```asm nasm
    push rbx
    push r12
    ; code that uses rbx and r12
    pop r12
    pop rbx
    ret
```

Pop them in the wrong order and the caller finds its two values swapped.

A missing pop is worse. Try it once the tests pass: delete the pop rbx and press Run. The top of the stack is now the saved rbx, so ret pops 155 and jumps to address 155. No code is there, and the kernel kills the program. The same thing happens when only one path through a function skips the pop, so check every route that leads to ret. Put the line back afterwards.

There was another way to fix max2. It could have kept its working value in rax and never touched rbx, and then there would be nothing to save. Small functions are often written that way.
