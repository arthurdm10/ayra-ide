This time the number in edi is made of four parts. Each part is 4 bits wide, which is one hexadecimal digit:

```asm
mov edi, 0x0000
```

accepts takes the number apart with shifts and masks and tests the parts against each other. Only one number passes.

The function was compiled with -O2, so a part does not have a fixed place. Go through the code line by line and note which part each register holds. Call them a, b, c and d, starting with a for the lowest digit.

There are four comparisons, and each one is a condition. The first two are about a and b only, and together they are enough to find both. The other two give you c and d.

One lea multiplies by 3. One xor combines more bits than it needs, and the and after it keeps the lowest four.
