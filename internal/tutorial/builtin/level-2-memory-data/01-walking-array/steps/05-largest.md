The second array holds the temperatures of four nights: -12, -7, -30 and -9. Write largest, which returns the warmest:

```c
long largest(const int *p,
             long n) {
    const int *end = p + n;
    long best = *p;
    for (p++; p != end; p++) {
        if (*p > best) {
            best = *p;
        }
    }
    return best;
}
```

This version moves a pointer. In C, p + n means n items further on, so in assembly the end address is rdi plus rsi times 4, and p++ adds 4. One lea can compute the end address. You can use an index if you prefer, as long as the result is right.

The array has at least one item, so the first one is a safe value to start from. Use movsxd for every load, as sum does, because these numbers are negative.

Press Run and compare the second line with these:

```text
-7          correct
0           started from 0
-30         jump reversed
4294967289  loaded without sign
```

When it says -7, press Run Tests.

What you learned: an item sits at the start of the array plus its index times its size. You can get there with a scaled index or by moving a pointer, and the size of the load must match the item.
