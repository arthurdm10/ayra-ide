A register has a fixed number of bits, so there is a largest number it can hold. For the 8 bits of al that is 255, or 0xff. A result that does not fit wraps around, like a car's odometer. Adding 1 to 255 in al gives 0, and subtracting 1 from 0 gives 255.

You should be paused on this line, with rax holding 1:

```asm
    sub al, 2
```

It is an 8-bit subtraction. Work out what al becomes, then use the rule from the last step to get the whole of rax. Predict, then press F10.

The 64-bit registers wrap in the same way, only with far more room. If rax holds 1 and you subtract 2 from the full register, you get the largest 64-bit value:

```text
0xffffffffffffffff
```

Those bits can be read in two ways. As an unsigned number they are 18446744073709551615. As a signed number they are -1, because signed numbers are stored in a form called two's complement, where counting down from 0 gives -1, -2 and so on. The register does not record which reading you had in mind. You don't have to tell add or sub either, because the resulting bits are the same for both.

The rest of explore.s is the exit call. Press F5 to let the program finish, or Shift+F5 to stop it.
