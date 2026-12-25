Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab in the editor. Press F5 to start and F10 to step.

The program puts 100 in al and 200 in bl, then compares them:

```asm gas
    mov al, 100
    mov bl, 200  # also -56
    cmp al, bl
```

```asm nasm
    mov al, 100
    mov bl, 200  ; also -56
    cmp al, bl
```

Two jumps follow, and both use the flags from that one cmp. The jl instruction jumps when the first value is less, reading both as signed. The jb instruction asks the same question with both read as unsigned.

The value 100 has a clear top bit, so it is 100 either way. The value in bl is the one that changes. Work out what each jump compares, then answer the prompts. They come on the mov before each jump, and a mov does not touch the flags.
