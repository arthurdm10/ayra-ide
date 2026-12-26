A video player gets a length of 754 seconds and has to show 12:34. Write split_time, which returns the minutes in rax and the seconds that are left in rdx:

```c
minutes = t / 60;     /* rax */
seconds = t % 60;     /* rdx */
```

C needs two operators for this. In assembly one div gives you both, and the results are already in the right registers.

The number of seconds arrives in rdi and is never negative. Remember that the 60 can't be written into the div itself.

The program calls split_time with 754 and then with 59. The full output should be:

```text
8
22
12
34
0
59
```

Press Run Tests to check it.

What you learned: div and idiv divide the pair rdx:rax and leave the quotient in rax and the remainder in rdx. Set rdx first, with zero before div and with cqo before idiv.
