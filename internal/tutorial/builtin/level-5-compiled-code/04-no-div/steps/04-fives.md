Write fives. It returns both results of a division by 5, without div or idiv:

```c
quotient  = x / 5;  /* rax */
remainder = x % 5;  /* rdx */
```

x is an unsigned 32-bit number in rdi.

Start from tenth in explore.s. x / 5 is twice as large as x / 10 before anything is rounded, so the constant can stay and the shift changes. Work out by how much.

A multiplication does not leave a remainder. Multiply the quotient by 5 and subtract that from x. lea can do the multiplication:

```asm
lea rcx, [rax + rax*4]
```

Press Run and type a number, for example 57. The last two lines should be 11 and 2.

```text
5 and 32 for 57
  still a division by 10

22 and -53 for 57
  shifted in the wrong direction

0 and 57 for 57
  32-bit imul, upper half lost
```

When it works, press Run Tests. They include the largest 32-bit number, 4294967295.

What you learned: a compiler divides by a constant with a multiplication and a shift, and gets the remainder by multiplying the quotient back and subtracting. To divide a signed number by 8, it adds 7 to a negative one before sar.
