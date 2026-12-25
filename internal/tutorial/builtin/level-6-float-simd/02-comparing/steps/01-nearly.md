A third has no exact form as a decimal number: 0.333 goes on forever. Doubles are binary, and in binary 0.1 has the same problem. The computer stores the nearest number that fits in 64 bits. The difference is tiny, but it is there.

comisd compares two doubles and sets the flags:

```text
             ZF  CF
a > b         0   0
a < b         0   1
a = b         1   0
```

These are the flags you get from cmp with unsigned numbers. So the jumps are the same too: ja for greater, jb for less and je for equal. This also holds for negative doubles.

comisd always sets SF and OF to 0. Remember that for the third step.
