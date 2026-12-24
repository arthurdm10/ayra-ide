Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Press F5 to start and F10 to step.

The first half applies three masks to the byte 10110110:

```asm
    mov eax, 0b10110110
    and eax, 0b00001111
    mov eax, 0b10110110
    or eax, 0b00001111
    xor eax, 0b11111111
```

Write the two values under each other and go through the columns. For the and, the result is the lower half of the byte with zeros above it.

The or starts from the original byte again. The xor does not, so it works on whatever the or left in eax.

The prompts accept decimal or hexadecimal. Hexadecimal is less work here, because you can convert four bits at a time.
