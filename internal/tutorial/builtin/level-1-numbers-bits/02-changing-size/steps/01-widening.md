Programs often keep small numbers in small spaces. A byte is enough for a color channel or a letter, and a million of them take a million bytes where 64-bit integers would take eight. To do arithmetic with such a value you usually load it into a full register, and then something has to go in the bits above it.

For an unsigned number the answer is zeros. The byte 200 is 0xc8, and as a 64-bit number it is 0x00000000000000c8.

Zeros would be wrong for a negative number. The byte 0xfb means -5 when it is signed, but with zeros above it you get 251. The new bits have to be copies of the top bit of the original value, which gives 0xfffffffffffffffb. That is -5 in 64 bits.

There is an instruction for each case:

```text
          widens from      new bits
movzx     8 or 16 bits     zeros
movsx     8 or 16 bits     copies of the top bit
movsxd    32 bits          copies of the top bit
```

You won't find a movzx from 32 bits, because any instruction that writes a 32-bit register already clears the upper half.

The source can be a register or memory. When it is memory you have to give its size, since an address alone does not say how much to read:

```asm
    movzx eax, byte ptr [rip + small]
```
