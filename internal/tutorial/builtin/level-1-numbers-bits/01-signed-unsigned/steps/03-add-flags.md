Addition does not need a signed and an unsigned version. The add instruction adds the bits, and the resulting bits are right for both readings, as long as the answer fits. Whether it fits is a separate question for each reading, so there are two flags:

```text
CF = 1     the unsigned result does not fit
OF = 1     the signed result does not fit
```

You should be paused near the second half of explore.s, which does two additions in al:

```asm
    mov al, 100
    add al, 100
    mov al, 200
    add al, 100
```

For each add, do the sum twice. Do it once with the unsigned values and check the answer against 255. Then do it with the signed values and check against -128 and 127. In the second addition the signed values are -56 and 100.

The processor sets both flags on every add, and it is up to you to look at the right one. The jumps jc and jo test them directly. A jo after adding unsigned numbers tells you nothing useful.

When both predictions are done, press F5 to let the program finish.
