div is one of the slowest instructions for whole numbers. When the divisor is a constant, a compiler avoids it. This is x / 10 for an unsigned 32-bit number:

```asm
mov eax, edi
mov edx, 3435973837
imul rax, rdx
shr rax, 35
```

Dividing by 10 is the same as multiplying by 0.1. There is no 0.1 among the whole numbers, but you can multiply by a large number and divide by a power of 2 afterwards. That second division is only a shift.

2 to the power 35 is 34359738368. A tenth of it, rounded up, is 3435973837, or 0xCCCCCCCD in hexadecimal. So the code multiplies by a tenth of 2 to the power 35, and the shift divides by all of it.

Rounding up makes the product slightly too large. The error is small enough that the result is exact for every 32-bit number.

When you see a multiplication by a strange large number and then a shift, it is probably a division.
