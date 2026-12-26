Now a whole function. count_over is{{gas:}}{{nasm: in the comment}} at the end of explore.s, as GCC wrote it. It counts how many items of a list are above a limit:

```c
long count_over(int *list,
                long n,
                int limit);
```

Write the same function in Intel syntax in main.s. Take it one line at a time.

Three things may look new. testq %rsi, %rsi sets the flags like a comparison with 0. xorl %eax, %eax sets rax to 0. setl writes 1 into a byte register if jl would jump, and 0 if not, so the loop can add the result of a comparison without a jump.

Take care with the comparison:

```att
cmpl (%rdi), %ecx
```

This compares ecx with the item, in that order, as if it computed ecx minus the item. In Intel syntax ecx comes first.

Press Run and type how many items to look at and the limit, for example 5 20. The list is 40, 25, 58, 12 and -7, so the answer is 3.

```text
2 for 5 20
  comparison the wrong way round

4 for 5 20
  unsigned, so -7 is large
```

When it works, press Run Tests.

What you learned: AT&T syntax puts the source first, marks registers with % and plain numbers with $, and writes a memory operand as number(base,index,scale). To read it as Intel syntax, turn the operands around, also in a cmp.
