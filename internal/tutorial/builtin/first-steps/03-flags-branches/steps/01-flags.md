A program makes a decision in two instructions. The first compares two values and leaves notes about the result. The second reads those notes and either jumps to a label or carries on with the next line. The notes are single bits called status flags, and four of them matter here.

```text
ZF  zero flag      1 when the result is zero
SF  sign flag      a copy of the result's top bit
CF  carry flag     1 when the result is wrong as an unsigned number
OF  overflow flag  1 when the result is wrong as a signed number
```

A result is wrong in this sense when the true answer does not fit in the register. For a subtraction, CF is 1 when the first value is smaller than the second, both read as unsigned, because the processor had to borrow.

The add and sub instructions set all four flags as a side effect. Two other instructions exist only to set them:

```asm
    cmp rax, rbx       # computes rax - rbx, keeps only the flags
    test rax, rax      # computes rax AND rax, keeps only the flags
```

Neither one changes rax. A value ANDed with itself is the same value, so test rax, rax tells you whether rax is zero (ZF) or negative (SF). After any test, CF and OF are 0.

The flags keep their values until another instruction writes them. Both mov and lea leave them alone, so a mov between a compare and its jump is safe. An add in the same place would replace the flags you wanted.
