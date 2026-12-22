Now make the loop do some work. Change the program so it adds up the numbers from 10 down to 1 and exits with the total, which is 55. In C it would be:

```c
long total = 0;
long counter = 10;
do {
    total += counter;
    counter--;
} while (counter != 0);
exit(total);
```

A register that collects a result over many trips is called an accumulator. It is set once before the loop, and every trip adds something to it. If you set it to 0 inside the loop, each trip throws away what the earlier ones collected.

The program already sets rax to 0 before the loop and copies it into rdi after the loop. What is missing is the line that adds, and the @body comment shows where it goes.

The position matters for two reasons. The counter has to be added before dec changes it, or the 10 is never counted. Also, add sets the flags just as dec does. If you put it between dec and jnz, the jump tests the total instead of the counter.

Press Run Tests when you are done. If the test fails, set a breakpoint on the @loop line and watch rax and rcx. At the first three stops a correct program shows these values:

```text
rcx = 10   rax = 10
rcx = 9    rax = 19
rcx = 8    rax = 27
```

The add on the line above has already run at each stop, so rax includes the current counter.
