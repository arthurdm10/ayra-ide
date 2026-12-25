So far a register has held one number. It can also hold several small ones side by side, or a row of yes/no settings with one bit each. File permissions are stored like that, and so are the flags you have been reading. To work with such a value you need instructions that treat every bit separately.

```text
and  1 if both bits are 1
or   1 if at least one is 1
xor  1 if the bits are different
not  turns every bit around
```

Usually one operand is your data and the other is a constant chosen to pick out certain bits. That constant is called a mask. The 1 bits in the mask pick out bits of the data, and the instruction decides what happens to them:

```text
and  keeps them, clears the rest
or   sets them to 1
xor  flips them
```

The bits where the mask is 0 are cleared by and. The other two leave them alone.

Masks are easier to read in binary or hexadecimal. The assembler accepts both, so 0b1111, 0xf and 15 are the same constant. One hexadecimal digit is exactly four bits, which is why 0xff covers a byte.

A value XORed with itself is always 0. Compilers use that to clear a register, so when you see xor eax, eax, read it as eax = 0.
