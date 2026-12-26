The windows do share something, but overlap always returns 0 and 0. It has eight arguments, and main already calls it with two of them on the stack. Write it:

```c
struct size {
    long width;
    long height;
};

struct size overlap(
        long x1, long y1,
        long w1, long h1,
        long x2, long y2,
        long w2, long h2) {
    long left   = max(x1, x2);
    long top    = max(y1, y2);
    long right  = min(x1 + w1,
                      x2 + w2);
    long bottom = min(y1 + h1,
                      y2 + h2);
    struct size s;
    s.width = right - left;
    s.height = bottom - top;
    if (s.width <= 0 ||
        s.height <= 0) {
        s.width = 0;
        s.height = 0;
    }
    return s;
}
```

y grows downwards, as on a screen. max and min stand for the larger and the smaller of two numbers. Use cmp with cmovl or cmovg for them, or a jump. The numbers are signed, because a window can start to the left of the screen.

w2 and h2 are on the stack and the other six in registers. You may change r10 and r11 without saving them, so they are a good place for the right and bottom edge of the second window.

Stop the debugger if it is still paused. Press Run and type the same numbers. The windows share 30 x 20, which is 33.3% of the first one. These are common mistakes:

```text
60 x 30  read 8 bytes too low
10 x 30  w2 and h2 swapped
20 x 30  rax and rdx swapped
```

The first one takes the return address for the width.

Then try two windows that do not touch, 0 0 40 30 60 10 20 10. The answer is 0 x 0. A negative width means that the check is missing. If only the width is 0, rdx was not set to 0.

When the lines are right, press Run Tests.

What you learned: from the seventh on, arguments are on the stack, at [rbp + 16] and up, and the caller removes them after the call. With an odd number of them the caller takes 8 more bytes first, so that rsp is a multiple of 16 at the call. A struct of two 8-byte integers comes back in rax and rdx.
