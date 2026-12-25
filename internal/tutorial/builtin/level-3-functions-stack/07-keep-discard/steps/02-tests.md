Press Run Tests. The five cases are an empty list and one for each test. The empty list passes before you write anything.

For the even numbers of 1, 2 and 3, compare the output with these:

```text
2       correct
1 3

1       write address moves on
1 2     when nothing is written

-1      stored rdi after call
-1 -1
```

If every number of an even or odd test is kept, or none, check that you pass the number and not its address.

A crash at the first call means the address was not in the register any more. If the crash comes after the first line was printed, keep did not put a register back that the program needs. Step over the call of keep with F10 to see which one.
