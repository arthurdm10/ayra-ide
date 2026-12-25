Counting down to zero is the shortest loop to write, but often you want the counter to go up. Then the flags have to come from a cmp against the limit:

```asm gas
    mov rcx, 0
again:
    # the body goes here
    add rcx, 1
    cmp rcx, 10
    jl again
```

```asm nasm
    mov rcx, 0
again:
    ; the body goes here
    add rcx, 1
    cmp rcx, 10
    jl again
```

The body runs ten times, with rcx going from 0 to 9. When rcx reaches 10 it is no longer less than 10, so jl does not jump.

Both loops so far test at the bottom, so the body always runs at least once. A C for or while loop tests before the first trip, and may run the body zero times. To get that, put the test at the top:

```c
long i;
for (i = 0; i < limit; i++) {
    /* body */
}
```

```asm gas
    mov rcx, 0    # i = 0
check:
    cmp rcx, rdx  # rdx = limit
    jge after     # i >= limit
    # the body goes here
    add rcx, 1    # i++
    jmp check
after:
```

```asm nasm
    mov rcx, 0    ; i = 0
check:
    cmp rcx, rdx  ; rdx = limit
    jge after     ; i >= limit
    ; the body goes here
    add rcx, 1    ; i++
    jmp check
after:
```

The jump at the top uses the opposite condition from the C code, because it says when to leave. The instruction jmp jumps every time, without looking at the flags. A while loop has the same shape. A for loop only adds a fixed place to write the start value and the update.

When you know there will be at least one trip, as with a fixed count of 10, the test can go at the bottom and the loop needs one jump instead of two.

There is also an instruction called loop, which subtracts 1 from rcx and jumps if the result is not zero. Most code uses dec and jnz instead, which work with any register.
