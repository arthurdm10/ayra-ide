For signed numbers there is idiv. It uses the same registers, but now the upper half must match the sign. In front of a negative number the upper 64 bits are all ones, for the same reason that movsx fills with ones. The instruction cqo does this: it copies the top bit of rax into every bit of rdx.

```asm
    mov rax, -7
    mov rcx, 2
    cqo
    idiv rcx
```

Predict rdx after the cqo and rax after the idiv. The exact answer is -3.5, and idiv drops the fraction, so it rounds toward zero. C's / operator does the same. The remainder takes the sign of the number you divided, and here it is -1.

The last prediction is about a shortcut. Shifting right by one place is a cheap way to halve a number, and explore.s tries it on -7:

```asm
    mov rax, -7
    sar rax, 1
```

A shift doesn't round toward zero. It drops the lowest bit, which always rounds down. Work out which whole number is below -3.5.

For unsigned numbers the shortcut has no such catch: shr rax, 3 is the same as dividing by 8.

When all three are done, press F5 to finish.
