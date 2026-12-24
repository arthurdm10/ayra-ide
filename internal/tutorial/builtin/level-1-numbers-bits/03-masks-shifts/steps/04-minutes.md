Go back to main.s. The FAT file system, which most USB sticks and memory cards use, stores the time of day in 16 bits:

```text
bits 11 to 15    hours
bits 5 to 10     minutes
bits 0 to 4      seconds, divided by 2
```

The program holds 14:37:20 in this form. The value is 0x74aa, and in binary the three fields are:

```text
01110  100101  01010
   14      37     10
```

The function minutes should return 37. Press Run (Ctrl+F5) and the first line of output is 1.

Getting at a field takes two operations. A right shift by 5 moves the minutes down so that they start at bit 0, and a mask of six ones removes the hours. Both are in the function, with the right numbers.

Make main.s the active tab, set a breakpoint with F9 on the line tagged @mask, and press F5 twice. Step over the mask and compare eax with the bits above. It is 0x2a, or 101010 in binary: the five bits of the seconds and only the lowest bit of the minutes. The shift then throws the seconds away, and that one bit is the 1 in the output.

Fix the function. Then set a breakpoint on the ret tagged @minutes-done, debug again, and look at rax there. 37 is 0x25.
