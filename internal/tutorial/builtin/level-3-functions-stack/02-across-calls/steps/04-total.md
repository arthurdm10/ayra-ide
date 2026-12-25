total_digits gets an array of 8-byte integers and has to add up how many digits they have. The function digits counts the digits of one number, so you need a loop around it:

```c
long total_digits(long *p,
                  long count) {
    long total = 0;
    while (count > 0) {
        total += digits(*p);
        p++;
        count--;
    }
    return total;
}
```

The numbers are 7, 42, 1234 and 900000, so the answer is 13.

Three values have to live through each call: the address, the count and the total. digits changes every register it is allowed to change, so none of the three can stay in rdi, rsi or rax.

Press Run and compare the last two lines:

```text
13 123456  correct
13 423156  pops in wrong order
6  123456  total not added up
```

If the last line has a long number in it, you used a register without saving it. A crash often means that the address was in rdi or the count in rcx during a call.

When both lines are right, press Run Tests.
