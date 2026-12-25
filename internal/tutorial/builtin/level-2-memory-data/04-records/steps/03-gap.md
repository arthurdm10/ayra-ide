A record keeps several values together, one after another, and each is found by its distance from the start. In C it is a struct:

```c
struct item {
    char kind;    /* 1 byte */
    long size;    /* 8 bytes */
};
```

You might expect size at offset 1. The calling convention you met in First steps also has rules for data, and one of them is that a value of 2, 4 or 8 bytes starts at an address that is a multiple of its size. The compiler leaves unused bytes in front of a field to get there. They are called padding.

The processor can read an 8-byte number from any address, though it may be slower when the number is not aligned like this. What matters more is that everyone uses the same offsets, because code that looks for size in another place reads something else.

In assembly you add the padding yourself. {{gas:The directive .balign 8 adds bytes until the address is a multiple of 8.}}{{nasm:The line align 8, db 0 adds zero bytes until the address is a multiple of 8. Without the db 0, NASM fills the gap with 0x90, the code of an instruction that does nothing.}} The second half of explore.s builds this record:

```asm gas
.balign 8
kind:
    .byte 7
.balign 8
size:
    .quad 1000
```

```asm nasm
align 8, db 0
kind:
    db 7
align 8, db 0
size:
    dq 1000
```

The program loads both addresses and subtracts them. Work out how far size is from kind.
