In the Fibonacci sequence each number is the sum of the two before it: 0, 1, 1, 2, 3, 5, 8 and so on.

```c
long fib(long n) {
    if (n <= 1) return n;
    return fib(n - 1)
         + fib(n - 2);
}
```

There are two calls this time. n has to live through the first one. The result of the first one has to live through the second, because both calls return in rax.

Press Run. The last three lines are fib(1), fib(10) and fib(20):

```text
1 55 6765     correct
1 5 10        1st result lost
1 512 524288  n - 1 used twice
```

Negative numbers mean that n was not kept through the first call. If the program dies after printing 1, count your pushes and pops on every way to the ret. If it dies before the 1, look at fib(1): it must return at once and not go on to fib(-1).

This way of writing fib does a lot of work twice. fib(20) makes 21891 calls. A loop would need 20 passes, but it would not show you what the stack is for.

When the lines are right, press Run Tests.

What you learned: a function can call itself because every call has its own part of the stack. It needs a case that returns without another call, and each call has to protect what it still needs after the next one.
