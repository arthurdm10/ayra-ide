Colors are often packed into 32 bits, one byte for each part:

```text
bits 24 to 31    opacity
bits 16 to 23    red
bits 8 to 15     green
bits 0 to 7      blue
```

The program has the color 0xccff8c1a, an orange with some transparency. Write the three functions that take it apart. In C, the first two are:

```c
unsigned int red(unsigned int c)
{
    return (c >> 16) & 0xff;
}

unsigned int
green(unsigned int c)
{
    return (c >> 8) & 0xff;
}
```

Work out the one for blue from the table. The argument is in edi and the result goes in eax, as in minutes.

You can check your work without the debugger, because each hexadecimal digit pair of the color is one part. The output should be 37 from the last step, then 255, 140 and 26. A much larger number means that the parts to the left are still there. Red comes out as 52479, for example, when the mask is missing.

Press Run Tests when all four lines are right.

What you learned: a mask chooses which bits an instruction changes. The instruction and clears bits, the instruction or sets them, and xor flips them. Shifts move bits along, and shr brings in zeros on the left where sar repeats the top bit.
