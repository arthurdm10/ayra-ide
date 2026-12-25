Go back to main.s. It holds the steps walked on five days: 4000, 6500, 3000, 8000 and 5000. The function sum should add them up:

```c
long sum(const int *p, long n) {
    long total = 0;
    for (long i = 0; i < n; i++)
        total += p[i];
    return total;
}
```

The load in the loop is a movsxd with {{gas:dword ptr}}{{nasm:dword}}, which reads 4 bytes and widens them with their sign.

The answer should be 26500. Press Run (Ctrl+F5) and the first line says 11984. Nothing crashed and the console shows no error, which makes this kind of bug easy to miss.

To see what the loop reads, make main.s the active tab and set a breakpoint with F9 on the line tagged @add. Press F5 to start and F5 again to reach it. Look at rdx, then press F5 for the next item. In hexadecimal, rdx goes through these values:

```text
0xfa0               4000
0xbb8               3000
0x1388              5000
0xfffffffffffffff9  -7
0xfffffffffffffff7  -9
```

The loop skips every other day. After three items it is past the end of steps, and it keeps going, into the temperatures stored next in the file.

Fix the load. To check it, set a breakpoint on the ret tagged @sum-done and debug again. rax should be 26500, which the Registers panel shows as 0x6784. The second line of the output is still 0.
