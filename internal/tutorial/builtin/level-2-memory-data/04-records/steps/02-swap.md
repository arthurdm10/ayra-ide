Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. The label four marks four bytes, written one by one:

```asm gas
.byte 0x12, 0x34, 0x56, 0x78
```

```asm nasm
db 0x12, 0x34, 0x56, 0x78
```

Press F5. The first two instructions load them as one number and then swap it:

```asm gas
    mov eax, [rip + four]
    bswap eax
```

```asm nasm
    mov eax, [rel four]
    bswap eax
```

The mov treats the first byte in memory as the lowest one, so it ends up on the right when you write the number down. Type both predictions in hexadecimal.
