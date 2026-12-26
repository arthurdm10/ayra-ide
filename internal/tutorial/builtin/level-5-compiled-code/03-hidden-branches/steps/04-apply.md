Write apply with a jump table of your own:

```c
long apply(long code, long x) {
    switch (code) {
    case 1: return x + 10;
    case 2: return x * 2;
    case 3: return -x;
    case 5: return x * x;
    default: return 0;
    }
}
```

A table has no gaps. The numbers 0 and 4 have no case, but they need an entry too, and it points to the default.

Put the table in .rodata, after the notice. Write {{gas:.balign 8}}{{nasm:align 8, db 0}} above it, so that it starts at a multiple of 8.

Press Run. After the five lines for the library, type a code and a number, for example 5 7. The answer should be 49.

```text
code 4 gives 49, code 5 crashes
  no entry for 4

code -1 crashes
  signed check, or none
```

When it works, press Run Tests. The tests cannot see whether you used a table, and a chain of comparisons passes as well. For so few cases GCC would write comparisons too.

What you learned: cmov moves a value only if a condition holds, so a small if needs no jump. A switch can jump through a table of addresses, and a check with ja in front of it keeps every other number out of the table.
