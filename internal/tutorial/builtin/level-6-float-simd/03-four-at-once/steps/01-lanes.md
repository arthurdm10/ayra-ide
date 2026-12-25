An xmm register is 16 bytes wide. A double uses only half of it. You can also fill it with four 4-byte integers, and calculate with all four at once:

```text
lane    3    2    1    0
xmm0    4    3    2    1
xmm1   40   30   20   10
```

Each place is called a lane. Lane 0 is the lowest one and comes from the lowest address. paddd xmm0, xmm1 adds lane to lane:

```text
xmm0   44   33   22   11
```

This is called SIMD: single instruction, multiple data. The p stands for packed, and the d at the end for a lane of 4 bytes. psubd subtracts in the same way.

Newer processors have registers of 32 or 64 bytes and instructions for them, called AVX. The idea is the same. This lesson uses SSE2, which every 64-bit x86 processor has.
