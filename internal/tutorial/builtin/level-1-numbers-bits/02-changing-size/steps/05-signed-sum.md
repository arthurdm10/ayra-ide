The second list holds changes that can go up or down: 5, -3, -10, 2 and -1. They add up to -7. Write sum_signed so that it returns that total:

```c
long sum_signed(
    const signed char *p,
    long n)
{
    long total = 0;
    for (long i = 0; i < n; i++)
        total += p[i];
    return total;
}
```

Apart from the name, one word of the C code is different: unsigned has become signed. The assembly will be nearly the same too. Copy the loop from sum_unsigned, give it a label of its own, and change the instruction that loads the byte. {{gas:Don't forget byte ptr.}}{{nasm:Don't forget to write byte in front of the address.}}

Press Run and compare the second line of output with these:

```text
-7           correct
761          widened with zeros
12884901881  only to 32 bits
```

If you see the last one, the destination of your load is a 32-bit register. When both totals are right, press Run Tests.
