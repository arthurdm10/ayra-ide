A shift moves all the bits of a register sideways by some number of places. Bits that go over the edge are lost, and there are two choices for what comes in at the other end:

```text
shl    left     zeros come in
shr    right    zeros come in
sar    right    copies of the top bit come in
```

Moving left by one place doubles a number, just as adding a zero to a decimal number multiplies it by ten. A shift by 4 multiplies by 16. Moving right halves it, and the two right shifts exist because numbers can be signed. With shr the byte 11110000 is 240 and with sar it is -16.

You should be paused near the second half of explore.s:

```asm
    mov eax, 5
    shl eax, 4
    mov al, 0b11110000
    shr al, 2
    mov al, 0b11110000
    sar al, 2
```

The last two predictions ask only for al. Move the bits two places and fill in the gap on the left. For the sar, type the answer in hexadecimal.

The number of places is either a constant or the register cl. No other register is allowed.

When the predictions are done, press F5 to finish.
