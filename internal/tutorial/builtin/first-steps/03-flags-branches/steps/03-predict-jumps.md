A conditional jump tests the flags. If its condition holds, the jump is taken and execution continues at the label. Otherwise the next line runs. Read the compare and the jump together, left to right: cmp a, b followed by jg means "jump if a > b".

```text
after cmp a, b   jumps if            tests
je               a == b              ZF = 1
jne              a != b              ZF = 0

jl               a < b   signed      SF != OF
jle              a <= b  signed      ZF = 1 or SF != OF
jg               a > b   signed      ZF = 0 and SF = OF
jge              a >= b  signed      SF = OF

jb               a < b   unsigned    CF = 1
jbe              a <= b  unsigned    CF = 1 or ZF = 1
ja               a > b   unsigned    CF = 0 and ZF = 0
jae              a >= b  unsigned    CF = 0
```

Less and greater are the signed words. Below and above are the unsigned ones. You have to choose, because a register holds 64 bits and nothing records whether you meant them as signed. The value -1 has all 64 bits set, and read as unsigned the same bits are 18446744073709551615.

The signed jumps need OF because SF is misleading when the subtraction overflows. Comparing the two flags gives the right answer either way.

Keep stepping through explore.s. It compares -1 with 1, once, and two jumps use that one set of flags. The prompt comes on the line before each jump, so answer it there. The second prompt is on a mov, which leaves the flags from the cmp in place.

At the end, rcx and rdx hold the two answers to "is rax less than rbx?".
