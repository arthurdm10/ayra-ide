A program makes a decision in two instructions. The first compares two values and leaves notes about the result. The second reads those notes and either jumps to a label or carries on with the next line. The notes are single bits called status flags, and four of them matter here. Each is 1 when what the table says about the result is true:

```text
ZF  zero      it is zero
SF  sign      its top bit is 1
CF  carry     wrong as unsigned
OF  overflow  wrong as signed
```

A result is wrong in this sense when the true answer does not fit in the register. For a subtraction, CF is 1 when the first value is smaller than the second, both read as unsigned, because the processor had to borrow.

The add and sub instructions set all four flags as a side effect. Two other instructions exist only to set them:

```asm gas
    cmp rax, rbx   # rax - rbx
    test rax, rax  # rax AND rax
```

```asm nasm
    cmp rax, rbx   ; rax - rbx
    test rax, rax  ; rax AND rax
```

They do the calculation in the comment and keep only the flags, so neither one changes rax. A value ANDed with itself is the same value, so test rax, rax tells you whether rax is zero (ZF) or negative (SF). After any test, CF and OF are 0.

The flags keep their values until another instruction writes them. Both mov and lea leave them alone, so a mov between a compare and its jump is safe. An add in the same place would replace the flags you wanted.
