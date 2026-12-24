Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Press F5 to start and F10 to step.

There are two divisions in the first half:

```asm
    mov rax, 200
    mov rcx, 7
    mov rdx, 0
    div rcx
    mov rax, 45
    mov rcx, 6
    mov rdx, 0
    div rcx
```

The first prediction asks for the quotient and the second for the remainder. Both are whole numbers, and the quotient is rounded down.

After each div, look at rax and rdx together. The first one leaves its remainder in rdx, so the program has to set rdx to 0 again before the second.
