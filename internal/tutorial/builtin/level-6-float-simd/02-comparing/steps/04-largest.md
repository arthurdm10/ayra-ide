Write largest in main.s. It gets the address of an array of doubles in rdi and their count in rsi, which is at least 1. Return the largest item in xmm0.

It works like the search for the warmest night, with movsd in place of mov and comisd in place of cmp. comisd can compare a register with memory:

```asm
comisd xmm0, [rdi + rcx*8]
```

Press Run, then type how many numbers there are and the numbers in tenths, for example 3 18 27 -5. The third line should be 27. When it works, press Run Tests.

```text
0 for all_negative
  started from 0.0, not from
  the first item

100 for close
  compared whole numbers:
  10.0 and 10.1 looked equal

the first number, every time
  jge or jg after comisd

50005 or 0
  read outside the array
```

What you learned: most decimal fractions have no exact double, so je between two results can surprise you. comisd sets ZF, CF and PF, so after it you use ja, jb and je, and jp for NaN.
