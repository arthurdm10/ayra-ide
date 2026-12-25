Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Press F5, then F10 once to put 7 in rdi.

```asm
    lea rax, [rdi + rdi*4]
    lea rax, [rdi*8 - 6]
```

Neither line reads memory. If the first one did, it would crash, because 35 is not an address your program may use.

The second has an index and a constant but no base. The constant can be negative.
