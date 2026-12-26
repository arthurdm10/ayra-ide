A third has no exact form as a decimal number: 0.333 goes on forever. Doubles are binary, and in binary 0.1 has the same problem. The computer stores the nearest number that fits in 64 bits. The difference is tiny, but it is there.

comisd compares two doubles and sets the flags:

```text
                   ZF  PF  CF
a > b               0   0   0
a < b               0   0   1
a = b               1   0   0
unordered (NaN)     1   1   1
```

For ordered numbers, ZF and CF are what cmp gives with unsigned numbers. So the jumps are the same too: ja for greater, jb for less and je for equal. This also holds for negative doubles.

NaN means "not a number", for example the result of 0.0 / 0.0. It is not greater than, less than or equal to anything, so comisd calls the pair unordered. It sets ZF and CF, so je and jb both jump. PF is set only in this case: use jp first to catch it.

comisd always sets SF and OF to 0. Remember that for the third step.
