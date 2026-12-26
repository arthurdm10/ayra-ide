This step is optional, and the program does the same afterwards. In "Comparing 16 bytes" you compared 16 bytes with `pcmpeqb` and collected the answers with `pmovmskb`. Newlines can be counted the same way.

Add 16 newlines to compare with to the read-only data:

```asm gas
.balign 16
newlines:
    .fill 16, 1, 10
```

```asm nasm
align 16
newlines:
    times 16 db 10
```

The alignment matters: when `pcmpeqb` reads its second operand from memory, the address must be a multiple of 16. Otherwise the program crashes.

Then write a function `count_newlines` that gets an address in `rdi` and a length in `rsi` and returns the number of newlines in `rax`. The core of it is:

```asm gas
movdqu xmm0, [rdi]
pcmpeqb xmm0, [rip + newlines]
pmovmskb ecx, xmm0
```

```asm nasm
movdqu xmm0, [rdi]
pcmpeqb xmm0, [rel newlines]
pmovmskb ecx, xmm0
```

Each 1 bit in `ecx` is a newline. Count them by clearing the lowest one until none are left.

Do this only while there are at least 16 bytes left, and look at the rest one by one. The last piece of a file is usually shorter than the buffer, and the bytes behind it are still those of the piece before. They were counted already.

Call the function once at the start of `count_piece`, add its result to lines, and take the test for 10 out of the loop. The call may change `rdi` and `rsi`, and the loop needs both. Run the tests again.

The loop for the words still looks at every byte, so you will hardly notice a difference here. A program that only counts lines would gain much more. Words are harder to count this way, because each byte depends on the one before it.

What you learned: a program that reads in pieces has to carry its state from one piece to the next, and use only the bytes that read reported. Errors go to descriptor 2 and into the exit code, so that other programs can rely on the results. A fast path for whole blocks always needs a second path for the rest.
