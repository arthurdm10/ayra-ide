The next line of explore.s loads a value chosen to be easy to read. In hexadecimal, two digits are one byte, so each pair below is one of the eight bytes of rax. The lowest byte, 88, is al. The lowest four, 55667788, are eax.

```asm
    mov rax, 0x1122334455667788
    mov al, 1
    mov eax, 1
```

Step over the first line and find the value in the Registers panel. The two lines after it write the same number, 1, to two different parts of rax.

What happens to the rest of the register depends on the size of the write. Writing an 8-bit name such as al, or a 16-bit name such as ax, changes those bits and leaves all the others alone. Writing a 32-bit name such as eax is different: the processor also sets the upper 32 bits of the full register to zero. This is called zero-extension, and it applies to all sixteen registers and to any instruction that writes a 32-bit result, including add and sub.

Work out both predictions with those two rules. Hexadecimal is much easier here, so type your answers with 0x in front.

The byte rule catches people out. If you put a small number in al and then use rax, you get your number plus whatever was in the upper 56 bits.
