Go back to main.s. It adds up two lists of bytes. The first holds sensor readings from 0 to 255, and its function is finished but has a bug:

```c
long sum_unsigned(
    const unsigned char *p,
    long n)
{
    long total = 0;
    for (long i = 0; i < n; i++)
        total += p[i];
    return total;
}
```

The readings are 12, 200, 7 and 90, which add up to 309. Press Run (Ctrl+F5) and you get a total of more than 16 million.

Make main.s the active tab and set a breakpoint with F9 on the line tagged @load. Press F5 to start and F5 again to reach it. Look at rdx in the Registers panel before you step. The code that called this function used rdx for an address, and the address is still there. Press F10 and look at rdx again. Only its last two hexadecimal digits have changed.

The next line adds all of rdx to the total.

Change the load so that the rest of rdx is zero. You could also clear rdx once before the loop, but then the function would break again if someone later used rdx inside it.

To check the fix, set a breakpoint on the ret tagged @sum-done, debug again, and look at rax there. The second line of the output will still be 0.
