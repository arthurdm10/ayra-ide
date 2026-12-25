Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Press F5, then F11 twice. The second one goes into square_plus_5 and stops at its push.

```asm
square_plus_5:
    push rbp
    mov rbp, rsp
    sub rsp, 32
    mov [rbp - 8], rdi
```

Answer the first question there. A push moves rsp too.

Then press F10 until the line tagged @load. By that point 7 is stored at [rbp - 8] and 5 at [rbp - 16], and rsp is 32 below rbp. The line reads from an address that is written with rsp. Work out which of the two locals is there.
